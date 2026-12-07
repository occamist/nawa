package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/docker/docker/client"
	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/dockertest"
)

func TestHealthz(t *testing.T) {
	reachable := dockertest.NewClient(t)
	defer func() { _ = reachable.Close() }()

	unreachable, err := client.NewClientWithOpts(client.WithHost("unix:///nonexistent/docker.sock"))
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	defer func() { _ = unreachable.Close() }()

	tests := []struct {
		name     string
		dc       *client.Client
		wantCode int
	}{
		{"docker reachable", reachable, http.StatusOK},
		{"docker unreachable", unreachable, http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
			w := httptest.NewRecorder()

			Healthz(tt.dc)(w, req)
			if !cmp.Equal(w.Code, tt.wantCode) {
				t.Fatalf("want status = %d, got status = %d\n %s", tt.wantCode, w.Code, w.Body.String())
			}

		})
	}
}
