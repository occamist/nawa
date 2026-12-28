package stacks

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/occamist/nawa/secrets"
	"github.com/occamist/nawa/store"
)

const (
	composeV1 = "services:\n  web:\n    image: nginx:1\n"
	composeV2 = "services:\n  web:\n    image: nginx:2\n"
)

func newTestCatalog(t *testing.T) *Catalog {
	t.Helper()
	dir := t.TempDir()
	db, err := store.New(t.Context(), filepath.Join(dir, "nawa.db"))
	if err != nil {
		t.Fatalf("store.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cipher, err := secrets.New(strings.Repeat("ab", secrets.KeyLen))
	if err != nil {
		t.Fatalf("secrets.New() error = %v", err)
	}
	c, err := NewCatalog(db, cipher, filepath.Join(dir, "stacks"))
	if err != nil {
		t.Fatalf("NewCatalog() error = %v", err)
	}
	return c
}

func mustCreate(t *testing.T, c *Catalog, name, compose, env string) {
	t.Helper()
	if _, err := c.Create(t.Context(), name, compose, env); err != nil {
		t.Fatalf("Create(%q) error = %v", name, err)
	}
}

func mustRead(t *testing.T, c *Catalog, name string) Stack {
	t.Helper()
	s, err := c.Read(t.Context(), name)
	if err != nil {
		t.Fatalf("Read(%q) error = %v", name, err)
	}
	return s
}

// checkStack compares everything but the hashes, which differ on each run, and returns the stack.
func checkStack(t *testing.T, c *Catalog, want Stack) Stack {
	t.Helper()
	got := mustRead(t, c, want.Name)
	if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(Stack{}, "Version", "ContentHash")); diff != "" {
		t.Errorf("stack mismatch (-want +got):\n%s", diff)
	}
	if len(got.Version) != 64 || len(got.ContentHash) != 64 {
		t.Errorf("want sha256 hashes, got version %q and hash %q", got.Version, got.ContentHash)
	}
	return got
}

func checkFile(t *testing.T, c *Catalog, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(c.dir, "web", composeFile))
	if err != nil {
		t.Fatalf("read compose file: %v", err)
	}
	if string(got) != want {
		t.Errorf("want compose.yaml = %q, got %q", want, got)
	}
}

func storedEnv(t *testing.T, c *Catalog, stack string) []byte {
	t.Helper()
	var data []byte
	err := c.db.WithTx(t.Context(), func(tx *store.Tx) (err error) {
		data, err = tx.QueryEnvFile(t.Context(), stack)
		return err //nolint:wrapcheck // the caller reports it
	})
	if err != nil {
		t.Fatalf("query env: %v", err)
	}
	return data
}

func TestNewCatalog(t *testing.T) {
	t.Chdir(t.TempDir())
	c, err := NewCatalog(nil, nil, "stacks")
	if err != nil {
		t.Fatalf("NewCatalog() error = %v", err)
	}
	if !filepath.IsAbs(c.dir) {
		t.Errorf("want an absolute stacks dir, got %q", c.dir)
	}
}

func TestCreate(t *testing.T) {
	c := newTestCatalog(t)
	created, err := c.Create(t.Context(), "web", composeV1, "TOKEN=hunter2")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	read := checkStack(t, c, Stack{Name: "web", Compose: composeV1, Env: "TOKEN=hunter2"})
	if diff := cmp.Diff(read, created); diff != "" {
		t.Errorf("created mismatch (-read +created):\n%s", diff)
	}
	checkFile(t, c, composeV1)
	if bytes.Contains(storedEnv(t, c, "web"), []byte("hunter2")) {
		t.Error("want the env to be encrypted in the database")
	}
	info, err := os.Stat(filepath.Join(c.dir, "web", composeFile))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o664 {
		t.Errorf("want compose.yaml mode 664, got %o", perm)
	}
	// the database error stays attached
	_, err = c.Create(t.Context(), "web", composeV2, "")
	if !errors.Is(err, ErrExists) || !errors.Is(err, store.ErrDuplicateStack) {
		t.Errorf("Create() again: want ErrExists and ErrDuplicateStack, got %v", err)
	}
	checkFile(t, c, composeV1)
}

