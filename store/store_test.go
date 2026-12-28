package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWithTx_OnRollback(t *testing.T) {
	s, err := New(t.Context(), filepath.Join(t.TempDir(), "nawa.db"))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cause, undoFailed := errors.New("cause"), errors.New("undo failed")
	run := func(result error) error {
		return s.WithTx(t.Context(), func(tx *Tx) error {
			tx.OnRollback(func() error { return undoFailed })
			return result
		})
	}

	// neither error hides the other
	if err := run(cause); !errors.Is(err, cause) || !errors.Is(err, undoFailed) {
		t.Errorf("want both errors, got %v", err)
	}
	if err := run(nil); err != nil {
		t.Errorf("want no undo after a commit, got %v", err)
	}
}
