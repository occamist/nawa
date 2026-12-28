package handlers

// Compose itself is real here, to validate. The daemon is fake, so no project of the host is touched.

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
	"github.com/occamist/nawa/secrets"
	"github.com/occamist/nawa/stacks"
	"github.com/occamist/nawa/store"
)

const testCompose = "services:\n  a:\n    image: nginx\n"

// newStackServer serves the stack routes, and returns the folder that the stacks are in.
func newStackServer(t *testing.T) (http.Handler, *stacks.Catalog, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.New(t.Context(), filepath.Join(dir, "nawa.db"))
	if err != nil {
		t.Fatalf("store.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cipher, err := secrets.New(strings.Repeat("ab", secrets.KeyLen))
	if err != nil {
		t.Fatalf("secrets.New() error = %v", err)
	}
	stacksDir := filepath.Join(dir, "stacks")
	catalog, err := stacks.NewCatalog(db, cipher, stacksDir)
	if err != nil {
		t.Fatalf("NewCatalog() error = %v", err)
	}
	dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		containers := "[]"
		if strings.Contains(r.URL.Query().Get("filters"), "com.docker.compose.project=taken") {
			containers = `[{"Id":"other"}]`
		}
		_, _ = io.WriteString(w, containers)
	}))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /stacks", ListStacks(catalog, dc))
	mux.HandleFunc("POST /stacks", CreateStack(catalog, dc))
	mux.HandleFunc("POST /stacks/sync", SyncStacks(catalog))
	mux.HandleFunc("GET /stacks/{name}", ReadStack(catalog))
	mux.HandleFunc("PUT /stacks/{name}", UpdateStack(catalog))
	mux.HandleFunc("GET /stacks/{name}/status", ReadStackStatus(catalog, dc))
	mux.HandleFunc("DELETE /stacks/{name}", DeleteStack(catalog, dc))
	mux.HandleFunc("POST /stacks/{name}/deploy", DeployStack(catalog, dc, time.Minute, time.Minute))
	mux.HandleFunc("POST /stacks/{name}/stop", StopStack(catalog, dc, time.Minute, time.Minute))
	mux.HandleFunc("POST /stacks/{name}/restart", RestartStack(catalog, dc, time.Minute, time.Minute))
	mux.HandleFunc("POST /stacks/{name}/teardown", TeardownStack(catalog, dc, time.Minute, time.Minute))
	mux.HandleFunc("GET /stacks/{name}/versions", ListStackVersions(catalog))
	mux.HandleFunc("GET /stacks/{name}/versions/{version}", ReadStackVersion(catalog))
	mux.HandleFunc("POST /stacks/{name}/versions/{version}/restore", RestoreStackVersion(catalog))
	mux.HandleFunc("GET /envs/global", ReadGlobalEnv(catalog))
	mux.HandleFunc("PUT /envs/global", WriteGlobalEnv(catalog))
	return mux, catalog, stacksDir
}

// send makes a request, with body as JSON unless it's a string, which is sent as it is.
func send(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, ok := body.(string)
	if !ok && body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		raw = string(encoded)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(raw)))
	return w
}

