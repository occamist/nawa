package handlers

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/occamist/nawa/dockertest"
	"github.com/occamist/nawa/stacks"
)

func TestCStatusToCode(t *testing.T) {
	tests := map[string]struct {
		err  error
		want int
	}{
		"invalid argument": {cerrdefs.ErrInvalidArgument, http.StatusBadRequest},
		"not found":        {cerrdefs.ErrNotFound, http.StatusNotFound},
		"conflict":         {cerrdefs.ErrConflict, http.StatusConflict},
		"wrapped":          {fmt.Errorf("remove: %w", cerrdefs.ErrConflict), http.StatusConflict},
		"anything else":    {errors.New("boom"), http.StatusInternalServerError},
	}
	for name, tt := range tests {
		if got := cstatusToCode(tt.err); got != tt.want {
			t.Errorf("%s: want status = %d, got status = %d", name, tt.want, got)
		}
	}
}

func TestStackMessage(t *testing.T) {
	inner := errors.New("constraint failed: UNIQUE constraint failed: stacks.name (1555)")
	tests := map[string]struct {
		err  error
		want string
	}{
		"known":       {fmt.Errorf("transaction failed: %w: %w", stacks.ErrExists, inner), stacks.ErrExists.Error()},
		"bad request": {fmt.Errorf("line 2: %w", stacks.ErrInvalidEnv), "line 2: invalid env"},
		"in the way": {
			fmt.Errorf("%w: %w", stacks.ErrExists, &stacks.FileInTheWayError{File: "web/.env"}),
			"web/.env isn't allowed, remove it and set env values in nawa",
		},
		"unusable": {fmt.Errorf("%w: %w", stacks.ErrUnusableFile, inner), stacks.ErrUnusableFile.Error()},
		"link":     {stacks.ErrLinkedFolder, stacks.ErrLinkedFolder.Error()},
		"teardown": {
			fmt.Errorf("%w: %w", &stacks.TeardownError{Output: "boom"}, inner),
			"its containers couldn't be torn down, so the stack is kept",
		},
		"other": {fmt.Errorf("failed to insert: %w", inner), "see the server log"},
	}
	for name, tt := range tests {
		if got := stackMessage(tt.err); got != tt.want {
			t.Errorf("%s: want %q, got %q", name, tt.want, got)
		}
	}
}

// docker answers 403, not 409, when a network still has containers on it.
func TestRemoveNetwork_Refused(t *testing.T) {
	tests := map[string]struct {
		containers string
		want       int
	}{
		"in use":     {`{"c1":{"Name":"db"}}`, http.StatusConflict},
		"not in use": {`{}`, http.StatusInternalServerError},
	}
	for name, tt := range tests {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /{version}/networks/{id}", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, `{"Id":"n1","Name":"app","Containers":`+tt.containers+`}`); err != nil {
				t.Errorf("failed to write fake response: %v", err)
			}
		})
		mux.HandleFunc("DELETE /{version}/networks/{id}", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"message":"refused"}`, http.StatusForbidden)
		})
		dc := dockertest.NewFakeClient(t, mux)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/networks/n1", nil)
		req.SetPathValue("id", "n1")
		w := httptest.NewRecorder()

		RemoveNetwork(dc)(w, req)
		if w.Code != tt.want {
			t.Errorf("%s: want status = %d, got status = %d\n %s", name, tt.want, w.Code, w.Body.String())
		}
		_ = dc.Close()
	}
}
