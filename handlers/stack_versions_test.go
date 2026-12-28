package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// compose accepts this only if PORT is a number, or unset
const portCompose = testCompose + "    ports: ['${PORT}:80']\n"

func TestStackVersions(t *testing.T) {
	h, _, _ := newStackServer(t)
	body := createStackRequest{Name: "web", ComposeFileText: portCompose, EnvFileText: "PORT=8080"}
	first := mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)
	change := updateStackRequest{ComposeFileText: testCompose, ContentHash: first.ContentHash}
	second := mustDecode[updateStackResponse](t, send(t, h, http.MethodPut, "/stacks/web", change), http.StatusOK)

	path := "/stacks/web/versions/" + first.Version
	old := mustDecode[stackVersionDetail](t, send(t, h, http.MethodGet, path, nil), http.StatusOK)
	if old.Version != first.Version || old.ComposeFileText != portCompose || old.CreatedAt.IsZero() {
		t.Errorf("want the first version, got %+v", old)
	}

	// PORT has been removed since, which saves with a warning
	if diff := cmp.Diff([]string{"PORT"}, old.MissingVariables); diff != "" {
		t.Errorf("want the version to need PORT (-want +got):\n%s", diff)
	}
	restore := restoreStackRequest{ContentHash: second.ContentHash}
	restored := mustDecode[restoreStackResponse](t, send(t, h, http.MethodPost, path+"/restore", restore), http.StatusOK)
	if diff := cmp.Diff([]string{"PORT"}, restored.MissingVariables); diff != "" {
		t.Errorf("want PORT to be missing (-want +got):\n%s", diff)
	}
	read := mustDecode[stackDetail](t, send(t, h, http.MethodGet, "/stacks/web", nil), http.StatusOK)
	if read.ComposeFileText != portCompose || read.Version != restored.Version || read.ContentHash != restored.ContentHash {
		t.Errorf("want the restored stack, got %+v", read)
	}

	list := mustDecode[[]stackVersionSummary](t, send(t, h, http.MethodGet, "/stacks/web/versions", nil), http.StatusOK)
	got := make([][2]string, 0, len(list))
	for _, v := range list {
		got = append(got, [2]string{v.Version, v.RestoredFrom})
	}
	want := [][2]string{{restored.Version, first.Version}, {second.Version, ""}, {first.Version, ""}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
}

func TestStackVersions_Rejects(t *testing.T) {
	h, _, _ := newStackServer(t)
	body := createStackRequest{Name: "web", ComposeFileText: portCompose}
	first := mustDecode[createStackResponse](t, send(t, h, http.MethodPost, "/stacks", body), http.StatusCreated)
	change := updateStackRequest{ComposeFileText: testCompose, EnvFileText: "PORT=none", ContentHash: first.ContentHash}
	second := mustDecode[updateStackResponse](t, send(t, h, http.MethodPut, "/stacks/web", change), http.StatusOK)

	restore := "/stacks/web/versions/" + first.Version + "/restore"
	tests := []struct {
		name, method, path string
		body               any
		status             int
		contains           string
	}{
		{"list of nothing", "GET", "/stacks/none/versions", nil, 404, "not found"},
		{"list by a bad name", "GET", "/stacks/Web/versions", nil, 400, "lowercase"},
		{"unknown version", "GET", "/stacks/web/versions/none", nil, 404, "not found"},
		{"restore unknown", "POST", "/stacks/web/versions/none/restore", restoreStackRequest{}, 404, "not found"},
		{"refused by compose", "POST", restore, restoreStackRequest{ContentHash: second.ContentHash}, 400, "none"},
		{"not JSON", "POST", restore, "{", 400, "invalid request body"},
		{"too large", "POST", restore, restoreStackRequest{ContentHash: strings.Repeat("a", maxStackBody)}, 413, "1 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := send(t, h, tt.method, tt.path, tt.body)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.contains) {
				t.Errorf("want %d with %q, got %d: %.300s", tt.status, tt.contains, w.Code, w.Body.String())
			}
		})
	}

	// an env that compose accepts, so only the old hash stands in the way
	change = updateStackRequest{ComposeFileText: testCompose, ContentHash: second.ContentHash}
	mustDecode[updateStackResponse](t, send(t, h, http.MethodPut, "/stacks/web", change), http.StatusOK)
	w := send(t, h, http.MethodPost, restore, restoreStackRequest{ContentHash: second.ContentHash})
	if w.Code != http.StatusConflict {
		t.Errorf("stale restore: want 409, got %d: %s", w.Code, w.Body.String())
	}
}
