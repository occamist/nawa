package dockertest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
)

func RemoveImageFunc(t *testing.T, dc *client.Client, ref string) func() {
	t.Helper()
	return func() {
		ctx := context.WithoutCancel(t.Context())
		// do not use t.Context() directly here, as it may be canceled before it runs
		_, err := dc.ImageRemove(ctx, ref, image.RemoveOptions{Force: true})
		if err != nil {
			t.Logf("failed to remove image %q: %v", ref, err)
		}
	}
}

// PullImage pulls ref unless it is already present, which spares the registry's anonymous rate limit.
func PullImage(t *testing.T, dc *client.Client, ref string) {
	t.Helper()
	if _, found := LookupImage(t, dc, ref); found {
		return
	}
	rc, err := dc.ImagePull(t.Context(), ref, image.PullOptions{})
	if err != nil {
		t.Fatalf("failed to pull %q: %v", ref, err)
	}
	if _, err := io.Copy(io.Discard, rc); err != nil {
		t.Fatalf("failed to copy pull stream for %q: %v", ref, err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("failed to close pull stream for %q: %v", ref, err)
	}
}

func LookupImage(t *testing.T, dc *client.Client, ref string) (string, bool) {
	t.Helper()
	images, err := dc.ImageList(t.Context(), image.ListOptions{})
	if err != nil {
		t.Fatalf("failed to list images: %v", err)
	}
	for _, img := range images {
		if slices.Contains(img.RepoTags, ref) {
			return img.ID, true
		}
	}
	return "", false
}

// RunContainer creates and starts a container from imageRef running cmd, returning its ID.
func RunContainer(t *testing.T, dc *client.Client, imageRef string, cmd []string) string {
	t.Helper()
	cfg := &container.Config{
		Image: imageRef,
		Cmd:   cmd,
	}
	resp, err := dc.ContainerCreate(t.Context(), cfg, nil, nil, nil, "")
	if err != nil {
		t.Fatalf("failed to create container from %q: %v", imageRef, err)
	}
	if err := dc.ContainerStart(t.Context(), resp.ID, container.StartOptions{}); err != nil {
		t.Fatalf("failed to start container %q: %v", resp.ID, err)
	}
	return resp.ID
}

const IdleImage = "busybox:latest"

// RunIdleContainer starts a container from IdleImage that stays running until stopped, pulling the image if
// it is missing. It exits on SIGTERM, so stopping it does not wait for the stop timeout. It is removed when
// the test ends.
func RunIdleContainer(t *testing.T, dc *client.Client) string {
	t.Helper()
	PullImage(t, dc, IdleImage)
	id := RunContainer(t, dc, IdleImage, []string{"sh", "-c", "trap 'exit 0' TERM; sleep 300 & wait"})
	t.Cleanup(RemoveContainerFunc(t, dc, id))
	return id
}

func RemoveContainerFunc(t *testing.T, dc *client.Client, id string) func() {
	t.Helper()
	return func() {
		ctx := context.WithoutCancel(t.Context())
		// do not use t.Context() directly here, as it may be canceled before it runs
		if err := dc.ContainerRemove(ctx, id, container.RemoveOptions{Force: true}); err != nil {
			t.Logf("failed to remove container %q: %v", id, err)
		}
	}
}

// WaitContainerExit blocks until the container has stopped running.
func WaitContainerExit(t *testing.T, dc *client.Client, id string) {
	t.Helper()
	statusCh, errCh := dc.ContainerWait(t.Context(), id, container.WaitConditionNotRunning)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("failed waiting for container %q: %v", id, err)
		}
	case <-statusCh:
	}
}

// IsContainerRunning reports whether the container is currently running.
func IsContainerRunning(t *testing.T, dc *client.Client, id string) bool {
	t.Helper()
	info, err := dc.ContainerInspect(t.Context(), id)
	if err != nil {
		t.Fatalf("failed to inspect container %q: %v", id, err)
	}
	return info.State.Running
}

// NewClient returns a docker client connected to the host's docker daemon. It uses the environment variables to determine how to connect.
func NewClient(t *testing.T) *client.Client {
	t.Helper()
	dc, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatalf("failed to create docker client: %v", err)
	}
	return dc
}

// NewFakeClient returns a client connected to a fake daemon served by h. Use it for calls that would be destructive on a real host, such as pruning.
func NewFakeClient(t *testing.T, h http.Handler) *client.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	// no client.FromEnv here, so DOCKER_HOST can never point this client at a real daemon
	dc, err := client.NewClientWithOpts(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithVersion("1.47"))
	if err != nil {
		t.Fatalf("failed to create fake docker client: %v", err)
	}
	return dc
}
