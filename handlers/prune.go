package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
)

const (
	pruneNone = "none"

	pruneContainersStopped = "stopped"

	pruneImagesDangling = "dangling"
	pruneImagesAll      = "all"

	pruneNetworksUnused = "unused"

	pruneVolumesAnonymous = "anonymous"
	pruneVolumesAll       = "all"
)

type pruneRequest struct {
	Containers string `json:"containers"` // none | stopped
	Images     string `json:"images"`     // none | dangling | all
	Networks   string `json:"networks"`   // none | unused
	Volumes    string `json:"volumes"`    // none | anonymous | all
}

type pruneResponse struct {
	ContainersDeleted int    `json:"containers_deleted"`
	ImagesDeleted     int    `json:"images_deleted"`
	NetworksDeleted   int    `json:"networks_deleted"`
	VolumesDeleted    int    `json:"volumes_deleted"`
	SpaceReclaimed    uint64 `json:"space_reclaimed"`
}

// newPruneRequest returns a request that prunes nothing, so fields missing from the JSON body stay "none".
func newPruneRequest() pruneRequest {
	return pruneRequest{
		Containers: pruneNone,
		Images:     pruneNone,
		Networks:   pruneNone,
		Volumes:    pruneNone,
	}
}

func validatePruneRequest(p pruneRequest) error {
	fields := []struct {
		name    string
		value   string
		allowed []string
	}{
		{"containers", p.Containers, []string{pruneNone, pruneContainersStopped}},
		{"images", p.Images, []string{pruneNone, pruneImagesDangling, pruneImagesAll}},
		{"networks", p.Networks, []string{pruneNone, pruneNetworksUnused}},
		{"volumes", p.Volumes, []string{pruneNone, pruneVolumesAnonymous, pruneVolumesAll}},
	}

	selected := false
	for _, f := range fields {
		if !slices.Contains(f.allowed, f.value) {
			return fmt.Errorf("invalid %s value %q (allowed: %s)", f.name, f.value, strings.Join(f.allowed, ", "))
		}
		if f.value != pruneNone {
			selected = true
		}
	}
	if !selected {
		return fmt.Errorf("nothing selected to prune")
	}
	return nil
}

// Prune removes unused resources accordingly.
func Prune(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const OneMB = 1 << 20
		req := newPruneRequest()
		r.Body = http.MaxBytesReader(w, r.Body, OneMB)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := validatePruneRequest(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		resp, err := pruneResources(r.Context(), dc, req)
		if err != nil {
			slog.Error("prune resources", "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, "failed to encode the prune response: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

// pruneResources prunes selected resources.
func pruneResources(ctx context.Context, dc *client.Client, req pruneRequest) (resp pruneResponse, err error) {
	var done []string
	defer func() {
		if err != nil && len(done) > 0 {
			err = fmt.Errorf("%w (already pruned: %s)", err, strings.Join(done, ", "))
		}
	}()

	// Same order as `docker system prune`:
	// removing containers first frees the networks, volumes and images.
	if req.Containers == pruneContainersStopped {
		report, err := dc.ContainersPrune(ctx, filters.NewArgs())
		if err != nil {
			return resp, fmt.Errorf("failed to prune containers: %w", err)
		}
		resp.ContainersDeleted = len(report.ContainersDeleted)
		resp.SpaceReclaimed += report.SpaceReclaimed
		done = append(done, "containers")
	}

	if req.Networks == pruneNetworksUnused {
		report, err := dc.NetworksPrune(ctx, filters.NewArgs())
		if err != nil {
			return resp, fmt.Errorf("failed to prune networks: %w", err)
		}
		resp.NetworksDeleted = len(report.NetworksDeleted)
		done = append(done, "networks")
	}

	if req.Volumes != pruneNone {
		args := filters.NewArgs()
		if req.Volumes == pruneVolumesAll {
			args.Add("all", "true")
		}
		report, err := dc.VolumesPrune(ctx, args)
		if err != nil {
			return resp, fmt.Errorf("failed to prune volumes: %w", err)
		}
		resp.VolumesDeleted = len(report.VolumesDeleted)
		resp.SpaceReclaimed += report.SpaceReclaimed
		done = append(done, "volumes")
	}

	if req.Images != pruneNone {
		args := filters.NewArgs()
		if req.Images == pruneImagesAll {
			args.Add("dangling", "false") // prunes every unused image, not just untagged leftovers.
		}
		report, err := dc.ImagesPrune(ctx, args)
		if err != nil {
			return resp, fmt.Errorf("failed to prune images: %w", err)
		}
		for _, d := range report.ImagesDeleted {
			if d.Deleted != "" { // entries with only Untagged set are tag removals, not deleted images
				resp.ImagesDeleted++
			}
		}
		resp.SpaceReclaimed += report.SpaceReclaimed
	}

	return resp, nil
}
