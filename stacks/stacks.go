package stacks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/occamist/nawa/secrets"
	"github.com/occamist/nawa/store"
)

// Compose files hold no secrets, so anyone may read them, and nawa's group may edit them by hand.
// Folders need the group too, as editors save by replacing the file.
const dirMode os.FileMode = 0o775

// makeDir creates dir with dirMode, whatever the umask is. One that is there is left as it is.
func makeDir(dir string) error {
	_, statErr := os.Stat(dir)
	if err := os.MkdirAll(dir, dirMode); err != nil { //nolint:gosec // shared on purpose, see dirMode
		return fmt.Errorf("failed to make dir: %w", err)
	}
	if !errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("failed to stat new dir: %w", err)
	}
	// keeping setgid, which hands the parent's group on to what is made inside
	if err := os.Chmod(dir, info.Mode()|dirMode); err != nil {
		return fmt.Errorf("failed to set mode of new dir: %w", err)
	}
	return nil
}

// Catalog keeps a folder for each stack, whose compose.yaml is the active YAML, and its history and env in the DB.
type Catalog struct {
	db     *store.Store
	cipher *secrets.Cipher
	// the names of the stacks that have a compose command in their folder
	running sync.Map
	dir     string // must be absolute dir path

	mu sync.Mutex // guards the files. A transaction can't, as cancelling its context ends it early

	// Two compose commands can use the env links of one stack at the same time. For example, nawa can
	// read the status during a deploy. If the command that stops first removes the links, the other
	// command can fail. Thus, only the last command removes them.
	envLinkUsers struct {
		mu    sync.Mutex     // stops a new command from using links that another command is removing
		count map[string]int // for each stack name, because each stack has its own links
	}
}

func NewCatalog(db *store.Store, cipher *secrets.Cipher, dir string) (*Catalog, error) {
	// absolute, because compose resolves relative bind mounts against it
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the stacks dir: %w", err)
	}
	if err := makeDir(dir); err != nil {
		return nil, fmt.Errorf("failed to create the stacks dir: %w", err)
	}
	c := &Catalog{db: db, cipher: cipher, dir: dir}
	c.envLinkUsers.count = map[string]int{}
	return c, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// newStackVersion is the version that follows parent, which is zero for the first one.
// Its ID is unique even for the same YAML, as it covers what came before and when.
func newStackVersion(name string, parent store.StackVersion, compose string) store.StackVersion {
	return store.StackVersion{
		ID:      sha256Hex(fmt.Sprintf("%s\n%s\n%d\n%s", name, parent.ID, time.Now().UnixNano(), compose)),
		Seq:     parent.Seq + 1,
		Compose: compose,
	}
}

const composeFile = "compose.yaml"

