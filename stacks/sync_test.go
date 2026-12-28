package stacks

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// mustPlace writes a file into a stack's folder, as someone on the host would.
func mustPlace(t *testing.T, c *Catalog, name, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(c.dir, name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, name, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// listNames syncs and then lists, as the compose page does.
func listNames(t *testing.T, c *Catalog) string {
	t.Helper()
	if _, _, err := c.Sync(t.Context()); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	list, err := c.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	names := make([]string, 0, len(list))
	for _, s := range list {
		names = append(names, s.Name)
	}
	return strings.Join(names, " ")
}

func TestList_DroppedFolders(t *testing.T) {
	c := newTestCatalog(t)
	mustPlace(t, c, "web", composeFile, composeV1)
	mustPlace(t, c, "Bad", composeFile, composeV1)
	mustPlace(t, c, "notes", "readme.txt", "hello")
	mustPlace(t, c, "other", "docker-compose.yml", composeV1)
	mustPlace(t, c, "big", composeFile, strings.Repeat("#", maxComposeFile+1))
	mustPlace(t, c, "binary", composeFile, "\xff\xfe")
	mustPlace(t, c, "linked", "readme.txt", "")
	if err := os.Symlink(filepath.Join(c.dir, "web", composeFile), filepath.Join(c.dir, "linked", composeFile)); err != nil {
		t.Fatal(err)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, composeFile), []byte(composeV1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(c.dir, "alias")); err != nil {
		t.Fatal(err)
	}
	// a pipe must be refused rather than waited on
	mustPlace(t, c, "pipe", "readme.txt", "")
	if err := syscall.Mkfifo(filepath.Join(c.dir, "pipe", composeFile), 0o600); err != nil {
		t.Fatal(err)
	}

	added, _, err := c.Sync(t.Context())
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if diff := cmp.Diff([]string{"web"}, added); diff != "" {
		t.Errorf("added stacks mismatch (-want +got):\n%s", diff)
	}

	// twice, as the second look must add nothing
	for range 2 {
		if got := listNames(t, c); got != "web" {
			t.Errorf("want only web, got %q", got)
		}
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV1})
	if ids, _ := history(t, c); len(ids) != 1 {
		t.Errorf("want one version, got %d", len(ids))
	}

	// a folder without a compose.yaml isn't a failure, unlike one that looks like a stack and isn't taken
	added, failed, err := c.Sync(t.Context())
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if len(added) != 0 {
		t.Errorf("want nothing added again, got %v", added)
	}
	want := map[string]error{
		"Bad": ErrInvalidName, "alias": ErrLinkedFolder, "big": ErrUnusableFile,
		"binary": ErrUnusableFile, "linked": ErrUnusableFile, "pipe": ErrUnusableFile,
	}
	if diff := cmp.Diff(slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(failed))); diff != "" {
		t.Errorf("failed stacks mismatch (-want +got):\n%s", diff)
	}
	for name, err := range failed {
		if !errors.Is(err, want[name]) {
			t.Errorf("%s: want %v, got %v", name, want[name], err)
		}
	}
}

func TestSync_HandEdit(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	loaded := mustRead(t, c, "web")
	mustPlace(t, c, "web", composeFile, composeV2)

	// nothing records the edit until a sync, not even a list
	if _, err := c.List(t.Context()); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV1})
	listNames(t, c)
	edited := checkStack(t, c, Stack{Name: "web", Compose: composeV2})
	if ids, _ := history(t, c); len(ids) != 2 {
		t.Errorf("want the edit in the history, got %d versions", len(ids))
	}
	// what was loaded before the edit was recorded is stale
	_, err := c.Update(t.Context(), "web", composeV1, "A=1", loaded.ContentHash)
	if !errors.Is(err, ErrStale) {
		t.Errorf("Update(): want ErrStale, got %v", err)
	}
	checkFile(t, c, composeV2)

	if _, err := c.Restore(t.Context(), "web", loaded.Version, edited.ContentHash); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	checkFile(t, c, composeV1)
}

func TestSync_DeletedFile(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	if err := os.RemoveAll(filepath.Join(c.dir, "web")); err != nil {
		t.Fatal(err)
	}

	// the whole folder is gone, which the list still covers
	listNames(t, c)
	checkFile(t, c, composeV1)
	if ids, _ := history(t, c); len(ids) != 1 {
		t.Errorf("want no new version, got %d", len(ids))
	}
}

func TestSync_UnusableFile(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	mustCreate(t, c, "db", composeV1, "")
	big := strings.Repeat("#", maxComposeFile+1)
	mustPlace(t, c, "web", composeFile, big)

	if got := listNames(t, c); got != "db web" {
		t.Errorf("want both stacks, got %q", got)
	}
	if ids, _ := history(t, c); len(ids) != 1 {
		t.Errorf("want the history to be readable, got %d versions", len(ids))
	}
	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Errorf("Delete() error = %v", err)
	}
}

func TestSync_WriteBackFails(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write to a read-only folder")
	}
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	dir := filepath.Join(c.dir, "web")
	if err := os.Remove(filepath.Join(dir, composeFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed
	mustPlace(t, c, "db", composeFile, composeV1)

	_, failed, err := c.Sync(t.Context())
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if !errors.Is(failed["web"], os.ErrPermission) || len(failed) != 1 {
		t.Errorf("want only web to fail, got %v", failed)
	}
	if got := listNames(t, c); got != "db web" {
		t.Errorf("want the other stack to be synced, got %q", got)
	}
}

func TestDelete_DroppedStack(t *testing.T) {
	c := newTestCatalog(t)
	mustPlace(t, c, "web", composeFile, composeV1)
	mustPlace(t, c, "web", "data.txt", "kept")
	if got := listNames(t, c); got != "web" {
		t.Fatalf("want web, got %q", got)
	}

	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if got := listNames(t, c); got != "" {
		t.Errorf("want it to stay deleted, got %q", got)
	}
}

func TestDelete_FileStays(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can remove a file from a read-only folder")
	}
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "A=1")
	dir := filepath.Join(c.dir, "web")
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed

	if err := c.Delete(t.Context(), "web", nil); !errors.Is(err, os.ErrPermission) {
		t.Errorf("Delete(): want os.ErrPermission, got %v", err)
	}
	// nothing is lost, so the next sync has nothing to add back
	checkStack(t, c, Stack{Name: "web", Compose: composeV1, Env: "A=1"})
}

func TestUpdate_KeepsFileMode(t *testing.T) {
	c := newTestCatalog(t)
	mustPlace(t, c, "web", composeFile, composeV1)
	path := filepath.Join(c.dir, "web", composeFile)
	if err := os.Chmod(path, 0o640); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	listNames(t, c)

	if _, err := c.Update(t.Context(), "web", composeV2, "", mustRead(t, c, "web").ContentHash); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("want mode 640 to be kept, got %o", perm)
	}
}
