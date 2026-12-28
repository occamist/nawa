package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"

	"github.com/occamist/nawa/stacks"
)

type stackSummary struct {
	Name    string `json:"name"`    // identifies the stack, e.g. web
	Version string `json:"version"` // changes when the YAML does, not the env, e.g. "9f86d081..."
	State   string `json:"state"`   // none, running, partial or stopped, "" if Docker couldn't be asked
}

func ListStacks(catalog *stacks.Catalog, dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := catalog.List(r.Context())
		if err != nil {
			slog.Error("list stacks", "err", err)
			http.Error(w, "failed to list stacks: "+stackMessage(err), stackStatusCode(err))
			return
		}
		// the stacks are still listed without Docker, to be opened and edited
		containers, dockerErr := dc.ContainerList(r.Context(), container.ListOptions{
			All:     true,
			Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project")),
		})
		if dockerErr != nil {
			slog.Error("list containers of stacks", "err", dockerErr)
		}
		summaries := make([]stackSummary, 0, len(list))
		for _, s := range list {
			summary := stackSummary{Name: s.Name, Version: s.Version}
			if dockerErr == nil {
				summary.State, _ = catalog.State(s.Name, containers)
			}
			summaries = append(summaries, summary)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(summaries); err != nil {
			http.Error(w, "failed to encode stack summaries: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

type syncFailure struct {
	Name  string `json:"name"`  // the stack that couldn't be synced, e.g. web
	Error string `json:"error"` // why, as far as the client is told
}

type syncStacksResponse struct {
	Added  []string      `json:"added"`  // folders that became stacks, ordered by name, e.g. ["web"]
	Failed []syncFailure `json:"failed"` // ordered by name, empty if every stack synced
}

// SyncStacks takes in what was done by hand in the stacks folder.
func SyncStacks(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		added, failed, err := catalog.Sync(r.Context())
		if err != nil {
			slog.Error("sync stacks", "err", err)
			http.Error(w, "failed to sync stacks: "+stackMessage(err), stackStatusCode(err))
			return
		}
		res := syncStacksResponse{Added: append([]string{}, added...), Failed: []syncFailure{}}
		for _, name := range slices.Sorted(maps.Keys(failed)) {
			slog.Error("sync stack", "stack", name, "err", failed[name])
			res.Failed = append(res.Failed, syncFailure{Name: name, Error: stackMessage(failed[name])})
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(res); err != nil {
			http.Error(w, "failed to encode the sync result: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

type stackDetail struct {
	Version          string   `json:"version"`           // changes when the YAML does, not the env, e.g. "9f86d081..."
	ContentHash      string   `json:"content_hash"`      // send it back to update the stack
	ComposeFileText  string   `json:"compose_file_text"` // the text of compose.yaml
	EnvFileText      string   `json:"env_file_text"`     // the text of the stack's .env
	MissingVariables []string `json:"missing_variables"` // variables with no value, null if the YAML or env no longer parses
}

// missingVariables are the ones that the YAML needs and have no value. It is nil if the YAML or env no
// longer parses, so that the stack can still be opened and fixed.
func missingVariables(compose, env, global string) []string {
	values, err := stacks.ParseEnv(env, global)
	if err != nil {
		return nil
	}
	missing, err := stacks.MissingVariables(compose, values.Resolved)
	if err != nil {
		return nil
	}
	return append([]string{}, missing...)
}

func ReadStack(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		s, err := catalog.Read(ctx, r.PathValue("name"))
		if err != nil {
			slog.Error("read stack", "err", err)
			http.Error(w, "failed to read stack: "+stackMessage(err), stackStatusCode(err))
			return
		}
		global, _, err := catalog.ReadGlobalEnv(ctx)
		if err != nil {
			slog.Error("read global env", "err", err)
			http.Error(w, "failed to read global env: "+stackMessage(err), stackStatusCode(err))
			return
		}
		detail := stackDetail{
			Version:          s.Version,
			ContentHash:      s.ContentHash,
			ComposeFileText:  s.Compose,
			EnvFileText:      s.Env,
			MissingVariables: missingVariables(s.Compose, s.Env, global),
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store") // it holds env values
		if err := json.NewEncoder(w).Encode(detail); err != nil {
			http.Error(w, "failed to encode stack: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

const maxStackBody = 1 << 20 // the largest body of a stack or global env request

type createStackRequest struct {
	Name            string `json:"name"`              // can't be changed later, e.g. web
	ComposeFileText string `json:"compose_file_text"` // the text of compose.yaml
	EnvFileText     string `json:"env_file_text"`     // the text of the stack's .env, not a path to it, e.g. "PORT=8080"
}

type createStackResponse struct {
	Version          string   `json:"version"`           // changes when the YAML does, not the env, e.g. "9f86d081..."
	ContentHash      string   `json:"content_hash"`      // send it back to update the stack
	MissingVariables []string `json:"missing_variables"` // variables the YAML needs that have no value
}

// CreateStack saves a new stack, if compose accepts it. Missing variables don't stop that.
func CreateStack(catalog *stacks.Catalog, dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var req createStackRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxStackBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				http.Error(w, "request body is over 1 MiB", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		missing, err := catalog.Validate(ctx, req.Name, req.ComposeFileText, req.EnvFileText)
		if err != nil {
			slog.Error("validate stack", "err", err)
			message := "failed to validate stack: " + stackMessage(err)
			// compose's output can quote env values, so it is only sent to the user, never logged
			if refused, ok := errors.AsType[*stacks.ComposeError](err); ok {
				message += "\n" + refused.Output
			}
			http.Error(w, message, stackStatusCode(err))
			return
		}
		// compose would take both for one project, and each could remove the other's containers
		others, err := dc.ContainerList(ctx, container.ListOptions{
			All:     true,
			Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+req.Name)),
		})
		if err != nil {
			slog.Error("list containers of the compose project", "err", err)
			http.Error(w, "failed to list containers of the compose project: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if len(others) > 0 {
			message := fmt.Sprintf("stack %q already exists in nawa: edit it, or choose another name", req.Name)
			_, err := catalog.Read(ctx, req.Name)
			switch {
			case errors.Is(err, stacks.ErrStackNotFound):
				message = fmt.Sprintf("a compose project %q outside nawa already has containers: choose another name, or remove them", req.Name)
			case err != nil:
				slog.Error("read stack", "err", err)
				http.Error(w, "failed to read stack: "+stackMessage(err), stackStatusCode(err))
				return
			}
			http.Error(w, message, http.StatusConflict)
			return
		}
		s, err := catalog.Create(ctx, req.Name, req.ComposeFileText, req.EnvFileText)
		if err != nil {
			slog.Error("create stack", "err", err)
			http.Error(w, "failed to create stack: "+stackMessage(err), stackStatusCode(err))
			return
		}
		saved := createStackResponse{Version: s.Version, ContentHash: s.ContentHash, MissingVariables: append([]string{}, missing...)}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if err := json.NewEncoder(w).Encode(saved); err != nil {
			slog.Error("encode saved stack", "err", err) // too late to change the status
		}
	}
}

type updateStackRequest struct {
	ComposeFileText string `json:"compose_file_text"` // the new text of compose.yaml
	EnvFileText     string `json:"env_file_text"`     // the text of the stack's .env, not a path to it, e.g. "PORT=8080"
	ContentHash     string `json:"content_hash"`      // of the stack that was loaded
}

type updateStackResponse struct {
	Version          string   `json:"version"`           // changes when the YAML does, not the env, e.g. "9f86d081..."
	ContentHash      string   `json:"content_hash"`      // send it back to update the stack
	MissingVariables []string `json:"missing_variables"` // variables the YAML needs that have no value
}

// UpdateStack saves over a stack, if compose accepts it and it hasn't changed since it was loaded.
func UpdateStack(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		name := r.PathValue("name")
		var req updateStackRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxStackBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				http.Error(w, "request body is over 1 MiB", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		missing, err := catalog.Validate(ctx, name, req.ComposeFileText, req.EnvFileText)
		if err != nil {
			slog.Error("validate stack", "err", err)
			message := "failed to validate stack: " + stackMessage(err)
			// compose's output can quote env values, so it is only sent to the user, never logged
			if refused, ok := errors.AsType[*stacks.ComposeError](err); ok {
				message += "\n" + refused.Output
			}
			http.Error(w, message, stackStatusCode(err))
			return
		}
		s, err := catalog.Update(ctx, name, req.ComposeFileText, req.EnvFileText, req.ContentHash)
		if err != nil {
			slog.Error("update stack", "err", err)
			http.Error(w, "failed to update stack: "+stackMessage(err), stackStatusCode(err))
			return
		}
		saved := updateStackResponse{Version: s.Version, ContentHash: s.ContentHash, MissingVariables: append([]string{}, missing...)}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(saved); err != nil {
			http.Error(w, "failed to encode saved stack: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

func DeleteStack(catalog *stacks.Catalog, dc *client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		projectDirs, err := composeProjectDirs(r.Context(), dc, name)
		if err != nil {
			slog.Error("delete stack", "stack", name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := catalog.Delete(r.Context(), name, projectDirs); err != nil {
			slog.Error("delete stack", "err", err)
			message := "failed to delete stack: " + stackMessage(err)
			// compose's output is only sent to the user, never logged
			if failed, ok := errors.AsType[*stacks.TeardownError](err); ok {
				w.Header().Set("Cache-Control", "no-store")
				message += "\n" + failed.Output
			}
			http.Error(w, message, stackStatusCode(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
