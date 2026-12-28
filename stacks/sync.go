package stacks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"unicode/utf8"

	"github.com/occamist/nawa/store"
)

// maxComposeFile is 1 MiB, the largest compose.yaml read from disk. The API limits a request body to the same.
const maxComposeFile = 1 << 20

var (
	ErrUnusableFile = errors.New("compose.yaml has to be a readable UTF-8 file of at most 1 MiB")
	ErrLinkedFolder = errors.New("a link to a folder can't be a stack, move the folder itself here")
)

// readComposeFile returns the compose.yaml of a stack as it is on disk.
func (c *Catalog) readComposeFile(name string) (string, error) {
	path := filepath.Join(c.dir, name, composeFile)
	// O_NOFOLLOW refuses a link, which could point at any file that nawa can read, and O_NONBLOCK
	// keeps a pipe from blocking the open
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the name is checked by the caller
	if err != nil {
		return "", fmt.Errorf("failed to open compose file for stack(%q): %w", name, err)
	}
	defer func() { _ = f.Close() }()

	// of the open file, so that it can't be swapped after the check
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("failed to stat compose file for stack(%q): %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("compose file of stack(%q) is not a regular file", name)
	}
	// one byte more than allowed, to tell a file that is too large
	data, err := io.ReadAll(io.LimitReader(f, maxComposeFile+1))
	if err != nil {
		return "", fmt.Errorf("failed to read compose file for stack(%q): %w", name, err)
	}
	if len(data) > maxComposeFile {
		return "", fmt.Errorf("compose file of stack(%q) is too large", name)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("compose file of stack(%q) is not UTF-8", name)
	}
	return string(data), nil
}

// Sync takes in what was done by hand in the stacks folder. added has the folders that became stacks,
// ordered by name. One stack's failure doesn't stop the others, so failed has the error of each stack
// that couldn't be synced.
func (c *Catalog) Sync(ctx context.Context) (added []string, failed map[string]error, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	saved, err := c.db.QueryStacks(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to query saved stacks: %w", err)
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the stacks dir: %w", err)
	}
	// the saved ones too, as their folders may be gone
	names := map[string]bool{}
	for _, s := range saved {
		names[s.Name] = true
	}
	failed = map[string]error{}
	for _, entry := range entries {
		name := entry.Name()
		if names[name] || entry.IsDir() && validName.MatchString(name) {
			names[name] = true
			continue
		}
		// with a compose.yaml it looks like a stack, so say why it isn't one. Stat follows links
		if _, err := os.Stat(filepath.Join(c.dir, name, composeFile)); err != nil {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			failed[name] = ErrLinkedFolder
		} else {
			failed[name] = ErrInvalidName
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		isNew, err := c.syncStack(ctx, name)
		switch {
		case err != nil:
			failed[name] = err
		case isNew:
			added = append(added, name)
		}
	}
	return added, failed, nil
}

// syncStack records the compose.yaml on disk as a new version if it differs from the latest one, since
// the file is the active YAML. A folder without history becomes a stack, and a saved stack that has
// lost its file gets it back. Lock mu before calling it, so that no save runs while it compares the
// file with the history. isNew is true if the folder became a stack.
func (c *Catalog) syncStack(ctx context.Context, name string) (isNew bool, err error) {
	err = c.db.WithTx(ctx, func(tx *store.Tx) error {
		latest, err := tx.QueryLatestStackVersion(ctx, name)
		saved := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("failed to query latest version for stack(%q): %w", name, err)
		}

		compose, err := c.readComposeFile(name)
		switch {
		case saved && errors.Is(err, os.ErrNotExist):
			return c.writeFile(name, latest.Compose)
		case !saved && errors.Is(err, os.ErrNotExist):
			return nil // not a stack, such as the data folder that a deleted stack left behind
		case err != nil:
			// there is a compose.yaml, or should be one, and it can't be used
			return fmt.Errorf("%w: %w", ErrUnusableFile, err)
		case saved && compose == latest.Compose:
			return nil
		}

		if !saved {
			isNew = true
			if err := tx.InsertStack(ctx, name); err != nil {
				return fmt.Errorf("failed to add row for stack(%q): %w", name, err)
			}
		}
		if err := tx.InsertStackVersion(ctx, name, newStackVersion(name, latest, compose)); err != nil {
			return fmt.Errorf("failed to add version from disk for stack(%q): %w", name, err)
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("failed to sync stack(%q) with its folder: %w", name, err)
	}
	return isNew, nil
}
