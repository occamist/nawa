package stacks

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// mustWriteGlobalEnv writes over whatever the global env is now.
func mustWriteGlobalEnv(t *testing.T, c *Catalog, env string) {
	t.Helper()
	_, contentHash, err := c.ReadGlobalEnv(t.Context())
	if err != nil {
		t.Fatalf("ReadGlobalEnv() error = %v", err)
	}
	if _, err := c.WriteGlobalEnv(t.Context(), env, contentHash); err != nil {
		t.Fatalf("WriteGlobalEnv(%q) error = %v", env, err)
	}
}

func TestWriteGlobalEnv_Rejects(t *testing.T) {
	c := newTestCatalog(t)
	_, loaded, err := c.ReadGlobalEnv(t.Context())
	if err != nil {
		t.Fatalf("ReadGlobalEnv() error = %v", err)
	}
	mustWriteGlobalEnv(t, c, "A=1")

	// like a second tab, which loaded it before that write
	if _, err := c.WriteGlobalEnv(t.Context(), "A=2", loaded); !errors.Is(err, ErrStaleGlobalEnv) {
		t.Errorf("want ErrStaleGlobalEnv, got %v", err)
	}
	_, current, err := c.ReadGlobalEnv(t.Context())
	if err != nil {
		t.Fatalf("ReadGlobalEnv() error = %v", err)
	}
	for _, env := range []string{`A="open`, "PATH=/tmp", "DOCKER_HOST=tcp://x"} {
		if _, err := c.WriteGlobalEnv(t.Context(), env, current); !errors.Is(err, ErrInvalidEnv) {
			t.Errorf("WriteGlobalEnv(%q): want ErrInvalidEnv, got %v", env, err)
		}
	}
	if got, _, err := c.ReadGlobalEnv(t.Context()); err != nil || got != "A=1" {
		t.Errorf("want it unchanged, got %q, %v", got, err)
	}
}

func TestParseEnv_Reserved(t *testing.T) {
	for _, envs := range [][2]string{{"PATH=/x", ""}, {"", "DOCKER_CONFIG=/x"}} {
		if _, err := ParseEnv(envs[0], envs[1]); !errors.Is(err, ErrReservedKey) {
			t.Errorf("ParseEnv(%q): want ErrReservedKey, got %v", envs, err)
		}
	}
	// HOME is for the user to set, and a blank value is never passed on
	if _, err := ParseEnv("HOME=/home/me\nPATH=", ""); err != nil {
		t.Errorf("ParseEnv() error = %v", err)
	}
}

