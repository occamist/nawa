package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/occamist/nawa/stacks"
)

type stackVersionSummary struct {
	Version      string    `json:"version"`       // pass it to read or restore this one, e.g. "9f86d081..."
	CreatedAt    time.Time `json:"created_at"`    // when it was saved, in UTC
	RestoredFrom string    `json:"restored_from"` // the version it brought back, "" if it isn't a restore
}

// ListStackVersions responds with the history of a stack's YAML, newest first.
func ListStackVersions(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := catalog.Versions(r.Context(), r.PathValue("name"))
		if err != nil {
			slog.Error("list stack versions", "err", err)
			http.Error(w, "failed to list stack versions: "+stackMessage(err), stackStatusCode(err))
			return
		}
		summaries := make([]stackVersionSummary, 0, len(list))
		for _, v := range list {
			summaries = append(summaries, stackVersionSummary{Version: v.ID, CreatedAt: v.CreatedAt, RestoredFrom: v.RestoredFrom})
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(summaries); err != nil {
			http.Error(w, "failed to encode stack versions: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

type stackVersionDetail struct {
	Version         string    `json:"version"`           // the one asked for, e.g. "9f86d081..."
	CreatedAt       time.Time `json:"created_at"`        // when it was saved, in UTC
	RestoredFrom    string    `json:"restored_from"`     // the version it brought back, "" if it isn't a restore
	ComposeFileText string    `json:"compose_file_text"` // the text of compose.yaml as it was then
	// variables that this YAML needs and have no value today, null if the YAML or env no longer parses
	MissingVariables []string `json:"missing_variables"`
}

func ReadStackVersion(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := catalog.Version(r.Context(), r.PathValue("name"), r.PathValue("version"))
		if err != nil {
			slog.Error("read stack version", "err", err)
			http.Error(w, "failed to read stack version: "+stackMessage(err), stackStatusCode(err))
			return
		}
		current, err := catalog.Read(r.Context(), r.PathValue("name"))
		if err != nil {
			slog.Error("read stack", "err", err)
			http.Error(w, "failed to read stack: "+stackMessage(err), stackStatusCode(err))
			return
		}
		global, _, err := catalog.ReadGlobalEnv(r.Context())
		if err != nil {
			slog.Error("read global env", "err", err)
			http.Error(w, "failed to read global env: "+stackMessage(err), stackStatusCode(err))
			return
		}
		detail := stackVersionDetail{
			Version:          v.ID,
			CreatedAt:        v.CreatedAt,
			RestoredFrom:     v.RestoredFrom,
			ComposeFileText:  v.Compose,
			MissingVariables: missingVariables(v.Compose, current.Env, global),
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(detail); err != nil {
			http.Error(w, "failed to encode stack version: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

type restoreStackRequest struct {
	ContentHash string `json:"content_hash"` // of the stack that was loaded
}

type restoreStackResponse struct {
	Version          string   `json:"version"`           // changes when the YAML does, not the env, e.g. "9f86d081..."
	ContentHash      string   `json:"content_hash"`      // send it back to update the stack
	MissingVariables []string `json:"missing_variables"` // variables the YAML needs that have no value
}

// RestoreStackVersion brings back the YAML of a version, if compose still accepts it with the env
// of today and the stack hasn't changed since it was loaded.
func RestoreStackVersion(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		name, id := r.PathValue("name"), r.PathValue("version")
		var req restoreStackRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxStackBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				http.Error(w, "request body is over 1 MiB", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		v, err := catalog.Version(ctx, name, id)
		if err != nil {
			slog.Error("read stack version", "err", err)
			http.Error(w, "failed to read stack version: "+stackMessage(err), stackStatusCode(err))
			return
		}
		current, err := catalog.Read(ctx, name)
		if err != nil {
			slog.Error("read stack", "err", err)
			http.Error(w, "failed to read stack: "+stackMessage(err), stackStatusCode(err))
			return
		}
		missing, err := catalog.Validate(ctx, name, v.Compose, current.Env)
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
		s, err := catalog.Restore(ctx, name, id, req.ContentHash)
		if err != nil {
			slog.Error("restore stack version", "err", err)
			http.Error(w, "failed to restore stack version: "+stackMessage(err), stackStatusCode(err))
			return
		}
		saved := restoreStackResponse{Version: s.Version, ContentHash: s.ContentHash, MissingVariables: append([]string{}, missing...)}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(saved); err != nil {
			http.Error(w, "failed to encode restored stack: "+err.Error(), http.StatusInternalServerError)
		}
	}
}
