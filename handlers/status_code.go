package handlers

import (
	"errors"
	"net/http"
	"os"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/occamist/nawa/stacks"
)

func cstatusToCode(err error) int {
	switch {
	case cerrdefs.IsInvalidArgument(err):
		return http.StatusBadRequest
	case cerrdefs.IsNotFound(err):
		return http.StatusNotFound
	case cerrdefs.IsConflict(err):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func stackStatusCode(err error) int {
	switch {
	case errors.Is(err, stacks.ErrInvalidName), errors.Is(err, stacks.ErrInvalidEnv), errors.Is(err, stacks.ErrInvalidCompose):
		return http.StatusBadRequest
	case errors.Is(err, stacks.ErrStackNotFound), errors.Is(err, stacks.ErrStackVersionNotFound):
		return http.StatusNotFound
	case errors.Is(err, stacks.ErrExists), errors.Is(err, os.ErrExist),
		errors.Is(err, stacks.ErrStale), errors.Is(err, stacks.ErrStaleGlobalEnv):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