// writeFile replaces compose.yaml by renaming a finished file over it, so it is never half written.
func (c *Catalog) writeFile(name, compose string) (err error) {
	dir := filepath.Join(c.dir, name)
	if err := makeDir(dir); err != nil {
		return fmt.Errorf("failed to create dir for stack(%q): %w", name, err)
	}
	f, err := os.CreateTemp(dir, ".compose-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp file for stack(%q): %w", name, err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()

	if _, err := f.WriteString(compose); err != nil {
		return fmt.Errorf("failed to write temp file for stack(%q): %w", name, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("failed to sync temp file for stack(%q): %w", name, err)
	}
	path := filepath.Join(dir, composeFile)
	// a file that was placed by hand keeps its mode, and as much of its ownership as nawa can give back
	info, statErr := os.Lstat(path)
	replacing := statErr == nil && info.Mode().IsRegular()
	var mode os.FileMode = 0o664
	if replacing {
		mode = info.Mode().Perm()
	}
	if err := f.Chmod(mode); err != nil {
		return fmt.Errorf("failed to set mode of temp file for stack(%q): %w", name, err)
	}
	if replacing {
		if owner, ok := info.Sys().(*syscall.Stat_t); ok {
			// two calls, as a failed one changes nothing. Only root can give a file to another user,
			// but nawa can give it to a group that it is in
			_ = f.Chown(-1, int(owner.Gid))
			_ = f.Chown(int(owner.Uid), -1)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to close temp file for stack(%q): %w", name, err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("failed to rename temp file to compose file for stack(%q): %w", name, err)
	}
	return nil
}

var (
	// what compose accepts as a project name, which is also safe as a folder name
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

	ErrExists      = errors.New("stack already exists")
	ErrInvalidName = errors.New("stack name must be 1 to 64 lowercase letters, digits, - or _, starting with a letter or digit")
)

// newContentHash is the hash that Update compares. The length marks where the YAML ends.
func newContentHash(compose, env string) string {
	return sha256Hex(fmt.Sprintf("%d\n%s%s", len(compose), compose, env))
}

// Create adds a stack and returns it. It refuses to overwrite a compose.yaml that is already in the folder.
func (c *Catalog) Create(ctx context.Context, name, compose, env string) (Stack, error) {
	if !validName.MatchString(name) {
		return Stack{}, ErrInvalidName
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	path := filepath.Join(c.dir, name, composeFile)
	first := newStackVersion(name, store.StackVersion{}, compose)
	err := c.db.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertStack(ctx, name); errors.Is(err, store.ErrDuplicateStack) {
			return fmt.Errorf("%w: %w", ErrExists, err)
		} else if err != nil {
			return fmt.Errorf("failed to add row for stack(%q): %w", name, err)
		}
		if err := tx.InsertStackVersion(ctx, name, first); err != nil {
			return fmt.Errorf("failed to add first version for stack(%q): %w", name, err)
		}
		if err := c.writeEnv(ctx, tx, name, env); err != nil {
			return err
		}
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("%w: %w", ErrExists, &FileInTheWayError{File: filepath.Join(name, composeFile)})
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to check compose file for stack(%q): %w", name, err)
		}
		if err := c.writeFile(name, compose); err != nil {
			return err
		}
		tx.OnRollback(func() error {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("failed to remove compose file for stack(%q): %w", name, err)
			}
			return nil
		})
		return nil
	})
	if err != nil {
		return Stack{}, fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	return Stack{Name: name, Version: first.ID, ContentHash: newContentHash(compose, env), Compose: compose, Env: env}, nil
}

// List returns every stack, ordered by name.
func (c *Catalog) List(ctx context.Context) ([]store.StackSummary, error) {
	list, err := c.db.QueryStacks(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query stack summaries: %w", err)
	}
	return list, nil
}

type Stack struct {
	// Name identifies the stack and names its folder, e.g. "web". It can't be changed.
	Name string
	// Version is the id of the latest version of the YAML, e.g. "9f86d081...". Changing only the env leaves it the same.
	Version string
	// ContentHash covers both the YAML and env. It isn't stored, but computed on each read.
	// Update uses it to compare-and-swap: it returns ErrStale if either has changed since.
	ContentHash string
	// Compose is the YAML as it was written, with any ${VAR} left in place.
	Compose string
	// Env is this stack's own .env in plain text, without the global env, e.g. "PORT=8080". It holds secrets in plain, do not log.
	Env string
}

var ErrStackNotFound = errors.New("stack not found")

// read returns a stack, and its latest version to add the next one after.
func (c *Catalog) read(ctx context.Context, tx *store.Tx, name string) (Stack, store.StackVersion, error) {
	latest, err := tx.QueryLatestStackVersion(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return Stack{}, latest, ErrStackNotFound
	}
	if err != nil {
		return Stack{}, latest, fmt.Errorf("failed to query latest version for stack(%q): %w", name, err)
	}
	env, err := c.readEnv(ctx, tx, name)
	if err != nil {
		return Stack{}, latest, err
	}
	s := Stack{Name: name, Version: latest.ID, ContentHash: newContentHash(latest.Compose, env), Compose: latest.Compose, Env: env}
	return s, latest, nil
}

func (c *Catalog) Read(ctx context.Context, name string) (Stack, error) {
	if !validName.MatchString(name) {
		return Stack{}, ErrInvalidName
	}
	var s Stack
	err := c.db.WithTx(ctx, func(tx *store.Tx) (err error) {
		s, _, err = c.read(ctx, tx, name)
		return err
	})
	if err != nil {
		return Stack{}, fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	return s, nil
}

var ErrStale = errors.New("stack was changed since it was loaded")

// Update replaces the YAML and env of a stack, and makes a new version if the YAML differs.
// contentHash is the one of the stack the caller loaded. It returns the stack as it was written.
func (c *Catalog) Update(ctx context.Context, name, compose, env, contentHash string) (Stack, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.save(ctx, name, compose, env, contentHash, "")
}

// save is Update and Restore, whose callers hold mu.
func (c *Catalog) save(ctx context.Context, name, compose, env, contentHash, restoredFrom string) (Stack, error) {
	var updated Stack
	err := c.db.WithTx(ctx, func(tx *store.Tx) error {
		s, last, err := c.read(ctx, tx, name)
		if err != nil {
			return err
		}
		if s.ContentHash != contentHash {
			return ErrStale
		}
		if compose != s.Compose {
			last = newStackVersion(name, last, compose)
			last.RestoredFrom = restoredFrom
			if err := tx.InsertStackVersion(ctx, name, last); err != nil {
				return fmt.Errorf("failed to add new version for stack(%q): %w", name, err)
			}
		}
		if env != s.Env {
			if err := c.writeEnv(ctx, tx, name, env); err != nil {
				return err
			}
		}
		updated = Stack{Name: name, Version: last.ID, ContentHash: newContentHash(compose, env), Compose: compose, Env: env}
		// written even when unchanged, which brings back a file that has gone missing
		if err := c.writeFile(name, compose); err != nil {
			return err
		}
		tx.OnRollback(func() error {
			if err := c.writeFile(name, s.Compose); err != nil {
				return fmt.Errorf("failed to restore compose file: %w", err)
			}
			return nil
		})
		return nil
	})
	if err != nil {
		return Stack{}, fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	return updated, nil
}

// removeFile removes compose.yaml and the env links, and the folder if nothing else is left in it.
func (c *Catalog) removeFile(name string) error {
	dir := filepath.Join(c.dir, name)
	if err := os.Remove(filepath.Join(dir, composeFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove compose file for stack(%q): %w", name, err)
	}
	if err := removeEnvLinks(dir); err != nil {
		return fmt.Errorf("failed to remove env links for stack(%q): %w", name, err)
	}
	left, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || len(left) > 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to list dir for stack(%q): %w", name, err)
	}
	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("failed to remove dir for stack(%q): %w", name, err)
	}
	return nil
}

// TeardownError is compose down failing before a stack is removed. As in ComposeError, its Output
// is left out of the message.
type TeardownError struct{ Output string }

func (e *TeardownError) Error() string {
	return "its containers couldn't be torn down, so the stack is kept"
}

// Delete removes a stack with its history and env, after compose down on the containers that nawa
// deployed for it. See claimProject for projectDirs. Volumes are kept, as are other files in its
// folder, which may be data of its containers.
func (c *Catalog) Delete(ctx context.Context, name string, projectDirs []string) error {
	if !validName.MatchString(name) {
		return ErrInvalidName
	}
	// removing the files under a running command would leave containers behind
	release, err := c.claim(name)
	if err != nil {
		return err
	}
	defer release()

	// a project of this name that is all someone else's stays, and doesn't keep the stack
	if dir := filepath.Join(c.dir, name); slices.Contains(projectDirs, dir) {
		// compose down would remove the other project's containers too
		if slices.ContainsFunc(projectDirs, func(other string) bool { return other != dir }) {
			return ErrOtherProject
		}
		down, err := c.newContainerAction(ctx, name, func() {}, "down", "--remove-orphans")
		if err != nil {
			return err
		}
		var output bytes.Buffer
		if err := down(&output); err != nil {
			return fmt.Errorf("%w: %w", &TeardownError{Output: output.String()}, err)
		}
		// compose down outlives the request, so removing the stack does too
		ctx = context.WithoutCancel(ctx)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	err = c.db.WithTx(ctx, func(tx *store.Tx) error {
		deleted, err := tx.DeleteStack(ctx, name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStackNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to delete row for stack(%q): %w", name, err)
		}
		// inside the transaction, so that a file that can't be removed keeps the row. Otherwise the
		// next sync would add the stack again, without its history and env
		if err := c.removeFile(deleted); err != nil {
			return fmt.Errorf("failed to remove file for stack(%q): %w", deleted, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	return nil
}
