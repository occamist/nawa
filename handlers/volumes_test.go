package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

func listVolumes(t *testing.T, handler http.HandlerFunc) []volumeSummary {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/volumes", nil)
	w := httptest.NewRecorder()

	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var volumes []volumeSummary
	if err := json.NewDecoder(w.Body).Decode(&volumes); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	return volumes
}

// listMeasuredVolume lists volumes until the named one has a size, which is measured in the background.
func listMeasuredVolume(t *testing.T, handler http.HandlerFunc, name string) volumeSummary {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		volumes := listVolumes(t, handler)
		i := slices.IndexFunc(volumes, func(v volumeSummary) bool { return v.Name == name })
		if i == -1 {
			t.Fatalf("%q not found in volume list", name)
		}
		if volumes[i].Size != "N/A" {
			return volumes[i]
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q was not measured in time", name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestListVolumes(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	// no name, so docker picks a random one that can't collide with a real volume
	created, err := dc.VolumeCreate(t.Context(), volume.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create volume: %v", err)
	}
	defer func() {
		if err := dc.VolumeRemove(t.Context(), created.Name, false); err != nil {
			t.Errorf("failed to remove volume %q: %v", created.Name, err)
		}
	}()

	handler := ListVolumes(dc)
	got := listMeasuredVolume(t, handler, created.Name)
	if got.Created == 0 {
		t.Errorf("want created to be set, got 0")
	}
	if diff := cmp.Diff("0", got.Size); diff != "" {
		t.Errorf("size mismatch (-want +got):\n%s", diff)
	}
}

// newFakeVolumeClient serves canned responses keyed by "volumes", "containers" and "df".
func newFakeVolumeClient(t *testing.T, responses map[string]string) *client.Client {
	t.Helper()
	serve := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, responses[name]); err != nil {
				t.Errorf("failed to write fake response: %v", err)
			}
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{version}/volumes", serve("volumes"))
	mux.HandleFunc("GET /{version}/containers/json", serve("containers"))
	mux.HandleFunc("GET /{version}/system/df", serve("df"))
	return dockertest.NewFakeClient(t, mux)
}

func TestListVolumes_Summaries(t *testing.T) {
	dc := newFakeVolumeClient(t, map[string]string{
		"volumes": `{"Volumes":[
			{"Name":"unmeasured","Driver":"vieux/sshfs:latest","Mountpoint":"/mnt/unmeasured"},
			{"Name":"data","Driver":"local","Mountpoint":"/mnt/data","CreatedAt":"2026-01-02T03:04:05+01:00"},
			{"Name":"empty","Driver":"local","Mountpoint":"/mnt/empty","CreatedAt":"2026-01-02T03:04:05Z"},
			{"Name":"unavailable","Driver":"local","Mountpoint":"/mnt/unavailable"}
		]}`,
		"containers": `[
			{"Id":"c1","Names":["/db"],"Mounts":[
				{"Type":"volume","Name":"data","Destination":"/b"},
				{"Type":"volume","Name":"data","Destination":"/a"},
				{"Type":"bind","Source":"/etc","Destination":"/etc"}
			]},
			{"Id":"c2","Names":["/backup"],"Mounts":[{"Type":"volume","Name":"data","Destination":"/c"}]}
		]`,
		"df": `{"Volumes":[
			{"Name":"data","UsageData":{"Size":2048,"RefCount":2}},
			{"Name":"empty","UsageData":{"Size":0,"RefCount":0}},
			{"Name":"unavailable","UsageData":{"Size":-1,"RefCount":-1}}
		]}`,
	})
	defer func() { _ = dc.Close() }()

	handler := ListVolumes(dc)
	listMeasuredVolume(t, handler, "data") // wait for the sizes to be cached
	got := listVolumes(t, handler)

	want := []volumeSummary{
		{
			Name: "data", Driver: "local", Mountpoint: "/mnt/data", Created: 1767319445, Size: "2048",
			Containers: []volumeContainer{
				{ID: "c1", Name: "db", Paths: []string{"/a", "/b"}},
				{ID: "c2", Name: "backup", Paths: []string{"/c"}},
			},
		},
		{Name: "empty", Driver: "local", Mountpoint: "/mnt/empty", Created: 1767323045, Size: "0", Containers: []volumeContainer{}},
		{Name: "unavailable", Driver: "local", Mountpoint: "/mnt/unavailable", Size: "N/A", Containers: []volumeContainer{}},
		{Name: "unmeasured", Driver: "vieux/sshfs:latest", Mountpoint: "/mnt/unmeasured", Size: "N/A", Containers: []volumeContainer{}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestListVolumes_Empty(t *testing.T) {
	dc := newFakeVolumeClient(t, map[string]string{
		"volumes":    `{"Volumes":null}`,
		"containers": `[]`,
		"df":         `{"Volumes":null}`,
	})
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/volumes", nil)
	w := httptest.NewRecorder()

	handler := ListVolumes(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	want := "[]\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestRemoveVolume(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	// no name, so docker picks a random one that can't collide with a real volume
	created, err := dc.VolumeCreate(t.Context(), volume.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create volume: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/volumes/"+created.Name, nil)
	req.SetPathValue("name", created.Name)
	w := httptest.NewRecorder()

	handler := RemoveVolume(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusNoContent, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	if _, err := dc.VolumeInspect(t.Context(), created.Name); err == nil {
		t.Errorf("volume %q not removed", created.Name)
	}
}

func TestRemoveVolume_InvalidName(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/volumes/bad", nil)
	req.SetPathValue("name", "../bad")
	w := httptest.NewRecorder()

	handler := RemoveVolume(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "invalid volume name\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}
