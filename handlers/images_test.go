package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

const testImage = "hello-world:latest"

func TestListImages(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	dockertest.PullImage(t, dc, testImage)
	t.Cleanup(dockertest.RemoveImageFunc(t, dc, testImage))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/images", nil)
	w := httptest.NewRecorder()

	handler := ListImages(dc)
	handler(w, req)
	if !cmp.Equal(w.Code, http.StatusOK) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var images []listImagesSummary
	if err := json.NewDecoder(w.Body).Decode(&images); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	for _, img := range images {
		if slices.Contains(img.RepoTags, testImage) {
			return
		}
	}
	t.Fatalf("%q not found in image list", testImage)
}

func TestPullImage(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	t.Cleanup(dockertest.RemoveImageFunc(t, dc, testImage))

	body, err := json.Marshal(pullImageDetail{Image: "hello-world"})
	if err != nil {
		t.Fatalf("failed to marshal request body: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/images/pull", bytes.NewReader(body))
	w := httptest.NewRecorder()

	handler := PullImage(dc)
	handler(w, req)
	if !cmp.Equal(w.Code, http.StatusOK) {
		t.Fatalf("want status = %d, got status = %d\n %s", http.StatusOK, w.Code, w.Body.String())
	}

	var got map[string]string
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	want := map[string]string{"status": "pulled", "image": testImage}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}

	if _, found := dockertest.LookupImage(t, dc, testImage); !found {
		t.Errorf("image %q not found", testImage)
	}
}

func TestPullImage_InvalidBody(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/images/pull", bytes.NewBufferString("not-json"))
	w := httptest.NewRecorder()

	handler := PullImage(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "invalid request body\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPullImage_EmptyImageName(t *testing.T) {
	body, err := json.Marshal(pullImageDetail{Image: " ", Tag: "latest"})
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/images/pull", bytes.NewReader(body))
	w := httptest.NewRecorder()

	handler := PullImage(nil)
	handler(w, req)
	if !cmp.Equal(http.StatusBadRequest, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	want := "image name required\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestPullImage_NonExistentImage(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	body, err := json.Marshal(pullImageDetail{Image: "thisdoesnotexist99999", Tag: "latest"})
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/images/pull", bytes.NewReader(body))
	w := httptest.NewRecorder()

	handler := PullImage(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}

	want := "failed to pull image: Error response from daemon: pull access denied for thisdoesnotexist99999, repository does not exist or may require 'docker login'"
	if !strings.HasPrefix(w.Body.String(), want) {
		t.Errorf("want body prefix = %s, got body = %s", want, w.Body.String())
	}
}

func TestRemoveImage(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	dockertest.PullImage(t, dc, testImage)

	imageID, found := dockertest.LookupImage(t, dc, testImage)
	if !found {
		t.Fatalf("image %q not found after pull", testImage)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/images/"+imageID, nil)
	req.SetPathValue("id", imageID)
	w := httptest.NewRecorder()

	handler := RemoveImage(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusNoContent, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	if !cmp.Equal("", w.Body.String()) {
		t.Errorf("want empty body, got body = %s", w.Body.String())
	}

	if _, found := dockertest.LookupImage(t, dc, testImage); found {
		t.Cleanup(dockertest.RemoveImageFunc(t, dc, testImage))
		t.Errorf("image %q not removed", testImage)
	}
}

func TestRemoveImage_NotFound(t *testing.T) {
	dc := dockertest.NewClient(t)
	defer func() { _ = dc.Close() }()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/images/sha256:000000000000", nil)
	req.SetPathValue("id", "sha256:000000000000")
	w := httptest.NewRecorder()

	handler := RemoveImage(dc)
	handler(w, req)
	if !cmp.Equal(http.StatusInternalServerError, w.Code) {
		t.Errorf("want status = %d, got status = %d\n %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
	want := "failed to remove image: Error response from daemon: No such image: sha256:000000000000\n"
	if !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %s, got body = %s", want, w.Body.String())
	}
}

func TestRemoveImage_InvalidID(t *testing.T) {
	ids := []string{
		"../containers/abc",
		"sha256:abc/../../containers/abc",
		"..",
		"nginx//evil",
		"/etc/passwd",
		"nginx?force=1",
		"nginx#frag",
		"nginx latest",
		"nginx\n",
		"-nginx",
		strings.Repeat("a", maxImageRefLen+1),
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/images/bad", nil)
			req.SetPathValue("id", id)
			w := httptest.NewRecorder()

			handler := RemoveImage(nil)
			handler(w, req)
			if !cmp.Equal(http.StatusBadRequest, w.Code) {
				t.Errorf("want status = %d, got status = %d\n %s", http.StatusBadRequest, w.Code, w.Body.String())
			}
			want := "invalid image id\n"
			if !cmp.Equal(want, w.Body.String()) {
				t.Errorf("want body = %q, got body = %q", want, w.Body.String())
			}
		})
	}
}

func TestIsValidImageRef(t *testing.T) {
	valid := []string{
		"sha256:6a3df739b6314a1d5f5e8f1a1c3d0a1c0f1f6f0d5a1b5c6d7e8f9a0b1c2d3e4f",
		"6a3df739b631",
		"nginx",
		"nginx:alpine",
		"library/nginx:1.27-alpine",
		"localhost:5000/team/app_v2:1.2.3",
		"ghcr.io/getarcaneapp/manager:latest",
		"nginx@sha256:6a3df739b6314a1d5f5e8f1a1c3d0a1c0f1f6f0d5a1b5c6d7e8f9a0b1c2d3e4f",
	}
	for _, ref := range valid {
		if !isValidImageRef(ref) {
			t.Errorf("isValidImageRef(%q) = false, want true", ref)
		}
	}
}
