package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"uuid"

	"github.com/docker/docker/client"

	"github.com/occamist/nawa/config"
	"github.com/occamist/nawa/handlers"
	"github.com/occamist/nawa/hoststats"
	"github.com/occamist/nawa/ratelimiter"
	"github.com/occamist/nawa/router"
	"github.com/occamist/nawa/secrets"
	"github.com/occamist/nawa/stacks"
	"github.com/occamist/nawa/store"
)

const (
	initialPasswordFile = "initial-admin-password"

	pullTimeout     = 30 * time.Minute
	requestTimeout  = 30 * time.Second
	shutdownTimeout = 5 * time.Second

	// how long a connection waits for its next request, longer than proxies usually keep one, often 60s
	idleTimeout = 2 * time.Minute

	// shorter than the idle timeouts of common reverse proxies and load balancers, which are often 60s
	keepAlive = 20 * time.Second
)

var loginRateLimit = ratelimiter.Config{
	MaxFailures: 5,
	Window:      15 * time.Minute,
	BlockFor:    15 * time.Minute,
	MaxKeys:     10000,
	MaxKeyLen:   256,
}

func main() {
	if err := run(); err != nil {
		slog.Error("run failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config load failed: %v", err)
	}
	for _, warning := range cfg.Warnings() {
		slog.Warn(warning)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	dc, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return fmt.Errorf("docker client failed: %v", err)
	}
	defer func() { _ = dc.Close() }()

	// before anything is written to the data folder, as it could be in the wrong place
	detectCtx, cancelDetect := context.WithTimeout(ctx, requestTimeout)
	defer cancelDetect()
	err = stacks.CheckSamePath(detectCtx, dc, "/", filepath.Join(cfg.DataDir, "stacks"))
	if errors.Is(err, stacks.ErrOtherPath) {
		return fmt.Errorf("data folder check failed: %w", err)
	}
	if err != nil {
		slog.Warn("skipped the data folder check, use the same path on the host and in the container, or data can be lost",
			"data_dir", cfg.DataDir, "err", err)
	}

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir failed: %v", err)
	}

	s, err := store.New(ctx, filepath.Join(cfg.DataDir, "nawa.db"))
	if err != nil {
		return fmt.Errorf("db connect failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	exists, err := s.UserExists(ctx, cfg.AdminUsername)
	if err != nil {
		return fmt.Errorf("check admin user failed: %v", err)
	}
	if !exists {
		adminPassword := cfg.AdminPassword
		if adminPassword == "" {
			adminPassword = uuid.New().String()
			path := filepath.Join(cfg.DataDir, initialPasswordFile)
			if err := os.WriteFile(path, []byte(adminPassword+"\n"), 0o600); err != nil {
				return fmt.Errorf("write initial admin password failed: %v", err)
			}
		}
		if err := s.Seed(ctx, cfg.AdminUsername, adminPassword); err != nil {
			return fmt.Errorf("seed failed: %v", err)
		}
	}

	cipher, err := secrets.New(cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("encryption key failed: %v", err)
	}
	catalog, err := stacks.NewCatalog(s, cipher, filepath.Join(cfg.DataDir, "stacks"))
	if err != nil {
		return fmt.Errorf("stacks setup failed: %v", err)
	}

	sampler := hoststats.NewSampler(cfg.DiskPath, time.Second)
	go sampler.Run(ctx)

	mux := http.NewServeMux()
	frontend, err := handlers.Frontend(cfg)
	if err != nil {
		return fmt.Errorf("frontend handler failed: %v", err)
	}

	ratelimiter := ratelimiter.New(loginRateLimit)

	authMW := router.AuthMiddleware(cfg)

	root := router.New(mux)
	root.Handle("/", frontend)
	root.HandleFunc("GET /healthz", handlers.Healthz(dc))

	root.Route("/api/v1", func(api *router.Group) {
		api.HandleFunc("POST /auth/login", handlers.Login(s, cfg, ratelimiter))
		api.HandleFunc("POST /auth/logout", handlers.Logout(cfg))

		api.Route("", func(protected *router.Group) {
			protected.Use(authMW, router.TimeoutMiddleware(requestTimeout))
			protected.HandleFunc("GET /dashboard", handlers.Dashboard(dc))
			protected.HandleFunc("GET /containers", handlers.ListContainers(dc))
			protected.HandleFunc("POST /containers/{id}/start", handlers.StartContainer(dc))
			protected.HandleFunc("POST /containers/{id}/stop", handlers.StopContainer(dc))
			protected.HandleFunc("DELETE /containers/{id}", handlers.RemoveContainer(dc))
			protected.HandleFunc("GET /images", handlers.ListImages(dc))
			protected.HandleFunc("DELETE /images/{id}", handlers.RemoveImage(dc))
			protected.HandleFunc("GET /volumes", handlers.ListVolumes(dc))
			protected.HandleFunc("DELETE /volumes/{name}", handlers.RemoveVolume(dc))
			protected.HandleFunc("GET /networks", handlers.ListNetworks(dc))
			protected.HandleFunc("DELETE /networks/{id}", handlers.RemoveNetwork(dc))
			protected.HandleFunc("POST /host/prune", handlers.Prune(dc))
			protected.HandleFunc("GET /stacks", handlers.ListStacks(catalog, dc))
			protected.HandleFunc("POST /stacks", handlers.CreateStack(catalog, dc))
			protected.HandleFunc("POST /stacks/sync", handlers.SyncStacks(catalog))
			protected.HandleFunc("GET /stacks/{name}", handlers.ReadStack(catalog))
			protected.HandleFunc("PUT /stacks/{name}", handlers.UpdateStack(catalog))
			protected.HandleFunc("GET /stacks/{name}/status", handlers.ReadStackStatus(catalog, dc))
			protected.HandleFunc("DELETE /stacks/{name}", handlers.DeleteStack(catalog, dc))
			protected.HandleFunc("GET /stacks/{name}/versions", handlers.ListStackVersions(catalog))
			protected.HandleFunc("GET /stacks/{name}/versions/{version}", handlers.ReadStackVersion(catalog))
			protected.HandleFunc("POST /stacks/{name}/versions/{version}/restore", handlers.RestoreStackVersion(catalog))
			protected.HandleFunc("GET /envs/global", handlers.ReadGlobalEnv(catalog))
			protected.HandleFunc("PUT /envs/global", handlers.WriteGlobalEnv(catalog))
		})

		api.Route("", func(protected *router.Group) {
			protected.Use(authMW, router.TimeoutMiddleware(pullTimeout))
			// good candidate in the future for frontend to be streaming endpoint with no timeout for pulls
			protected.HandleFunc("POST /images/pull", handlers.PullImage(dc))
		})

		api.Route("", func(streaming *router.Group) {
			streaming.Use(authMW) // no timeout middleware, connections are meant to stay open
			streaming.HandleFunc("GET /containers/{id}/logs", handlers.StreamContainerLogs(dc, keepAlive))
			streaming.HandleFunc("GET /host/stats", handlers.StreamHostStats(sampler))
			streaming.HandleFunc("POST /stacks/{name}/deploy", handlers.DeployStack(catalog, dc, requestTimeout, keepAlive))
			streaming.HandleFunc("POST /stacks/{name}/stop", handlers.StopStack(catalog, dc, requestTimeout, keepAlive))
			streaming.HandleFunc("POST /stacks/{name}/restart", handlers.RestartStack(catalog, dc, requestTimeout, keepAlive))
			streaming.HandleFunc("POST /stacks/{name}/teardown", handlers.TeardownStack(catalog, dc, requestTimeout, keepAlive))
		})
	})

	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	srv := &http.Server{
		Addr:        addr,
		Handler:     http.NewCrossOriginProtection().Handler(mux),
		ReadTimeout: requestTimeout,
		IdleTimeout: idleTimeout,
	}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("nawa listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-serveErr:
		return fmt.Errorf("server failed to listen: %v", err)
	}

	slog.Info("gracefully shutting down")
	// detach from ctx's cancellation so shutdown gets its own timeout, not zero time
	shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server failed to shutdown: %v", err)
	}
	slog.Info("graceful shutdown complete")
	return nil
}
