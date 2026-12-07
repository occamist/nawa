package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/docker/docker/client"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

// newFakePruneClient answers every prune call with a canned report, except for the failOn
// resource which gets an error. Each call is recorded in calls as "<resource> <filters>".
func newFakePruneClient(t *testing.T, failOn string, calls *[]string) *client.Client {
	t.Helper()
	reports := map[string]string{
		"containers": `{"ContainersDeleted":["c1","c2"],"SpaceReclaimed":100}`,
		"networks":   `{"NetworksDeleted":["n1"]}`,
		"volumes":    `{"VolumesDeleted":["v1"],"SpaceReclaimed":20}`,
		"images":     `{"ImagesDeleted":[{"Untagged":"a:latest"},{"Deleted":"sha256:1"}],"SpaceReclaimed":3}`,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /{version}/{resource}/prune", func(w http.ResponseWriter, r *http.Request) {
		resource := r.PathValue("resource")
		*calls = append(*calls, resource+" "+r.URL.Query().Get("filters"))

		w.Header().Set("Content-Type", "application/json")
		body := reports[resource]
		if resource == failOn {
			w.WriteHeader(http.StatusInternalServerError)
			body = `{"message":"boom"}`
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("failed to write fake response: %v", err)
		}
	})
	return dockertest.NewFakeClient(t, mux)
}

func TestPrune_InvalidBody(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString("not-json"))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "invalid request body\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_UnknownField(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"volume":"all"}`))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "invalid request body\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_NothingSelected(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString("{}"))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "nothing selected to prune\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_InvalidContainers(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"containers":"all"}`))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := `invalid containers value "all" (allowed: none, stopped)` + "\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_InvalidImages(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"images":"unused"}`))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := `invalid images value "unused" (allowed: none, dangling, all)` + "\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_InvalidNetworks(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"networks":"all"}`))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := `invalid networks value "all" (allowed: none, unused)` + "\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_InvalidVolumes(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"volumes":"stopped"}`))
	w := httptest.NewRecorder()

	handler := Prune(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := `invalid volumes value "stopped" (allowed: none, anonymous, all)` + "\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

const pruneEverything = `{"containers":"stopped","networks":"unused","volumes":"all","images":"all"}`

func TestPrune_Everything(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var got pruneResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	want := pruneResponse{ContainersDeleted: 2, ImagesDeleted: 1, NetworksDeleted: 1, VolumesDeleted: 1, SpaceReclaimed: 123}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("response mismatch (-want +got):\n%s", diff)
	}

	wantCalls := []string{
		"containers ",
		"networks ",
		`volumes {"all":{"true":true}}`,
		`images {"dangling":{"false":true}}`,
	}
	if diff := cmp.Diff(wantCalls, calls); diff != "" {
		t.Errorf("docker calls mismatch (-want +got):\n%s", diff)
	}
}

func TestPrune_DefaultFilters(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(`{"volumes":"anonymous","images":"dangling"}`))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var got pruneResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	want := pruneResponse{ImagesDeleted: 1, VolumesDeleted: 1, SpaceReclaimed: 23}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("response mismatch (-want +got):\n%s", diff)
	}

	wantCalls := []string{"volumes ", "images "}
	if diff := cmp.Diff(wantCalls, calls); diff != "" {
		t.Errorf("docker calls mismatch (-want +got):\n%s", diff)
	}
}

func TestPrune_ContainersFailure(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "containers", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	want := "failed to prune containers: Error response from daemon: boom\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_NetworksFailure(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "networks", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	want := "failed to prune networks: Error response from daemon: boom (already pruned: containers)\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_VolumesFailure(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "volumes", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	want := "failed to prune volumes: Error response from daemon: boom (already pruned: containers, networks)\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPrune_ImagesFailure(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "images", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := httptest.NewRecorder()

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	want := "failed to prune images: Error response from daemon: boom (already pruned: containers, networks, volumes)\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

// fails every body write, this makes the handler's JSON encoding fail
type failingRecorder struct {
	*httptest.ResponseRecorder
}

func (w *failingRecorder) Write([]byte) (int, error) { return 0, errors.New("failed to write") }

func TestPrune_EncodeFailure(t *testing.T) {
	var calls []string
	dc := newFakePruneClient(t, "", &calls)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/host/prune", bytes.NewBufferString(pruneEverything))
	w := &failingRecorder{ResponseRecorder: httptest.NewRecorder()}

	handler := Prune(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d", http.StatusInternalServerError, w.Code)
	}
}
