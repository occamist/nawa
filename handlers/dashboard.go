package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
)

type containerCounts struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	Stopped int `json:"stopped"`
}

type resourceCounts struct {
	Total  int `json:"total"`
	InUse  int `json:"in_use"`
	Unused int `json:"unused"`
}

type dashboard struct {
	Containers containerCounts `json:"containers"`
	Images     resourceCounts  `json:"images"`
	Volumes    resourceCounts  `json:"volumes"`
	Networks   resourceCounts  `json:"networks"`
}

func Dashboard(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		stats, err := collectDashboard(r.Context(), dc)
		if err != nil {
			slog.Error("collect dashboard", "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(stats); err != nil {
			slog.Error("encode dashboard stats", "err", err)
			http.Error(w, "failed to encode dashboard stats: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

// collectDashboard asks the daemon for its resources and summarizes them.
func collectDashboard(ctx context.Context, dc *client.Client) (dashboard, error) {
	containers, err := dc.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return dashboard{}, fmt.Errorf("failed to list containers: %w", err)
	}
	images, err := dc.ImageList(ctx, image.ListOptions{All: false})
	if err != nil {
		return dashboard{}, fmt.Errorf("failed to list images: %w", err)
	}
	volumes, err := dc.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		return dashboard{}, fmt.Errorf("failed to list volumes: %w", err)
	}
	networks, err := dc.NetworkList(ctx, network.ListOptions{})
	if err != nil {
		return dashboard{}, fmt.Errorf("failed to list networks: %w", err)
	}

	return dashboard{
		Containers: countContainers(containers),
		Images:     countImages(images, containers),
		Volumes:    countVolumes(volumes.Volumes, containers),
		Networks:   countNetworks(networks, containers),
	}, nil
}

const stateRunning = "running"

func countContainers(containers []container.Summary) containerCounts {
	running := 0
	for _, c := range containers {
		if c.State == stateRunning {
			running++
		}
	}
	return containerCounts{Total: len(containers), Running: running, Stopped: len(containers) - running}
}

// countImages counts an image as in use if any container, running or not, was created from it.
func countImages(images []image.Summary, containers []container.Summary) resourceCounts {
	stripSha256 := func(id string) string {
		return strings.TrimPrefix(id, "sha256:")
	}

	used := make(map[string]bool, len(containers))
	for _, c := range containers {
		used[stripSha256(c.ImageID)] = true
	}
	inUse := 0
	for _, img := range images {
		if used[stripSha256(img.ID)] {
			inUse++
		}
	}
	return resourceCounts{Total: len(images), InUse: inUse, Unused: len(images) - inUse}
}

// countVolumes counts a volume as in use if any container, running or not, mounts it.
func countVolumes(volumes []*volume.Volume, containers []container.Summary) resourceCounts {
	used := make(map[string]bool)
	for _, c := range containers {
		for _, m := range c.Mounts {
			if m.Type == mount.TypeVolume {
				used[m.Name] = true
			}
		}
	}
	inUse := 0
	for _, v := range volumes {
		if used[v.Name] {
			inUse++
		}
	}
	return resourceCounts{Total: len(volumes), InUse: inUse, Unused: len(volumes) - inUse}
}

// countNetworks classifies networks like the networks page does: only running containers use a network,
// and the built-in ones are left out, since they can't be removed and are never "unused".
func countNetworks(networks []network.Summary, containers []container.Summary) resourceCounts {
	var running []container.Summary
	for _, c := range containers {
		if c.State == stateRunning {
			running = append(running, c)
		}
	}
	attached := networkUsers(running)

	var inUse, unused int
	for _, n := range networks {
		switch networkStatus(n.Name, len(attached[n.ID])) {
		case networkStatusInUse:
			inUse++
		case networkStatusUnused:
			unused++
		}
	}
	return resourceCounts{Total: inUse + unused, InUse: inUse, Unused: unused}
}
