package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

type networkContainer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type networkSummary struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Status     string             `json:"status"`     // builtin | in_use | unused
	Driver     string             `json:"driver"`     // bridge, overlay, macvlan, host, null...
	Subnet     string             `json:"subnet"`     // "" if the network has no IPAM subnet
	Gateway    string             `json:"gateway"`    // gateway of that same subnet, "" if none
	Created    int64              `json:"created"`    // unix seconds, 0 if unknown
	Scope      string             `json:"scope"`      // local, swarm, or whatever the daemon reports
	Containers []networkContainer `json:"containers"` // running containers attached to the network
}

func ListNetworks(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		networks, err := dc.NetworkList(r.Context(), network.ListOptions{})
		if err != nil {
			slog.Error("list networks", "err", err)
			http.Error(w, "failed to list networks: "+err.Error(), http.StatusInternalServerError)
			return
		}

		// the network list doesn't include attached containers, so read them from the container list
		containers, err := dc.ContainerList(r.Context(), container.ListOptions{})
		if err != nil {
			slog.Error("list containers", "err", err)
			http.Error(w, "failed to list containers: "+err.Error(), http.StatusInternalServerError)
			return
		}
		usedBy := networkUsers(containers)

		summaries := make([]networkSummary, 0, len(networks))
		for _, n := range networks {
			s := networkSummary{
				ID:         n.ID,
				Name:       n.Name,
				Status:     networkStatus(n.Name, len(usedBy[n.ID])),
				Driver:     n.Driver,
				Scope:      n.Scope,
				Containers: []networkContainer{},
			}
			if users, ok := usedBy[n.ID]; ok {
				s.Containers = users
			}
			s.Subnet, s.Gateway = networkAddress(n)
			if !n.Created.IsZero() {
				s.Created = n.Created.Unix()
			}
			summaries = append(summaries, s)
		}
		slices.SortFunc(summaries, func(a, b networkSummary) int {
			return strings.Compare(a.Name, b.Name)
		})

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(summaries); err != nil {
			http.Error(w, "failed to encode network summaries: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

func RemoveNetwork(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID.MatchString(id) {
			http.Error(w, "invalid network id", http.StatusBadRequest)
			return
		}

		n, err := dc.NetworkInspect(r.Context(), id, network.InspectOptions{})
		if err != nil {
			slog.Error("inspect network", "id", id, "err", err)
			http.Error(w, "failed to inspect network: "+err.Error(), cstatusToCode(err))
			return
		}
		if isBuiltinNetwork(n.Name) {
			http.Error(w, "built-in networks can't be removed", http.StatusForbidden)
			return
		}

		if err := dc.NetworkRemove(r.Context(), n.ID); err != nil {
			slog.Error("remove network", "id", id, "err", err)
			code := cstatusToCode(err)
			// Docker answers 403 for a network that still has containers, but 409 for an in-use volume or container.
			// Use 409 here too, so "in use" looks the same to the client. Other refusals aren't conflicts.
			if cerrdefs.IsPermissionDenied(err) && len(n.Containers) > 0 {
				code = http.StatusConflict
			}
			http.Error(w, "failed to remove network: "+err.Error(), code)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func isBuiltinNetwork(name string) bool {
	// builtinNetworks are the networks docker creates itself and refuses to remove.
	// They are matched by name, their IDs differ from host to host.
	builtinNetworks := []string{"bridge", "host", "none"}
	return slices.Contains(builtinNetworks, name)
}

const (
	networkStatusBuiltin = "builtin"
	networkStatusInUse   = "in_use"
	networkStatusUnused  = "unused"
)

// networkStatus reports builtin first, so bridge stays builtin even with containers attached.
func networkStatus(name string, attached int) string {
	switch {
	case isBuiltinNetwork(name):
		return networkStatusBuiltin
	case attached > 0:
		return networkStatusInUse
	default:
		return networkStatusUnused
	}
}

// networkAddress returns the subnet and its gateway from the first IPAM entry that has a subnet.
// Networks without one, such as host and none, return empty strings.
func networkAddress(n network.Summary) (subnet, gateway string) {
	for _, c := range n.IPAM.Config {
		if c.Subnet != "" {
			return c.Subnet, c.Gateway
		}
	}
	return "", ""
}

// networkUsers maps each network ID to the running containers attached to it, sorted by name.
func networkUsers(containers []container.Summary) map[string][]networkContainer {
	users := make(map[string][]networkContainer)
	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		user := networkContainer{ID: c.ID}
		if len(c.Names) > 0 {
			user.Name = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, ep := range c.NetworkSettings.Networks {
			if ep == nil || ep.NetworkID == "" {
				continue
			}
			users[ep.NetworkID] = append(users[ep.NetworkID], user)
		}
	}
	for _, list := range users {
		slices.SortFunc(list, func(a, b networkContainer) int {
			return strings.Compare(a.Name, b.Name)
		})
	}
	return users
}
