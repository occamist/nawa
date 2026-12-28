package handlers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"

	"github.com/occamist/nawa/stacks"
)

// DeployStack starts a stack as its compose.yaml has it, and streams what compose prints.
func DeployStack(catalog *stacks.Catalog, dc *client.Client, checkTimeout, keepAliveInterval time.Duration) http.HandlerFunc {
	return stackAction("deploy", catalog.ComposeUpAction, dc, checkTimeout, keepAliveInterval)
}

// StopStack stops the containers of a stack, and streams what compose prints.
func StopStack(catalog *stacks.Catalog, dc *client.Client, checkTimeout, keepAliveInterval time.Duration) http.HandlerFunc {
	return stackAction("stop", catalog.ComposeStopAction, dc, checkTimeout, keepAliveInterval)
}

// RestartStack restarts the containers of a stack, and streams what compose prints.
func RestartStack(catalog *stacks.Catalog, dc *client.Client, checkTimeout, keepAliveInterval time.Duration) http.HandlerFunc {
	return stackAction("restart", catalog.ComposeRestartAction, dc, checkTimeout, keepAliveInterval)
}

// TeardownStack removes the containers of a stack, and streams what compose prints.
func TeardownStack(catalog *stacks.Catalog, dc *client.Client, checkTimeout, keepAliveInterval time.Duration) http.HandlerFunc {
	return stackAction("teardown", catalog.ComposeDownAction, dc, checkTimeout, keepAliveInterval)
}

type makeComposeActionFunc func(ctx context.Context, name string, projectDirs []string) (stacks.ComposeActionFunc, error)

// composeProjectDirs are the folders of the containers that the compose project of this name has.
func composeProjectDirs(ctx context.Context, dc *client.Client, name string) ([]string, error) {
	containers, err := dc.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+name)),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list containers of the compose project: %w", err)
	}
	dirs := make([]string, 0, len(containers))
	for _, c := range containers {
		dirs = append(dirs, c.Labels["com.docker.compose.project.working_dir"])
	}
	return dirs, nil
}

// stackAction answers a refusal with a status, like any request. An accepted action is answered with
// Server-Sent Events: a data event for each line, then a done or a failed event.
func stackAction(verb string, makeAction makeComposeActionFunc, dc *client.Client, checkTimeout, keepAliveInterval time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		flusher, ok := w.(http.Flusher)
		if !ok {
			slog.Error("streaming not supported", "stack", name)
			http.Error(w, "streaming not supported", http.StatusInternalServerError)
			return
		}
		// limits the checks only. An accepted action has its own, longer limit
		checkCtx, cancelChecks := context.WithTimeout(r.Context(), checkTimeout)
		defer cancelChecks()
		projectDirs, err := composeProjectDirs(checkCtx, dc, name)
		if err != nil {
			slog.Error(verb+" stack", "stack", name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		action, err := makeAction(checkCtx, name, projectDirs)
		if err != nil {
			slog.Error(verb+" stack", "stack", name, "err", err)
			message := "failed to " + verb + " stack: " + stackMessage(err)
			// compose's output can quote env values, so it is only sent to the user, never logged
			if refused, ok := errors.AsType[*stacks.ComposeError](err); ok {
				message += "\n" + refused.Output
			}
			http.Error(w, message, stackStatusCode(err))
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store") // compose can quote env values
		w.Header().Set("X-Accel-Buffering", "no")

		// ends when nothing reads the lines anymore, which doesn't stop compose
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		pipeReader, pipeWriter := io.Pipe()
		result := make(chan error, 1)
		go func() {
			err := action(pipeWriter)
			if err != nil {
				slog.Error(verb+" stack", "stack", name, "err", err)
			}
			result <- err
			_ = pipeWriter.Close()
		}()
		lines := make(chan string)
		go func() {
			defer close(lines)
			scanner := bufio.NewScanner(pipeReader)
			scanner.Buffer(make([]byte, bufio.MaxScanTokenSize), maxLineBytes)
			for scanner.Scan() {
				select {
				case lines <- strings.ReplaceAll(scanner.Text(), "\r", ""):
				case <-ctx.Done():
				}
			}
			if err := scanner.Err(); err != nil {
				slog.Error("read the output of the action", "stack", name, "err", err)
			}
			// compose would stall on a pipe that isn't read, such as after a line too long to scan
			_, _ = io.Copy(io.Discard, pipeReader)
		}()

		keepAlive := time.NewTicker(keepAliveInterval)
		defer keepAlive.Stop()
		flusher.Flush() // the status, as compose can be quiet for a while
		for {
			select {
			case <-ctx.Done():
				return
			case line, ok := <-lines:
				if ok {
					err = writeSSEData(w, flusher, []byte(line))
					keepAlive.Reset(keepAliveInterval)
					break
				}
				event := "event: done\ndata:\n\n"
				switch err := <-result; {
				case errors.Is(err, stacks.ErrNotRecorded):
					event = "event: failed\ndata: " + stacks.ErrNotRecorded.Error() + "\n\n"
				case errors.Is(err, context.DeadlineExceeded):
					event = "event: failed\ndata: docker compose took too long and was stopped\n\n"
				case err != nil:
					event = "event: failed\ndata: docker compose failed\n\n"
				}
				if _, err := fmt.Fprint(w, event); err != nil {
					slog.Error("write the end of the action", "stack", name, "err", err)
				}
				return
			case <-keepAlive.C:
				err = writeSSEKeepAlive(w, flusher)
			}
			if err != nil {
				slog.Error("write action output", "stack", name, "err", err)
				return
			}
		}
	}
}
