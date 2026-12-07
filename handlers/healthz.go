package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/docker/docker/client"
)

// healthzTimeout bounds the Docker ping so a hung daemon fails the check instead of hanging the probe.
const healthzTimeout = 15 * time.Second

// Healthz reports whether the server can reach the Docker daemon.
func Healthz(dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthzTimeout)
		defer cancel()

		code := http.StatusOK
		if _, err := dc.Ping(ctx); err != nil {
			slog.Error("healthz docker ping", "err", err)
			code = http.StatusServiceUnavailable
		}
		w.WriteHeader(code)
	}
}
