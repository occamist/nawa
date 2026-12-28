package handlers

import (
	"errors"
	"net/http"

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
	case errors.Is(err, stacks.ErrExists),
		errors.Is(err, stacks.ErrStale), errors.Is(err, stacks.ErrStaleGlobalEnv):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// stackMessage is what the client is told. The rest of err describes nawa's internals, which are only logged.
func stackMessage(err error) string {
	// it names the file to move, relative to the stacks folder
	if blocked, ok := errors.AsType[*stacks.FileInTheWayError](err); ok {
		return blocked.Error()
	}
	if stackStatusCode(err) == http.StatusBadRequest {
		return err.Error() // says what to fix in the name, YAML or env
	}
	for _, known := range []error{
		stacks.ErrExists, stacks.ErrStale, stacks.ErrStaleGlobalEnv,
		stacks.ErrStackNotFound, stacks.ErrStackVersionNotFound, stacks.ErrUnusableFile, stacks.ErrLinkedFolder,
	} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "see the server log"
}