// The modes don't depend on the umask, and a group that the stacks dir hands on keeps being handed on.
func TestCreate_Modes(t *testing.T) {
	c := newTestCatalog(t)
	t.Cleanup(func() { syscall.Umask(syscall.Umask(0o022)) })
	syscall.Umask(0o077)
	if err := os.Chmod(c.dir, os.ModeSetgid|0o775); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	mustCreate(t, c, "web", composeV1, "")

	dir := filepath.Join(c.dir, "web")
	for path, want := range map[string]os.FileMode{dir: os.ModeDir | os.ModeSetgid | 0o775, filepath.Join(dir, composeFile): 0o664} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("want %s to be %v, got %v", path, want, info.Mode())
		}
	}
}

func TestCreate_Name(t *testing.T) {
	c := newTestCatalog(t)
	for _, name := range []string{"a", "0", "my-stack_2", strings.Repeat("a", 64)} {
		if _, err := c.Create(t.Context(), name, composeV1, ""); err != nil {
			t.Errorf("Create(%q) error = %v", name, err)
		}
	}
	invalid := []string{"", "Web", "-web", "_web", ".", "..", "../web", "a/b", "a b", "web\n", strings.Repeat("a", 65)}
	for _, name := range invalid {
		if _, err := c.Create(t.Context(), name, composeV1, ""); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Create(%q): want ErrInvalidName, got %v", name, err)
		}
		if _, err := c.Read(t.Context(), name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Read(%q): want ErrInvalidName, got %v", name, err)
		}
		if err := c.Delete(t.Context(), name, nil); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Delete(%q): want ErrInvalidName, got %v", name, err)
		}
	}
}

func TestCreate_DroppedFolder(t *testing.T) {
	c := newTestCatalog(t)
	if err := os.MkdirAll(filepath.Join(c.dir, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, "web", composeFile), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Create(t.Context(), "web", composeV1, ""); !errors.Is(err, ErrExists) {
		t.Errorf("want ErrExists, got %v", err)
	}
	checkFile(t, c, "mine")
	// it is a stack once the list is loaded, with the file as it is
	listNames(t, c)
	checkStack(t, c, Stack{Name: "web", Compose: "mine"})
}

func TestCreate_WriteFails(t *testing.T) {
	c := newTestCatalog(t)
	// a file where the stack's folder would go
	if err := os.WriteFile(filepath.Join(c.dir, "web"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// the reason stays attached
	_, err := c.Create(t.Context(), "web", composeV1, "")
	if errors.Is(err, ErrExists) || !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("want ENOTDIR without ErrExists, got %v", err)
	}
	if _, err := c.Read(t.Context(), "web"); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("want no stack to be added, got %v", err)
	}
}

func TestList(t *testing.T) {
	c := newTestCatalog(t)
	got, err := c.List(t.Context())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("want an empty, non-nil list, got %v, %v", got, err)
	}

	mustCreate(t, c, "web", composeV1, "")
	mustCreate(t, c, "db", composeV1, "")
	if _, err := c.Update(t.Context(), "web", composeV2, "", mustRead(t, c, "web").ContentHash); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	got, err = c.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := []store.StackSummary{
		{Name: "db", Version: mustRead(t, c, "db").Version},
		{Name: "web", Version: mustRead(t, c, "web").Version},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestUpdate(t *testing.T) {
	tests := []struct {
		name               string
		compose, env       string
		wantNewVersion     bool
		wantNewContentHash bool
	}{
		{"nothing changed", composeV1, "A=1", false, false},
		{"new YAML", composeV2, "A=1", true, true},
		{"new env only", composeV1, "A=2", false, true},
		{"both", composeV2, "A=2", true, true},
		{"env cleared", composeV1, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCatalog(t)
			mustCreate(t, c, "web", composeV1, "A=1")
			before := mustRead(t, c, "web")

			updated, err := c.Update(t.Context(), "web", tt.compose, tt.env, before.ContentHash)
			if err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			after := checkStack(t, c, Stack{Name: "web", Compose: tt.compose, Env: tt.env})
			if diff := cmp.Diff(after, updated); diff != "" {
				t.Errorf("updated mismatch (-read +updated):\n%s", diff)
			}
			if got := after.Version != before.Version; got != tt.wantNewVersion {
				t.Errorf("want new version = %v, got %v", tt.wantNewVersion, got)
			}
			if got := after.ContentHash != before.ContentHash; got != tt.wantNewContentHash {
				t.Errorf("want new hash = %v, got %v", tt.wantNewContentHash, got)
			}
			checkFile(t, c, tt.compose)
		})
	}
}

func TestUpdate_ErrStale(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "A=1")
	loaded := mustRead(t, c, "web").ContentHash
	// only the env changes, which must still make other loaded copies stale
	if _, err := c.Update(t.Context(), "web", composeV1, "A=2", loaded); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if _, err := c.Update(t.Context(), "web", composeV2, "A=3", loaded); !errors.Is(err, ErrStale) {
		t.Errorf("want ErrStale, got %v", err)
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV1, Env: "A=2"})
	checkFile(t, c, composeV1)
	if _, err := c.Update(t.Context(), "none", composeV1, "", loaded); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("want ErrStackNotFound, got %v", err)
	}
}

