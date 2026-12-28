package handlers

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
	"github.com/occamist/nawa/stacks"
)

func TestStackStatus(t *testing.T) {
	fakeDocker(t, "exit 0")
	h, catalog, stacksDir := newStackServer(t)
	body := createStackRequest{Name: "web", ComposeFileText: testCompose, EnvFileText: "A=1"}
	created := mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)
	if w := send(t, h, http.MethodPost, "/stacks/web/deploy", nil); w.Body.String() != "event: done\ndata:\n\n" {
		t.Fatalf("deploy: got %d: %q", w.Code, w.Body.String())
	}

	// the daemon once compose has made the container
	dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"Id":"abc","Names":["/web-a-1"],"State":"running","Labels":{
			"com.docker.compose.project.working_dir":%q,"com.docker.compose.service":"a",
			"com.docker.compose.config-hash":"h1"}}]`,
			filepath.Join(stacksDir, "web"))
	}))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stacks", ListStacks(catalog, dc))
	mux.HandleFunc("GET /stacks/{name}/status", ReadStackStatus(catalog, dc))

	got := mustDecode[stackStatusResponse](t, send(t, mux, http.MethodGet, "/stacks/web/status", nil), http.StatusOK)
	if got.DeployedAt == nil {
		t.Error("want the time of the deploy")
	}
	got.DeployedAt = nil
	if got.Undeployed == nil || *got.Undeployed {
		t.Errorf("want nothing to deploy, got %v", got.Undeployed)
	}
	got.Undeployed = nil
	want := stackStatusResponse{
		State:           stacks.StateRunning,
		Containers:      []stackContainer{{ID: "abc", Name: "web-a-1", Service: "a", State: "running"}},
		DeployedVersion: created.Version,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("status mismatch (-want +got):\n%s", diff)
	}
	list := mustDecode[[]stackSummary](t, send(t, mux, http.MethodGet, "/stacks", nil), http.StatusOK)
	if len(list) != 1 || list[0].State != stacks.StateRunning {
		t.Errorf("want web to be running, got %+v", list)
	}
	if w := send(t, mux, http.MethodGet, "/stacks/nope/status", nil); w.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStacks_DockerDown(t *testing.T) {
	_, catalog, _ := newStackServer(t)
	if _, err := catalog.Create(t.Context(), "web", testCompose, ""); err != nil {
		t.Fatal(err)
	}
	dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"daemon is down"}`)
	}))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stacks", ListStacks(catalog, dc))
	mux.HandleFunc("GET /stacks/{name}/status", ReadStackStatus(catalog, dc))

	// still listed, so that it can be opened
	list := mustDecode[[]stackSummary](t, send(t, mux, http.MethodGet, "/stacks", nil), http.StatusOK)
	if len(list) != 1 || list[0].State != "" {
		t.Errorf("want web without a state, got %+v", list)
	}
	if w := send(t, mux, http.MethodGet, "/stacks/web/status", nil); w.Code != http.StatusInternalServerError {
		t.Errorf("want 500, got %d: %s", w.Code, w.Body.String())
	}
}
