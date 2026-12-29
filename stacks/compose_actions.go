package stacks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrBusy = errors.New("a compose command is already running for this stack")

// claim marks a stack as having a compose command in its folder, until release is called. Two that
// change the same containers would get in each other's way, so there can be only one.
func (c *Catalog) claim(name string) (release func(), err error) {
	if _, running := c.running.LoadOrStore(name, true); running {
		return nil, ErrBusy
	}
	return func() { c.running.Delete(name) }, nil
}

var ErrOtherProject = errors.New("a compose project with this name that nawa didn't deploy has containers, remove them or use another name")

// claimProject is claim for a command that changes containers. projectDirs are the folders of the
// containers that the compose project of this name has now. Compose would take another project of
// the same name for this one, and remove its containers.
func (c *Catalog) claimProject(name string, projectDirs []string) (release func(), err error) {
	if !validName.MatchString(name) {
		return nil, ErrInvalidName
	}
	for _, dir := range projectDirs {
		if dir != filepath.Join(c.dir, name) {
			return nil, ErrOtherProject
		}
	}
	return c.claim(name)
}

// ComposeActionFunc runs a compose command that passed its checks, to its end, and writes what
// compose prints to w. Call it once.
type ComposeActionFunc func(w io.Writer) error

// long enough to pull large images
var composeActionTimeout = 30 * time.Minute // a var for tests

// newComposeAction makes the command of a ComposeActionFunc. It outlives ctx, so that compose isn't stopped half way when the user leaves the page.
func (c *Catalog) newComposeAction(ctx context.Context, name string, env EnvValues, stdin io.Reader, release func(), args ...string) (ComposeActionFunc, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), composeActionTimeout)
	args = append([]string{"--ansi", "never", "--progress", "plain"}, args...)
	cmd, cleanup, err := c.composeCommand(ctx, name, env, args...)
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stdin = stdin
	return func(w io.Writer) error {
		defer release()
		defer cancel()
		defer cleanup()
		cmd.Stdout, cmd.Stderr = w, w
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("failed to run docker compose: %w", errors.Join(ctx.Err(), err))
		}
		return nil
	}, nil
}

var (
	ErrUnsynced         = errors.New("compose.yaml was changed by hand, reload the page before you deploy")
	ErrMissingVariables = errors.New("these variables have no value")
	ErrNotRecorded      = errors.New("the stack was deployed, but nawa couldn't record it")
)

// ComposeUpAction checks a stack and prepares compose up, which is recorded if it succeeds. See
// claimProject for projectDirs.
func (c *Catalog) ComposeUpAction(ctx context.Context, name string, projectDirs []string) (action ComposeActionFunc, err error) {
	release, err := c.claimProject(name, projectDirs)
	if err != nil {
		return nil, err
	}
	defer func() {
		if action == nil {
			release()
		}
	}()

	s, err := c.Read(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("failed to read stack(%q): %w", name, err)
	}
	// an edit that isn't synced yet hasn't been seen on the page
	file, err := c.readComposeFile(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, ErrUnsynced
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrUnusableFile, err)
	case file != s.Compose:
		return nil, ErrUnsynced
	}

	global, _, err := c.ReadGlobalEnv(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to read the global env: %w", err)
	}
	env, err := ParseEnv(s.Env, global)
	if err != nil {
		return nil, err
	}
	missing, err := MissingVariables(s.Compose, env.Resolved)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrMissingVariables, strings.Join(missing, ", "))
	}
	if err := c.checkComposeValues(ctx, name, s.Compose, env, true); err != nil {
		return nil, err
	}
	// of the YAML and env that compose up gets, for Status to compare with
	hashes, err := c.hashServices(ctx, name, s.Compose, env)
	if err != nil {
		return nil, fmt.Errorf("failed to hash the services of stack(%q): %w", name, err)
	}

	// released here rather than by the command, so that the deploy is recorded before the next one starts
	up, err := c.newComposeAction(ctx, name, env, strings.NewReader(s.Compose), func() {},
		"--file", "-", "up", "--detach", "--remove-orphans")
	if err != nil {
		return nil, err
	}
	return func(w io.Writer) error {
		defer release()
		if err := up(w); err != nil {
			return err
		}
		if err := c.db.UpdateStackVersionDeployed(context.WithoutCancel(ctx), s.Version, hashes); err != nil {
			return fmt.Errorf("%w: %w", ErrNotRecorded, err)
		}
		return nil
	}, nil
}

// ComposeStopAction prepares compose stop, which keeps the containers.
func (c *Catalog) ComposeStopAction(ctx context.Context, name string, projectDirs []string) (ComposeActionFunc, error) {
	return c.containerAction(ctx, name, projectDirs, "stop")
}

// ComposeRestartAction prepares compose restart, which doesn't apply a changed YAML or env.
func (c *Catalog) ComposeRestartAction(ctx context.Context, name string, projectDirs []string) (ComposeActionFunc, error) {
	return c.containerAction(ctx, name, projectDirs, "restart")
}

// ComposeDownAction prepares compose down, which keeps volumes.
func (c *Catalog) ComposeDownAction(ctx context.Context, name string, projectDirs []string) (ComposeActionFunc, error) {
	return c.containerAction(ctx, name, projectDirs, "down", "--remove-orphans")
}

// containerAction prepares a command for the containers that a stack has. Compose finds them by the
// project name, so a broken YAML or env can't stop it, but a hand-placed .env file does.
func (c *Catalog) containerAction(ctx context.Context, name string, projectDirs []string, args ...string) (ComposeActionFunc, error) {
	release, err := c.claimProject(name, projectDirs)
	if err != nil {
		return nil, err
	}
	action, err := c.newContainerAction(ctx, name, release, args...)
	if err != nil {
		release()
	}
	return action, err
}

// newContainerAction is containerAction for a caller that has claimed the stack.
func (c *Catalog) newContainerAction(ctx context.Context, name string, release func(), args ...string) (ComposeActionFunc, error) {
	if _, err := c.Versions(ctx, name); err != nil {
		return nil, fmt.Errorf("failed to check that stack(%q) is there: %w", name, err)
	}
	if err := makeDir(filepath.Join(c.dir, name)); err != nil {
		return nil, fmt.Errorf("failed to create dir for stack(%q): %w", name, err)
	}
	return c.newComposeAction(ctx, name, EnvValues{}, nil, release, args...)
}
