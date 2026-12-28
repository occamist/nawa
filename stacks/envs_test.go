package stacks

import (
	"bytes"
	"testing"
	"time"
)

func TestWriteGlobalEnv(t *testing.T) {
	c := newTestCatalog(t)
	got, err := c.ReadGlobalEnv(t.Context())
	if err != nil || got != "" {
		t.Fatalf("want an empty global env at first, got %q, %v", got, err)
	}

	for _, env := range []string{"TZ=UTC", "TZ=UTC", "TOKEN=hunter2", ""} {
		if err := c.WriteGlobalEnv(t.Context(), env); err != nil {
			t.Fatalf("WriteGlobalEnv(%q) error = %v", env, err)
		}
		got, err := c.ReadGlobalEnv(t.Context())
		if err != nil || got != env {
			t.Fatalf("want %q, got %q, %v", env, got, err)
		}
		if env != "" && bytes.Contains(storedEnv(t, c, ""), []byte(env)) {
			t.Error("want the env to be encrypted in the database")
		}
	}

	var rows int
	if err := c.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM env_files WHERE is_global").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Errorf("want one global env row, got %d", rows)
	}
}

func TestWriteGlobalEnv_UpdatedAt(t *testing.T) {
	c := newTestCatalog(t)
	set := func(env string) time.Time {
		t.Helper()
		time.Sleep(5 * time.Millisecond) // more than the precision of updated_at
		if err := c.WriteGlobalEnv(t.Context(), env); err != nil {
			t.Fatalf("WriteGlobalEnv() error = %v", err)
		}
		var at time.Time
		if err := c.db.QueryRowContext(t.Context(), "SELECT updated_at FROM env_files WHERE is_global").Scan(&at); err != nil {
			t.Fatalf("query: %v", err)
		}
		return at
	}

	first := set("A=1")
	if since := time.Since(first); since < 0 || since > time.Minute {
		t.Errorf("want the current time, got %v", first)
	}
	if again := set("A=1"); !again.Equal(first) {
		t.Errorf("want the time kept when nothing changes, got %v after %v", again, first)
	}
	if changed := set("A=2"); !changed.After(first) {
		t.Errorf("want a later time after a change, got %v after %v", changed, first)
	}
}

// Encrypted env copied to another row must not be readable there.
func TestRead_EnvFromAnotherRow(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "A=web")
	mustCreate(t, c, "db", composeV1, "A=db")
	if err := c.WriteGlobalEnv(t.Context(), "A=global"); err != nil {
		t.Fatalf("WriteGlobalEnv() error = %v", err)
	}

	for _, from := range []string{"db", ""} {
		_, err := c.db.ExecContext(t.Context(), "UPDATE env_files SET data = ? WHERE stack_name = 'web'", storedEnv(t, c, from))
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if _, err := c.Read(t.Context(), "web"); err == nil {
			t.Errorf("env of stack(%q) in web's row: want an error, got nil", from)
		}
	}
}
