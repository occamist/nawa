package handlers

import (
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/occamist/nawa/store"
)

type volumeContainer struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Paths []string `json:"paths"` // where the volume is mounted inside the container
}

type volumeSummary struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint"` // path on the host
	Created    int64             `json:"created"`    // unix seconds, 0 if unknown
	Size       string            `json:"size"`       // bytes, "N/A" if can't be measured
	Containers []volumeContainer `json:"containers"`
}

const (
	// keeps sizes reasonably current without docker walking the volumes on every listing
	volumeSizeTTL = time.Minute
	// stops a hung measurement from blocking all later refreshes, while leaving slow walks time to finish
	volumeSizeTimeout = 5 * time.Minute
)

// ListVolumes lists volumes. Their sizes are cached, so they can be out of date or not yet known.
func ListVolumes(dc *client.Client) http.HandlerFunc {
	cache := store.NewSizeCache(volumeSizeTTL, volumeSizeTimeout, func(ctx context.Context) (map[string]int64, error) {
		usage, err := dc.DiskUsage(ctx, types.DiskUsageOptions{Types: []types.DiskUsageObject{types.VolumeObject}})
		if err != nil {
			return nil, fmt.Errorf("volume disk usage: %w", err)
		}
		return volumeSizes(usage.Volumes), nil
	})
	// measure at startup, without waiting per request
	cache.Sizes(context.Background())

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

		usedBy := volumeUsers(containers)
		sizes := cache.Sizes(ctx)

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
			http.Error(w, "failed to encode volume summaries: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

func RemoveVolume(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !validID.MatchString(name) {
			http.Error(w, "invalid volume name", http.StatusBadRequest)
			return
		}
		// not forced, docker refuses to remove a volume a container still references
		if err := dc.VolumeRemove(r.Context(), name, false); err != nil {
			slog.Error("remove volume", "name", name, "err", err)
			http.Error(w, "failed to remove volume: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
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
			if m.Type != mount.TypeVolume {
				continue
			}
			// one container can mount the same volume at several paths, list it once
			i := slices.IndexFunc(users[m.Name], func(u volumeContainer) bool { return u.ID == user.ID })
			if i == -1 {
				i = len(users[m.Name])
				users[m.Name] = append(users[m.Name], user)
			}
			users[m.Name][i].Paths = append(users[m.Name][i].Paths, m.Destination)
			slices.Sort(users[m.Name][i].Paths)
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
