package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

func TestListNetworks(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	name := fmt.Sprintf("nawa-test-%d", time.Now().UnixNano())
	created, err := dc.NetworkCreate(t.Context(), name, network.CreateOptions{
		Driver: "bridge",
		IPAM: &network.IPAM{
			Config: []network.IPAMConfig{{Subnet: "10.250.123.0/24", Gateway: "10.250.123.1"}},
		},
	})
	if err != nil {
		t.Fatalf("failed to create network: %v", err)
	}
	defer func() {
		if err := dc.NetworkRemove(t.Context(), created.ID); err != nil {
			t.Errorf("failed to remove network %q: %v", name, err)
		}
	}()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/networks", nil)
	w := httptest.NewRecorder()

	handler := ListNetworks(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var networks []networkSummary
	if err := json.NewDecoder(w.Body).Decode(&networks); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	i := slices.IndexFunc(networks, func(n networkSummary) bool { return n.ID == created.ID })
	if i == -1 {
		t.Fatalf("%q not found in network list", name)
	}
	got := networks[i]
	if got.Created == 0 {
		t.Errorf("want created to be set, got 0")
	}
	got.Created = 0
	want := networkSummary{
		ID:      created.ID,
		Name:    name,
		Status:  networkStatusUnused,
		Driver:  "bridge",
		Subnet:  "10.250.123.0/24",
		Gateway: "10.250.123.1",
		Scope:   "local",
		// empty, not null
		Containers: []networkContainer{},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// newFakeNetworkListClient serves canned responses for the two calls ListNetworks makes.
// Like a real daemon, the network list carries no containers, those only come from the container list.
func newFakeNetworkListClient(t *testing.T, networks, containers string) *client.Client {
	t.Helper()
	serve := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, body); err != nil {
				t.Errorf("failed to write fake response: %v", err)
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{version}/networks", serve(networks))
	mux.HandleFunc("GET /{version}/containers/json", serve(containers))
	return dockertest.NewFakeClient(t, mux)
}

func TestListNetworks_Summaries(t *testing.T) {
	dc := newFakeNetworkListClient(t, `[
		{"Id":"id-z","Name":"zeta","Driver":"bridge","Scope":"local","Created":"2026-01-02T03:04:05Z","Internal":true,
		 "IPAM":{"Config":[{"Subnet":"172.20.0.0/16","Gateway":"172.20.0.1"}]}},
		{"Id":"id-b","Name":"bridge","Driver":"bridge","Scope":"local","Created":"2026-01-02T03:04:05Z",
		 "IPAM":{"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]}},
		{"Id":"id-h","Name":"host","Driver":"host","Scope":"local","Created":"2026-01-02T03:04:05Z","IPAM":{"Config":[]}},
		{"Id":"id-n","Name":"none","Driver":"null","Scope":"local"},
		{"Id":"id-m","Name":"multi","Driver":"bridge","Scope":"local",
		 "IPAM":{"Config":[{"Gateway":"orphan"},{"Subnet":"10.1.0.0/24","Gateway":"10.1.0.1"},{"Subnet":"fd00::/64","Gateway":"fd00::1"}]}},
		{"Id":"id-o","Name":"mesh","Driver":"overlay","Scope":"swarm","IPAM":{"Config":[{"Subnet":"10.0.1.0/24"}]}}
	]`, `[
		{"Id":"c1","Names":["/db"],"NetworkSettings":{"Networks":{"zeta":{"NetworkID":"id-z"},"bridge":{"NetworkID":"id-b"}}}},
		{"Id":"c2","Names":["/api"],"NetworkSettings":{"Networks":{"zeta":{"NetworkID":"id-z"}}}},
		{"Id":"c3","Names":["/no-endpoint"],"NetworkSettings":{"Networks":{"multi":{"NetworkID":""},"gone":null}}},
		{"Id":"c4","Names":["/no-settings"]}
	]`)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/networks", nil)
	w := httptest.NewRecorder()

	handler := ListNetworks(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var got []networkSummary
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	none := []networkContainer{}
	want := []networkSummary{
		// bridge has a container attached and is still builtin
		{ID: "id-b", Name: "bridge", Status: networkStatusBuiltin, Driver: "bridge", Subnet: "172.17.0.0/16", Gateway: "172.17.0.1", Created: 1767323045, Scope: "local", Containers: []networkContainer{{ID: "c1", Name: "db"}}},
		{ID: "id-h", Name: "host", Status: networkStatusBuiltin, Driver: "host", Created: 1767323045, Scope: "local", Containers: none},
		// the first entry with a subnet wins, a gateway alone doesn't count
		{ID: "id-o", Name: "mesh", Status: networkStatusUnused, Driver: "overlay", Subnet: "10.0.1.0/24", Scope: "swarm", Containers: none},
		// an endpoint without a network id isn't attached
		{ID: "id-m", Name: "multi", Status: networkStatusUnused, Driver: "bridge", Subnet: "10.1.0.0/24", Gateway: "10.1.0.1", Scope: "local", Containers: none},
		{ID: "id-n", Name: "none", Status: networkStatusBuiltin, Driver: "null", Scope: "local", Containers: none},
		// containers are sorted by name
		{ID: "id-z", Name: "zeta", Status: networkStatusInUse, Driver: "bridge", Subnet: "172.20.0.0/16", Gateway: "172.20.0.1", Created: 1767323045, Scope: "local", Internal: true, Containers: []networkContainer{{ID: "c2", Name: "api"}, {ID: "c1", Name: "db"}}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestListNetworks_Containers runs a real container because the network list endpoint
// doesn't report attached containers, only the container list does.
func TestListNetworks_Containers(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	const busybox = "busybox:latest"
	dockertest.PullImage(t, dc, busybox)

	name := fmt.Sprintf("nawa-test-%d", time.Now().UnixNano())
	created, err := dc.NetworkCreate(t.Context(), name, network.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create network: %v", err)
	}
	// cleanups run last in, first out: the container must go before its network
	t.Cleanup(func() {
		if err := dc.NetworkRemove(context.WithoutCancel(t.Context()), created.ID); err != nil {
			t.Errorf("failed to remove network %q: %v", name, err)
		}
	})

	containerName := name + "-c"
	resp, err := dc.ContainerCreate(t.Context(),
		&container.Config{Image: busybox, Cmd: []string{"sleep", "60"}},
		&container.HostConfig{NetworkMode: container.NetworkMode(name)},
		nil, nil, containerName)
	if err != nil {
		t.Fatalf("failed to create container: %v", err)
	}
	t.Cleanup(dockertest.RemoveContainerFunc(t, dc, resp.ID))
	if err := dc.ContainerStart(t.Context(), resp.ID, container.StartOptions{}); err != nil {
		t.Fatalf("failed to start container: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/networks", nil)
	w := httptest.NewRecorder()

	handler := ListNetworks(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var networks []networkSummary
	if err := json.NewDecoder(w.Body).Decode(&networks); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	i := slices.IndexFunc(networks, func(n networkSummary) bool { return n.ID == created.ID })
	if i == -1 {
		t.Fatalf("%q not found in network list", name)
	}
	if diff := cmp.Diff(networkStatusInUse, networks[i].Status); diff != "" {
		t.Errorf("status mismatch (-want +got):\n%s", diff)
	}
	want := []networkContainer{{ID: resp.ID, Name: containerName}}
	if diff := cmp.Diff(want, networks[i].Containers); diff != "" {
		t.Errorf("containers mismatch (-want +got):\n%s", diff)
	}
}

func TestListNetworks_Empty(t *testing.T) {
	dc := newFakeNetworkListClient(t, `[]`, `[]`)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/networks", nil)
	w := httptest.NewRecorder()

	handler := ListNetworks(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusOK, w.Code) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}
	want := "[]\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestRemoveNetwork(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	name := fmt.Sprintf("nawa-test-%d", time.Now().UnixNano())
	created, err := dc.NetworkCreate(t.Context(), name, network.CreateOptions{})
	if err != nil {
		t.Fatalf("failed to create network: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/networks/"+created.ID, nil)
	req.SetPathValue("id", created.ID)
	w := httptest.NewRecorder()

	handler := RemoveNetwork(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusNoContent, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	if _, err := dc.NetworkInspect(t.Context(), created.ID, network.InspectOptions{}); err == nil {
		t.Errorf("network %q not removed", name)
	}
}

func TestRemoveNetwork_InvalidID(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/networks/bad", nil)
	req.SetPathValue("id", "../bad")
	w := httptest.NewRecorder()

	handler := RemoveNetwork(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "invalid network id\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

// newFakeNetworkClient serves an inspect response and a remove status for any network id.
// The returned counter holds the number of remove calls that reached the daemon.
func newFakeNetworkClient(t *testing.T, inspectStatus int, inspectBody string, removeStatus int) (*client.Client, *atomic.Int32) {
	t.Helper()
	var removes atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{version}/networks/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(inspectStatus)
		_, _ = io.WriteString(w, inspectBody)
	})
	mux.HandleFunc("DELETE /{version}/networks/{id}", func(w http.ResponseWriter, _ *http.Request) {
		removes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(removeStatus)
		if removeStatus >= http.StatusBadRequest {
			_, _ = io.WriteString(w, `{"message":"fake daemon error"}`)
		}
	})
	return dockertest.NewFakeClient(t, mux), &removes
}
