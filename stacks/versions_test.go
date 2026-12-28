package stacks

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// mustUpdateV2 writes composeV2 and env over the "web" stack, and returns what was written.
func mustUpdateV2(t *testing.T, c *Catalog, env string) Stack {
	t.Helper()
	s, err := c.Update(t.Context(), "web", composeV2, env, mustRead(t, c, "web").ContentHash)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	return s
}

// history is the ids of the versions of the "web" stack, newest first, and what each restored.
func history(t *testing.T, c *Catalog) (ids, restoredFrom []string) {
	t.Helper()
	list, err := c.Versions(t.Context(), "web")
	if err != nil {
		t.Fatalf("Versions() error = %v", err)
	}
	for _, v := range list {
		if v.CreatedAt.IsZero() {
			t.Errorf("want a time on version %q", v.ID)
		}
		ids, restoredFrom = append(ids, v.ID), append(restoredFrom, v.RestoredFrom)
	}
	return ids, restoredFrom
}

func TestVersions(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	first := mustRead(t, c, "web").Version
	second := mustUpdateV2(t, c, "").Version
	mustUpdateV2(t, c, "A=1") // the env has no history

	ids, _ := history(t, c)
	if diff := cmp.Diff([]string{second, first}, ids); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
	old, err := c.Version(t.Context(), "web", first)
	if err != nil || old.ID != first || old.Compose != composeV1 {
		t.Errorf("want the first version, got %+v, %v", old, err)
	}
}

func TestVersions_NotFound(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	mustCreate(t, c, "db", composeV1, "")
	other := mustRead(t, c, "db").Version

	if _, err := c.Versions(t.Context(), "none"); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("Versions(): want ErrStackNotFound, got %v", err)
	}
	if _, err := c.Version(t.Context(), "web", other); !errors.Is(err, ErrStackVersionNotFound) {
		t.Errorf("want another stack's version to be not found, got %v", err)
	}
	if _, err := c.Versions(t.Context(), "Web"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Versions(): want ErrInvalidName, got %v", err)
	}
	if _, err := c.Version(t.Context(), "Web", other); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Version(): want ErrInvalidName, got %v", err)
	}
}

func TestRestore(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "A=1")
	first := mustRead(t, c, "web").Version
	current := mustUpdateV2(t, c, "A=2")

	restored, err := c.Restore(t.Context(), "web", first, current.ContentHash)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	// the YAML goes back, the env doesn't
	after := checkStack(t, c, Stack{Name: "web", Compose: composeV1, Env: "A=2"})
	if diff := cmp.Diff(after, restored); diff != "" {
		t.Errorf("restored mismatch (-read +restored):\n%s", diff)
	}
	checkFile(t, c, composeV1)
	ids, restoredFrom := history(t, c)
	if diff := cmp.Diff([]string{restored.Version, current.Version, first}, ids); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{first, "", ""}, restoredFrom); diff != "" {
		t.Errorf("restored from mismatch (-want +got):\n%s", diff)
	}

	// the YAML it already has
	again, err := c.Restore(t.Context(), "web", first, restored.ContentHash)
	if err != nil || again.Version != restored.Version {
		t.Errorf("want no new version, got %q, %v", again.Version, err)
	}
}

func TestRestore_Rejects(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	first := mustRead(t, c, "web")
	mustUpdateV2(t, c, "")

	if _, err := c.Restore(t.Context(), "web", first.Version, first.ContentHash); !errors.Is(err, ErrStale) {
		t.Errorf("want ErrStale, got %v", err)
	}
	if _, err := c.Restore(t.Context(), "web", "none", first.ContentHash); !errors.Is(err, ErrStackVersionNotFound) {
		t.Errorf("want ErrStackVersionNotFound, got %v", err)
	}
	checkStack(t, c, Stack{Name: "web", Compose: composeV2})
	checkFile(t, c, composeV2)
}
