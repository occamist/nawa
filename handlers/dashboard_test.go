package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

func TestDashboard(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	dockertest.PullImage(t, dc, testImage)
	t.Cleanup(dockertest.RemoveImageFunc(t, dc, testImage))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/dashboard", nil)
	w := httptest.NewRecorder()

	handler := Dashboard(dc)
	handler(w, req)
	if !cmp.Equal(w.Code, http.StatusOK) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var d dashboard
	if err := json.NewDecoder(w.Body).Decode(&d); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if d.Containers.Total != d.Containers.Running+d.Containers.Stopped {
		t.Errorf("containers total mismatch: total=%d running=%d stopped=%d",
			d.Containers.Total, d.Containers.Running, d.Containers.Stopped)
	}
	if d.Images.Total != d.Images.InUse+d.Images.Unused {
		t.Errorf("images total mismatch: total=%d in_use=%d unused=%d",
			d.Images.Total, d.Images.InUse, d.Images.Unused)
	}
	if d.Volumes.Total != d.Volumes.InUse+d.Volumes.Unused {
		t.Errorf("volumes total mismatch: total=%d in_use=%d unused=%d",
			d.Volumes.Total, d.Volumes.InUse, d.Volumes.Unused)
	}
	if d.Networks.Total != d.Networks.InUse+d.Networks.Unused {
		t.Errorf("networks total mismatch: total=%d in_use=%d unused=%d",
			d.Networks.Total, d.Networks.InUse, d.Networks.Unused)
	}
}

func TestDashboard_Counts(t *testing.T) {
	endpoints := func(networks map[string]string) *container.NetworkSettingsSummary {
		settings := &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{}}
		for name, id := range networks {
			settings.Networks[name] = &network.EndpointSettings{NetworkID: id}
		}
		return settings
	}
	responses := map[string]any{
		"containers/json": []container.Summary{
			{
				ID: "c1", State: "running", Names: []string{"/web"}, ImageID: "sha256:i1",
				NetworkSettings: endpoints(map[string]string{"bridge": "b1", "app_net": "n1"}),
			},
			{
				// stopped, so it has no network ID, but it still mounts the volume "data"
				ID: "c2", State: "exited", Names: []string{"/old"}, ImageID: "sha256:i1",
				Mounts:          []container.MountPoint{{Type: mount.TypeVolume, Name: "data"}, {Type: mount.TypeBind}},
				NetworkSettings: endpoints(map[string]string{"old_net": ""}),
			},
		},
		"images/json": []image.Summary{{ID: "sha256:i1"}, {ID: "sha256:i2"}},
		"volumes":     volume.ListResponse{Volumes: []*volume.Volume{{Name: "data"}, {Name: "spare"}}},
		"networks": []network.Summary{
			{ID: "b1", Name: "bridge"},
			{ID: "h1", Name: "host"},
			{ID: "z1", Name: "none"},
			{ID: "n1", Name: "app_net"},
			{ID: "n2", Name: "old_net"},
			{ID: "n3", Name: "idle_net"},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{version}/{resource...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(responses[r.PathValue("resource")]); err != nil {
			t.Errorf("failed to write fake response: %v", err)
		}
	})
	dc := dockertest.NewFakeClient(t, mux)
	defer func() { _ = dc.Close() }()

	handler := Dashboard(dc)
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/dashboard", nil))
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	var got dashboard
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// c2 is stopped but still mounts "data", so the volume is in use. Its network old_net and the
	// untouched idle_net are unused, and only app_net has a running container.
	want := dashboard{
		Containers: containerCounts{Total: 2, Running: 1, Stopped: 1},
		Images:     resourceCounts{Total: 2, InUse: 1, Unused: 1},
		Volumes:    resourceCounts{Total: 2, InUse: 1, Unused: 1},
		Networks:   resourceCounts{Total: 3, InUse: 1, Unused: 2},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestDashboard_DaemonError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{version}/{resource...}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		if _, err := io.WriteString(w, `{"message":"boom"}`); err != nil {
			t.Errorf("failed to write fake response: %v", err)
		}
	})
	dc := dockertest.NewFakeClient(t, mux)
	defer func() { _ = dc.Close() }()

	handler := Dashboard(dc)
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/dashboard", nil))
	if want := "failed to list containers: Error response from daemon: boom\n"; !cmp.Equal(http.StatusInternalServerError, w.Code) || !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want status = 500 and body = %q, got status = %d and body = %q", want, w.Code, w.Body.String())
	}
}
