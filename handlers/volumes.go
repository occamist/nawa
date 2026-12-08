package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
)

type volumeContainer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type volumeSummary struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint"`
	Created    int64             `json:"created"` // unix seconds, 0 if unknown
	Size       string            `json:"size"`    // bytes, "N/A" if can't be measured
	Containers []volumeContainer `json:"containers"`
}

func ListVolumes(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		volumes, err := dc.VolumeList(ctx, volume.ListOptions{})
		if err != nil {
			slog.Error("list volumes", "err", err)
			http.Error(w, "failed to list volumes: "+err.Error(), http.StatusInternalServerError)
			return
		}
		containers, err := dc.ContainerList(ctx, container.ListOptions{All: true})
		if err != nil {
			slog.Error("list containers", "err", err)
			http.Error(w, "failed to list containers: "+err.Error(), http.StatusInternalServerError)
			return
		}
		usage, err := dc.DiskUsage(ctx, types.DiskUsageOptions{Types: []types.DiskUsageObject{types.VolumeObject}})
		if err != nil {
			slog.Error("get volume sizes", "err", err)
			http.Error(w, "failed to get volume sizes: "+err.Error(), http.StatusInternalServerError)
			return
		}

		usedBy := volumeUsers(containers)
		sizes := volumeSizes(usage.Volumes)

		summaries := make([]volumeSummary, 0, len(volumes.Volumes))
		for _, v := range volumes.Volumes {
			s := volumeSummary{
				Name:       v.Name,
				Driver:     v.Driver,
				Mountpoint: v.Mountpoint,
				Size:       "N/A",
				Containers: []volumeContainer{},
			}
			if created, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
				s.Created = created.Unix()
			}
			if size, ok := sizes[v.Name]; ok {
				s.Size = strconv.FormatInt(size, 10)
			}
			if users, ok := usedBy[v.Name]; ok {
				s.Containers = users
			}
			summaries = append(summaries, s)
		}
		slices.SortFunc(summaries, func(a, b volumeSummary) int {
			return strings.Compare(a.Name, b.Name)
		})

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(summaries); err != nil {
			slog.Error("encode volume summaries", "err", err)
			http.Error(w, "failed to encode volume summaries: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

// volumeUsers maps each volume name to the containers mounting it, running or not.
func volumeUsers(containers []container.Summary) map[string][]volumeContainer {
	users := make(map[string][]volumeContainer)
	for _, c := range containers {
		user := volumeContainer{ID: c.ID}
		if len(c.Names) > 0 {
			user.Name = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, m := range c.Mounts {
			// one container can mount the same volume at several paths, list it once
			if m.Type == mount.TypeVolume && !slices.Contains(users[m.Name], user) {
				users[m.Name] = append(users[m.Name], user)
			}
		}
	}
	return users
}

// volumeSizes maps volume names to bytes used. Volumes docker can't measure are absent.
func volumeSizes(volumes []*volume.Volume) map[string]int64 {
	sizes := make(map[string]int64, len(volumes))
	for _, v := range volumes {
		if v.UsageData != nil && v.UsageData.Size >= 0 { // -1 means not available
			sizes[v.Name] = v.UsageData.Size
		}
	}
	return sizes
}
