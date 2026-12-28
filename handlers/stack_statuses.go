package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"

	"github.com/occamist/nawa/stacks"
)

type stackContainer struct {
	ID      string `json:"id"`      // to link to its logs
	Name    string `json:"name"`    // e.g. web-nginx-1
	Service string `json:"service"` // the service in the YAML that it is of, e.g. nginx
	State   string `json:"state"`   // as Docker names it, e.g. running or exited
}

type stackStatusResponse struct {
	State           string           `json:"state"`            // none, running, partial or stopped
	Containers      []stackContainer `json:"containers"`       // ordered by service
	DeployedVersion string           `json:"deployed_version"` // the version last deployed, "" if never
	DeployedAt      *time.Time       `json:"deployed_at"`      // in UTC, null if never deployed
	Undeployed      *bool            `json:"undeployed"`       // a deploy would change something, null if that can't be told
}

// ReadStackStatus responds with the containers of a stack, and how its last deploy compares with it now.
func ReadStackStatus(catalog *stacks.Catalog, dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		containers, err := dc.ContainerList(r.Context(), container.ListOptions{
			All:     true,
			Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+name)),
		})
		if err != nil {
			slog.Error("list containers of stack", "stack", name, "err", err)
			http.Error(w, "failed to list containers of the stack: "+err.Error(), http.StatusInternalServerError)
			return
		}
		status, err := catalog.Status(r.Context(), name, containers)
		if err != nil {
			slog.Error("read stack status", "err", err)
			http.Error(w, "failed to read stack status: "+stackMessage(err), stackStatusCode(err))
			return
		}
		if status.CompareErr != nil {
			slog.Error("compare stack with its containers", "stack", name, "err", status.CompareErr)
		}
		res := stackStatusResponse{
			State:           status.State,
			Containers:      make([]stackContainer, 0, len(status.Containers)),
			DeployedVersion: status.DeployedVersion,
			Undeployed:      status.Undeployed,
		}
		if !status.DeployedAt.IsZero() {
			res.DeployedAt = &status.DeployedAt
		}
		for _, c := range status.Containers {
			containerName := ""
			if len(c.Names) > 0 {
				containerName = strings.TrimPrefix(c.Names[0], "/")
			}
			res.Containers = append(res.Containers, stackContainer{
				ID:      c.ID,
				Name:    containerName,
				Service: c.Labels["com.docker.compose.service"],
				State:   c.State,
			})
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(res); err != nil {
			http.Error(w, "failed to encode stack status: "+err.Error(), http.StatusInternalServerError)
		}
	}
}