// mustDecode decodes the body of a response that has the status, and stops the test otherwise.
func mustDecode[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if w.Code != status {
		t.Fatalf("want status %d, got %d: %s", status, w.Code, w.Body.String())
	}
	var v T
	if err := json.NewDecoder(w.Body).Decode(&v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return v
}

func TestStacks(t *testing.T) {
	h, _, _ := newStackServer(t)
	if got := mustDecode[[]stackSummary](t, send(t, h, http.MethodGet, "/stacks", nil), http.StatusOK); got == nil || len(got) != 0 {
		t.Fatalf("want an empty list, got %v", got)
	}

	body := createStackRequest{Name: "web", ComposeFileText: testCompose, EnvFileText: "A=1"}
	created := mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)
	read := mustDecode[stackDetail](t, send(t, h, http.MethodGet, "/stacks/web", nil), http.StatusOK)
	want := stackDetail{ComposeFileText: testCompose, EnvFileText: "A=1", MissingVariables: []string{}}
	want.Version, want.ContentHash = created.Version, created.ContentHash
	if diff := cmp.Diff(want, read); diff != "" {
		t.Errorf("created mismatch (-want +got):\n%s", diff)
	}

	change := updateStackRequest{ComposeFileText: testCompose + "    restart: always\n", EnvFileText: "A=2", ContentHash: created.ContentHash}
	updated := mustDecode[updateStackResponse](t, send(t, h, http.MethodPut, "/stacks/web", change), http.StatusOK)
	if updated.Version == created.Version || updated.ContentHash == created.ContentHash {
		t.Errorf("want a new version and hash, got %+v", updated)
	}
	// the hash that was loaded before the update no longer works
	if w := send(t, h, http.MethodPut, "/stacks/web", change); w.Code != http.StatusConflict {
		t.Errorf("stale update: want 409, got %d: %s", w.Code, w.Body.String())
	}

	read = mustDecode[stackDetail](t, send(t, h, http.MethodGet, "/stacks/web", nil), http.StatusOK)
	want.Version, want.ContentHash, want.ComposeFileText, want.EnvFileText = updated.Version, updated.ContentHash, change.ComposeFileText, change.EnvFileText
	if diff := cmp.Diff(want, read); diff != "" {
		t.Errorf("updated mismatch (-want +got):\n%s", diff)
	}
	// it holds env values
	if got := send(t, h, http.MethodGet, "/stacks/web", nil).Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("want Cache-Control no-store, got %q", got)
	}
	list := mustDecode[[]stackSummary](t, send(t, h, http.MethodGet, "/stacks", nil), http.StatusOK)
	if diff := cmp.Diff([]stackSummary{{Name: "web", Version: updated.Version, State: stacks.StateNone}}, list); diff != "" {
		t.Errorf("list mismatch (-want +got):\n%s", diff)
	}

	if w := send(t, h, http.MethodDelete, "/stacks/web", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: want 204, got %d: %s", w.Code, w.Body.String())
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if w := send(t, h, method, "/stacks/web", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s after delete: want 404, got %d", method, w.Code)
		}
	}
}

func TestStacks_MissingVariables(t *testing.T) {
	h, _, _ := newStackServer(t)
	body := createStackRequest{Name: "web", ComposeFileText: testCompose + "    labels:\n      v: ${V}\n"}

	created := mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)
	if diff := cmp.Diff([]string{"V"}, created.MissingVariables); diff != "" {
		t.Errorf("want V to be missing (-want +got):\n%s", diff)
	}

	global := mustDecode[globalEnv](t, send(t, h, http.MethodGet, "/envs/global", nil), http.StatusOK)
	send(t, h, http.MethodPut, "/envs/global", globalEnv{EnvFileText: "V=1", ContentHash: global.ContentHash})
	read := mustDecode[stackDetail](t, send(t, h, http.MethodGet, "/stacks/web", nil), http.StatusOK)
	if diff := cmp.Diff([]string{}, read.MissingVariables); diff != "" {
		t.Errorf("want nothing missing (-want +got):\n%s", diff)
	}
}

func TestStacks_EnvNoLongerParses(t *testing.T) {
	h, _, _ := newStackServer(t)
	global := mustDecode[globalEnv](t, send(t, h, http.MethodGet, "/envs/global", nil), http.StatusOK)
	global = mustDecode[globalEnv](t, send(t, h, http.MethodPut, "/envs/global", globalEnv{EnvFileText: "X=1", ContentHash: global.ContentHash}), http.StatusOK)
	body := createStackRequest{Name: "web", ComposeFileText: testCompose, EnvFileText: "A=${X:?needed}"}
	mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)

	mustDecode[globalEnv](t, send(t, h, http.MethodPut, "/envs/global", globalEnv{ContentHash: global.ContentHash}), http.StatusOK)

	// the stack can still be opened, to be fixed
	read := mustDecode[stackDetail](t, send(t, h, http.MethodGet, "/stacks/web", nil), http.StatusOK)
	if read.MissingVariables != nil || read.EnvFileText != body.EnvFileText {
		t.Errorf("want the stack with unknown missing variables, got %+v", read)
	}
}

