package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
)

type listImagesSummary struct {
	ID       string   `json:"id"`
	RepoTags []string `json:"repo_tags"`
	Size     int64    `json:"size"`
	Created  int64    `json:"created"`
}

func ListImages(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		images, err := dc.ImageList(r.Context(), image.ListOptions{All: false})
		if err != nil {
			slog.Error("list images", "err", err)
			http.Error(w, "failed to list images: "+err.Error(), http.StatusInternalServerError)
			return
		}

		summaries := make([]listImagesSummary, 0, len(images))
		for _, img := range images {
			s := listImagesSummary{
				ID:       img.ID,
				RepoTags: img.RepoTags,
				Size:     img.Size,
				Created:  img.Created,
			}
			if len(s.RepoTags) == 0 && len(img.RepoDigests) > 0 { // untagged image
				imgName, _, ok := strings.Cut(img.RepoDigests[0], "@")
				if ok {
					s.RepoTags = []string{imgName + ":" + "<none>"}
				}
			}
			summaries = append(summaries, s)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(summaries); err != nil {
			http.Error(w, "failed to encode the list images response: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

type pullImageDetail struct {
	Image string `json:"image"`
	Tag   string `json:"tag"`
}

func PullImage(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const OneMB = 1 << 20
		var req pullImageDetail
		r.Body = http.MaxBytesReader(w, r.Body, OneMB)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Image) == "" {
			http.Error(w, "image name required", http.StatusBadRequest)
			return
		}

		tag := req.Tag
		if tag == "" {
			tag = "latest"
		}
		ref := req.Image + ":" + tag

		rc, err := dc.ImagePull(r.Context(), ref, image.PullOptions{})
		if err != nil {
			slog.Error("pull image", "image", ref, "err", err)
			http.Error(w, "failed to pull image: "+err.Error(), cstatusToCode(err))
			return
		}
		defer func() {
			_ = rc.Close()
		}()

		dec := json.NewDecoder(rc)
		for {
			var resp struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			}

			err := dec.Decode(&resp)
			if errors.Is(err, io.EOF) {
				break
			}

			if err != nil {
				slog.Error("decode pull image stream", "image", ref, "err", err)
				http.Error(w, "failed to decode the pull image stream", http.StatusInternalServerError)
				return
			}

			if resp.Error != "" {
				slog.Error("pull image", "image", ref, "err", resp.Error)
				http.Error(w, "failed to pull image: "+resp.Error, http.StatusInternalServerError)
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{"status": "pulled", "image": ref}); err != nil {
			http.Error(w, "failed to encode the pull image response: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

const maxImageRefLen = 512

// validImageRef matches what can identify an image: an ID ("sha256:<hex>"), or "registry:5000/team/app:1.2" or "app@sha256:<hex>".
var validImageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@-]*$`)

// isValidImageRef reports whether ref is safe to put in the Docker API path.
func isValidImageRef(ref string) bool {
	return len(ref) <= maxImageRefLen &&
		validImageRef.MatchString(ref) &&
		!strings.Contains(ref, "..") &&
		!strings.Contains(ref, "//")
}

func RemoveImage(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !isValidImageRef(id) {
			http.Error(w, "invalid image id", http.StatusBadRequest)
			return
		}
		_, err := dc.ImageRemove(r.Context(), id, image.RemoveOptions{
			Force:         false,
			PruneChildren: true,
		})
		if err != nil {
			slog.Error("remove image", "id", id, "err", err)
			http.Error(w, "failed to remove image: "+err.Error(), cstatusToCode(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
