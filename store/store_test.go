package store

import (
	"errors"
	"path/filepath"
	"strings"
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

func TestWithTx_RollbackFails(t *testing.T) {
	s, err := New(t.Context(), filepath.Join(t.TempDir(), "nawa.db"))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cause := errors.New("cause")

	err = s.WithTx(t.Context(), func(tx *Tx) error {
		// SQLite has no transaction left, so the rollback in WithTx fails
		if _, err := tx.tx.ExecContext(t.Context(), "ROLLBACK"); err != nil {
			t.Fatalf("ROLLBACK error = %v", err)
		}
		return cause
	})
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "rollback: ") {
		t.Errorf("want the cause and the rollback error, got %v", err)
	}
}