func TestStacks_Rejects(t *testing.T) {
	h, _, _ := newStackServer(t)
	valid := createStackRequest{Name: "web", ComposeFileText: testCompose}
	mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", valid), http.StatusCreated)

	tests := []struct {
		name, method, path string
		body               any
		status             int
		contains           string
	}{
		{"name", "POST", "/stacks", createStackRequest{Name: "Web", ComposeFileText: testCompose}, 400, "lowercase"},
		{"compose", "POST", "/stacks", createStackRequest{Name: "db", ComposeFileText: testCompose + "    nonsense: 1\n"}, 400, "nonsense"},
		{"env", "POST", "/stacks", createStackRequest{Name: "db", ComposeFileText: testCompose, EnvFileText: `A="open`}, 400, "line 1"},
		{"reserved key", "POST", "/stacks", createStackRequest{Name: "db", ComposeFileText: testCompose, EnvFileText: "PATH=/x"}, 400, "PATH"},
		{"tilde", "POST", "/stacks", createStackRequest{Name: "db", ComposeFileText: testCompose + "    volumes: ['~/d:/d']\n"}, 400, "full path"},
		// nothing about the database follows
		{"exists", "POST", "/stacks", valid, 409, "failed to create stack: stack already exists\n"},
		{"other project", "POST", "/stacks", createStackRequest{Name: "taken", ComposeFileText: testCompose}, 409, "outside nawa"},
		{"read by a bad name", "GET", "/stacks/Web", nil, 400, "lowercase"},
		{"delete by a bad name", "DELETE", "/stacks/Web", nil, 400, "lowercase"},
		{"update of nothing", "PUT", "/stacks/none", updateStackRequest{ComposeFileText: testCompose}, 404, "not found"},
		{"not JSON", "POST", "/stacks", "{", 400, "invalid request body"},
		{"too large", "POST", "/stacks", createStackRequest{Name: "db", ComposeFileText: strings.Repeat("a", maxStackBody)}, 413, "1 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := send(t, h, tt.method, tt.path, tt.body)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.contains) {
				t.Errorf("want %d with %q, got %d: %.300s", tt.status, tt.contains, w.Code, w.Body.String())
			}
		})
	}
	list := mustDecode[[]stackSummary](t, send(t, h, http.MethodGet, "/stacks", nil), http.StatusOK)
	if len(list) != 1 {
		t.Errorf("want only the first stack, got %v", list)
	}
}

func TestStacks_ExistsWithContainers(t *testing.T) {
	h, catalog, _ := newStackServer(t)
	// saved directly, as the API refuses a project that has containers
	if _, err := catalog.Create(t.Context(), "taken", testCompose, ""); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	w := send(t, h, http.MethodPost, "/stacks", createStackRequest{Name: "taken", ComposeFileText: testCompose})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "already exists in nawa") {
		t.Errorf("want 409 already exists, got %d: %s", w.Code, w.Body.String())
	}
}

// Compose quotes env values in its errors. The user may see them, the logs must not.
func TestStacks_SecretNotLogged(t *testing.T) {
	var logs bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })

	body := createStackRequest{Name: "web", ComposeFileText: testCompose + "    ports: ['${PORT}:80']\n", EnvFileText: "PORT=hunter2"}
	h, _, _ := newStackServer(t)
	w := send(t, h, http.MethodPost, "/stacks", body)

	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "hunter2") {
		t.Errorf("want compose's reason, got %d: %s", w.Code, w.Body.String())
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), "hunter2") {
		t.Errorf("want a log without the env, got %q", logs.String())
	}
}

func TestSyncStacks(t *testing.T) {
	h, _, stacksDir := newStackServer(t)
	place := func(name, content string) {
		t.Helper()
		folder := filepath.Join(stacksDir, name)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "compose.yaml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() string {
		t.Helper()
		w := send(t, h, http.MethodPost, "/stacks/sync", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("want 200, got %d %s", w.Code, w.Body)
		}
		return strings.TrimSpace(w.Body.String())
	}

	place("web", testCompose)
	if got := sync(); got != `{"added":["web"],"failed":[]}` {
		t.Errorf("want web to be added, got %s", got)
	}
	// nothing is added the second time, even though the file changed
	place("web", testCompose+"  b:\n    image: redis\n")
	if got := sync(); got != `{"added":[],"failed":[]}` {
		t.Errorf("want nothing added, got %s", got)
	}
	if got := send(t, h, http.MethodGet, "/stacks", nil).Body.String(); !strings.Contains(got, `"name":"web"`) {
		t.Errorf("want web in the list, got %s", got)
	}

	place("web", "\xff")
	place("db", "\xff")
	why := stacks.ErrUnusableFile.Error()
	want := `{"added":[],"failed":[{"name":"db","error":"` + why + `"},{"name":"web","error":"` + why + `"}]}`
	if got := sync(); got != want {
		t.Errorf("want %s, got %s", want, got)
	}
}