func TestUpdate_KeepsHistory(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	// back to the first YAML in the end, and an env change which adds no version
	for _, next := range [][2]string{{composeV2, ""}, {composeV2, "A=1"}, {composeV1, "A=1"}} {
		if _, err := c.Update(t.Context(), "web", next[0], next[1], mustRead(t, c, "web").ContentHash); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
	}

	rows, err := c.db.QueryContext(t.Context(), "SELECT id, compose FROM stack_versions ORDER BY seq")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var composes []string
	ids := map[string]bool{}
	for rows.Next() {
		var id, compose string
		if err := rows.Scan(&id, &compose); err != nil {
			t.Fatalf("scan: %v", err)
		}
		ids[id] = true
		composes = append(composes, compose)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if diff := cmp.Diff([]string{composeV1, composeV2, composeV1}, composes); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
	if len(ids) != len(composes) {
		t.Errorf("want a different id for each version, got %d for %d", len(ids), len(composes))
	}
}

// A commit can fail after compose.yaml is written, as when the request is cancelled.
func TestCommitFails(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	// a deferred foreign key is only checked at commit
	if _, err := c.db.ExecContext(t.Context(), `
		CREATE TABLE parents (id INTEGER PRIMARY KEY);
		CREATE TABLE children (parent INTEGER REFERENCES parents(id) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER fail_commit AFTER INSERT ON stack_versions BEGIN INSERT INTO children VALUES (1); END;
	`); err != nil {
		t.Fatalf("make commits fail: %v", err)
	}

	if _, err := c.Update(t.Context(), "web", composeV2, "", mustRead(t, c, "web").ContentHash); err == nil {
		t.Fatal("Update(): want the commit to fail")
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV1})
	checkFile(t, c, composeV1)

	if _, err := c.Create(t.Context(), "db", composeV1, ""); err == nil {
		t.Fatal("Create(): want the commit to fail")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "db", composeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want compose.yaml to be removed, got %v", err)
	}
}

// Updates made from the same loaded revision, like two open tabs, must not overwrite each other.
func TestUpdate_Concurrent(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	loaded := mustRead(t, c, "web").ContentHash

	errs := make([]error, 10)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = c.Update(t.Context(), "web", composeV2, "", loaded) })
	}
	wg.Wait()

	updated := 0
	for _, err := range errs {
		switch {
		case err == nil:
			updated++
		case !errors.Is(err, ErrStale):
			t.Errorf("want ErrStale, got %v", err)
		}
	}
	if updated != 1 {
		t.Errorf("want one update to win, got %d", updated)
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV2})
}

func TestDelete(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "A=1")
	deleted := mustRead(t, c, "web")

	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.dir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want the empty stack dir to be removed, got %v", err)
	}
	if err := c.Delete(t.Context(), "web", nil); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("Delete() again: want ErrStackNotFound, got %v", err)
	}
	// the name is free again, with nothing left over from before
	mustCreate(t, c, "web", composeV2, "")
	checkStack(t, c, Stack{Name: "web", Compose: composeV2})

	// what was loaded before the delete doesn't work on the new stack
	if _, err := c.Update(t.Context(), "web", composeV1, "", deleted.ContentHash); !errors.Is(err, ErrStale) {
		t.Errorf("Update(): want ErrStale, got %v", err)
	}
}

func TestDelete_KeepsOtherFiles(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	data := filepath.Join(filepath.Join(c.dir, "web"), "data")
	if err := os.WriteFile(data, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Errorf("want other files to be kept, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.dir, "web", composeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want compose.yaml to be removed, got %v", err)
	}
}
