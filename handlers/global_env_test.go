package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestGlobalEnv(t *testing.T) {
	h, _, _ := newStackServer(t)
	empty := mustDecode[globalEnv](t, send(t, h, http.MethodGet, "/envs/global", nil), http.StatusOK)

	put := send(t, h, http.MethodPut, "/envs/global", globalEnv{EnvFileText: "A=1", ContentHash: empty.ContentHash})
	get := send(t, h, http.MethodGet, "/envs/global", nil)
	for _, w := range []*httptest.ResponseRecorder{put, get} {
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("want Cache-Control no-store, got %q", got)
		}
	}
	written := mustDecode[globalEnv](t, put, http.StatusOK)
	if empty.EnvFileText != "" || written.EnvFileText != "A=1" || written.ContentHash == empty.ContentHash {
		t.Errorf("want an empty env, then the written one with a new hash, got %+v and %+v", empty, written)
	}
	if diff := cmp.Diff(written, mustDecode[globalEnv](t, get, http.StatusOK)); diff != "" {
		t.Errorf("read mismatch (-written +read):\n%s", diff)
	}
}

func TestGlobalEnv_Rejects(t *testing.T) {
	h, _, _ := newStackServer(t)
	tests := []struct {
		name     string
		body     globalEnv
		status   int
		contains string
	}{
		{"too large", globalEnv{EnvFileText: strings.Repeat("a", maxStackBody)}, 413, "1 MiB"},
		{"stale", globalEnv{EnvFileText: "A=1", ContentHash: "old"}, 409, "changed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := send(t, h, http.MethodPut, "/envs/global", tt.body)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.contains) {
				t.Errorf("want %d with %q, got %d: %.300s", tt.status, tt.contains, w.Code, w.Body.String())
			}
		})
	}
}
