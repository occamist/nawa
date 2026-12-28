package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/occamist/nawa/stacks"
)

type globalEnv struct {
	EnvFileText string `json:"env_file_text"` // the text of .global.env, which all stacks share, e.g. "TZ=UTC"
	ContentHash string `json:"content_hash"`  // of the env, send it back to write over it
}

func ReadGlobalEnv(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		env, contentHash, err := catalog.ReadGlobalEnv(r.Context())
		if err != nil {
			slog.Error("read global env", "err", err)
			http.Error(w, "failed to read global env: "+stackMessage(err), stackStatusCode(err))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store") // it holds env values
		if err := json.NewEncoder(w).Encode(globalEnv{EnvFileText: env, ContentHash: contentHash}); err != nil {
			http.Error(w, "failed to encode global env: "+err.Error(), http.StatusInternalServerError)
		}
	}
}

func WriteGlobalEnv(catalog *stacks.Catalog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req globalEnv
		r.Body = http.MaxBytesReader(w, r.Body, maxStackBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				http.Error(w, "request body is over 1 MiB", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		contentHash, err := catalog.WriteGlobalEnv(r.Context(), req.EnvFileText, req.ContentHash)
		if err != nil {
			slog.Error("write global env", "err", err)
			http.Error(w, "failed to write global env: "+stackMessage(err), stackStatusCode(err))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store") // it holds env values
		if err := json.NewEncoder(w).Encode(globalEnv{EnvFileText: req.EnvFileText, ContentHash: contentHash}); err != nil {
			http.Error(w, "failed to encode global env: "+err.Error(), http.StatusInternalServerError)
		}
	}
}
