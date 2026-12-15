package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

func recordContainerRequest(t *testing.T, h http.HandlerFunc, method, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/containers/"+id, nil)
	req.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func TestListContainers(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()
	id := dockertest.RunIdleContainer(t, dc)

	w := recordContainerRequest(t, ListContainers(dc), http.MethodGet, "")
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	var got []containerSummary
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	i := slices.IndexFunc(got, func(c containerSummary) bool { return c.ID == id })
	if i == -1 {
		t.Fatalf("container %q not found in list", id)
	}
	if c := got[i]; c.Image != dockertest.IdleImage || c.State != "running" || c.Ports == nil {
		t.Errorf("want image = %q, state = running and non-nil ports, got %+v", dockertest.IdleImage, c)
	}
}

func TestStartContainer(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()
	id := dockertest.RunIdleContainer(t, dc)
	if err := dc.ContainerStop(t.Context(), id, container.StopOptions{}); err != nil {
		t.Fatalf("failed to stop container: %v", err)
	}

	w := recordContainerRequest(t, StartContainer(dc), http.MethodPost, id)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	var got map[string]string
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if diff := cmp.Diff(map[string]string{"status": "started"}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if !dockertest.IsContainerRunning(t, dc, id) {
		t.Error("container is not running after start")
	}
}

func TestStopContainer(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()
	id := dockertest.RunIdleContainer(t, dc)

	w := recordContainerRequest(t, StopContainer(dc), http.MethodPost, id)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	var got map[string]string
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if diff := cmp.Diff(map[string]string{"status": "stopped"}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if dockertest.IsContainerRunning(t, dc, id) {
		t.Error("container is still running after stop")
	}
}

func TestRemoveContainer(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()
	id := dockertest.RunIdleContainer(t, dc)

	w := recordContainerRequest(t, RemoveContainer(dc), http.MethodDelete, id) // removes a running container too
	if !cmp.Equal(http.StatusNoContent, w.Code) || w.Body.Len() != 0 {
		t.Errorf("want status = 204 and empty body, got status = %d and body = %q", w.Code, w.Body.String())
	}
	if _, err := dc.ContainerInspect(t.Context(), id); err == nil {
		t.Error("container still exists after remove")
	}
}

func TestContainerHandlers_InvalidID(t *testing.T) {
	handlers := map[string]struct {
		h      http.HandlerFunc
		method string
	}{
		"start":  {StartContainer(nil), http.MethodPost},
		"stop":   {StopContainer(nil), http.MethodPost},
		"remove": {RemoveContainer(nil), http.MethodDelete},
	}
	for name, tt := range handlers {
		for _, id := range []string{"", "../x", "-x", "a/b", "abc?force=1"} {
			w := recordContainerRequest(t, tt.h, tt.method, id)
			if want := "invalid container id\n"; !cmp.Equal(http.StatusBadRequest, w.Code) || !cmp.Equal(want, w.Body.String()) {
				t.Errorf("%s %q: want status = 400 and body = %q, got status = %d and body = %q", name, id, want, w.Code, w.Body.String())
			}
		}
	}
}

func TestContainerHandlers_NotFound(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	handlers := map[string]struct {
		h      http.HandlerFunc
		method string
	}{
		"start":  {StartContainer(dc), http.MethodPost},
		"stop":   {StopContainer(dc), http.MethodPost},
		"remove": {RemoveContainer(dc), http.MethodDelete},
	}
	for name, tt := range handlers {
		w := recordContainerRequest(t, tt.h, tt.method, "nawa-does-not-exist")
		if !cmp.Equal(http.StatusInternalServerError, w.Code) {
			t.Errorf("%s: want status = %d, got status = %d\n %s", name, http.StatusInternalServerError, w.Code, w.Body.String())
		}
	}
}