func TestWriteGlobalEnv(t *testing.T) {
	c := newTestCatalog(t)
	got, _, err := c.ReadGlobalEnv(t.Context())
	if err != nil || got != "" {
		t.Fatalf("want an empty global env at first, got %q, %v", got, err)
	}

	for _, env := range []string{"TZ=UTC", "TZ=UTC", "TOKEN=hunter2", ""} {
		mustWriteGlobalEnv(t, c, env)
		got, _, err := c.ReadGlobalEnv(t.Context())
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
		mustWriteGlobalEnv(t, c, env)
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
	mustWriteGlobalEnv(t, c, "A=global")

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

func TestParseEnv(t *testing.T) {
	type values = map[string]string
	tests := []struct {
		name          string
		stack, global string
		want          EnvValues
	}{
		{"nothing", "", "", EnvValues{values{}, values{}, values{}}},
		{
			"stack wins", "A=stack", "A=global\nB=global",
			EnvValues{values{"A": "stack"}, values{"A": "global", "B": "global"}, values{"A": "stack", "B": "global"}},
		},
		{
			"blank falls back to global", "A=\nB=\"  \"\nC=", "A=global\nB=global\nC=  ",
			EnvValues{values{}, values{"A": "global", "B": "global"}, values{"A": "global", "B": "global"}},
		},
		{
			"stack refers to global", "URL=https://${DOMAIN}", "DOMAIN=example.com",
			EnvValues{values{"URL": "https://example.com"}, values{"DOMAIN": "example.com"}, values{"URL": "https://example.com", "DOMAIN": "example.com"}},
		},
		{
			"own value comes before global", "HOST=local\nURL=${HOST}", "HOST=remote",
			EnvValues{values{"HOST": "local", "URL": "local"}, values{"HOST": "remote"}, values{"HOST": "local", "URL": "local"}},
		},
		{
			"quotes and comments", "# note\nexport A='p$word' \nB=\"two words\" # why", "",
			EnvValues{values{"A": "p$word", "B": "two words"}, values{}, values{"A": "p$word", "B": "two words"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseEnv(tt.stack, tt.global)
			if err != nil {
				t.Fatalf("ParseEnv() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ParseEnv() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseEnv_Invalid(t *testing.T) {
	// the parser quotes these in its errors
	for _, env := range []string{"A=1\nPASS=\"hunter2", "A=1\nbad hunter2!=x", "A=1\nPASS=hunter2${"} {
		for _, envs := range [][2]string{{env, ""}, {"", env}} {
			_, err := ParseEnv(envs[0], envs[1])
			if !errors.Is(err, ErrInvalidEnv) {
				t.Errorf("ParseEnv(%q): want ErrInvalidEnv, got %v", envs, err)
			} else if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("ParseEnv(%q): want no env in the error, got %v", envs, err)
			}
		}
	}
	_, err := ParseEnv("A=1\nB=\"open", "")
	if err == nil || !strings.Contains(err.Error(), "stack env at line 2") {
		t.Errorf("want the env and line in the error, got %v", err)
	}
}

func TestMissingVariables(t *testing.T) {
	tests := []struct {
		name, compose string
		want          []string
	}{
		{"no variables", "a: nginx", nil},
		{"empty file", "", nil},
		{"both forms", "a: ${A}\nb: $B", []string{"A", "B"}},
		{"set", "a: ${SET}-$SET", nil},
		{"sorted, once each", "a: ${B}-${A}-$B", []string{"A", "B"}},
		{"defaults", "a: ${A:-x} ${B-x} ${C:-} ${D:+x} ${E+x}", nil},
		{"required", "a: ${A:?set it}\nb: ${B?}", []string{"A", "B"}},
		{"escaped", "a: $$A $${B} price$$", nil},
		{"after an escaped dollar", "a: $$$A", []string{"A"}},
		{"default needed", "a: ${A:-${B}}", []string{"B"}},
		{"default not needed", "a: ${SET:-${B}}", nil},
		{"alternative needed", "a: ${SET:+$B}", []string{"B"}},
		{"alternative not needed", "a: ${A:+$B}", nil},
		{"next to a default", "a: ${A}${B:-x}${C}", []string{"A", "C"}},
		{"lists and maps", "a:\n  - b: ${A}\n  - 8080\n  - true", []string{"A"}},
		{"not in keys or comments", "${A}: x # ${B}", nil},
		{"non-string keys", "a:\n  1: ${A}", []string{"A"}},
		{"anchors", "a: &x\n  b: ${A}\nc:\n  <<: *x", []string{"A"}},
		{"several documents", "a: ${A}\n---\nb: ${B}", []string{"A", "B"}},
		{"set by compose", "a: ${COMPOSE_PROJECT_NAME}", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MissingVariables(tt.compose, map[string]string{"SET": "1"})
			if err != nil {
				t.Fatalf("MissingVariables() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MissingVariables(%q) mismatch (-want +got):\n%s", tt.compose, diff)
			}
		})
	}
}

func TestMissingVariables_Invalid(t *testing.T) {
	for _, compose := range []string{"a: [", "a: ${", "a: ${1}", "a: &x [*x]"} {
		if _, err := MissingVariables(compose, nil); !errors.Is(err, ErrInvalidCompose) {
			t.Errorf("MissingVariables(%q): want ErrInvalidCompose, got %v", compose, err)
		}
	}
}
