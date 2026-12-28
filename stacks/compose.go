package stacks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/docker/docker/client"
	"golang.org/x/sys/unix"
)

// What an env_file in the YAML can name, and the file descriptor that each link leads to.
var envLinks = map[string]string{".env": "/proc/self/fd/4", ".global.env": "/proc/self/fd/5"}

// FileInTheWayError is a file that nawa didn't make, where it needs one of its own.
type FileInTheWayError struct{ File string } // inside the stacks folder, e.g. "web/.env"

func (e *FileInTheWayError) Error() string {
	if filepath.Base(e.File) == composeFile {
		return e.File + " is already in the stacks folder, move it elsewhere"
	}
	return e.File + " isn't allowed, remove it and set env values in nawa"
}

// removeEnvLinks removes the env links from a stack's folder. Anything else by those names is the user's.
func removeEnvLinks(dir string) error {
	for link, target := range envLinks {
		path := filepath.Join(dir, link)
		if got, err := os.Readlink(path); err != nil || got != target {
			continue
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("failed to remove env link: %w", err)
		}
	}
	return nil
}

// composeCommand makes a docker compose command for the stack, to run in its folder. It sends the env
// through memory and does not write the env to the disk. After the command stops, call cleanup.
// Commands for one stack can run at the same time. The last one to stop removes the env links.
func (c *Catalog) composeCommand(ctx context.Context, name string, env EnvValues, args ...string) (cmd *exec.Cmd, cleanup func(), err error) {
	dir := filepath.Join(c.dir, name)
	files := make([]*os.File, 0, 3)
	closeFiles := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}

	// in double quotes compose undoes these, so that any value is read back as it was
	escapeEnv := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)

	// in this order they become the descriptors 3, 4 and 5
	for _, values := range []map[string]string{env.Resolved, env.Stack, env.Global} {
		fd, err := unix.MemfdCreate("nawa-env", unix.MFD_CLOEXEC)
		if err != nil {
			closeFiles()
			return nil, nil, fmt.Errorf("failed to create memfd for stack(%q): %w", name, err)
		}
		f := os.NewFile(uintptr(fd), "nawa-env")
		files = append(files, f)
		for key, value := range values {
			if _, err := fmt.Fprintf(f, "%s=\"%s\"\n", key, escapeEnv.Replace(value)); err != nil {
				closeFiles()
				return nil, nil, fmt.Errorf("failed to write memfd for stack(%q): %w", name, err)
			}
		}
	}

	c.envLinkUsers.mu.Lock()
	defer c.envLinkUsers.mu.Unlock()
	c.envLinkUsers.count[name]++
	release := func() {
		closeFiles()
		if c.envLinkUsers.count[name]--; c.envLinkUsers.count[name] == 0 {
			delete(c.envLinkUsers.count, name)
			// left behind, they would stop compose from being run by hand. One that stays is used again
			_ = removeEnvLinks(dir)
		}
	}
	cleanupFiles := func() {
		c.envLinkUsers.mu.Lock()
		defer c.envLinkUsers.mu.Unlock()
		release()
	}

	// each process has its own descriptors behind the same links. One left by a command that was killed
	// is used as it is
	for link, target := range envLinks {
		path := filepath.Join(dir, link)
		err := os.Symlink(target, path)
		if got, _ := os.Readlink(path); errors.Is(err, os.ErrExist) && got == target {
			err = nil
		}
		if err != nil {
			release() // c.envLinkUsers.mu is still held
			if errors.Is(err, os.ErrExist) {
				err = fmt.Errorf("%w: %w", &FileInTheWayError{File: filepath.Join(name, link)}, err)
			}
			return nil, nil, fmt.Errorf("failed to link env for stack(%q): %w", name, err)
		}
	}

	all := append([]string{"compose", "--project-name", name, "--project-directory", dir, "--env-file", "/proc/self/fd/3"}, args...)
	cmd = exec.CommandContext(ctx, "docker", all...) //nolint:gosec // no shell, and the name is checked by the caller
	cmd.Dir = dir                                    // so that no compose file of nawa's own folder is picked up
	cmd.ExtraFiles = files
	cmd.WaitDelay = 10 * time.Second
	// none of nawa's secrets, and no HOME, so that ${HOME} is for the user to set
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"DOCKER_CONFIG=" + cmp.Or(os.Getenv("DOCKER_CONFIG"), filepath.Join(os.Getenv("HOME"), ".docker")),
		// the daemon that nawa's own client uses, whatever docker context is selected
		"DOCKER_HOST=" + cmp.Or(os.Getenv("DOCKER_HOST"), client.DefaultDockerHost),
	}
	for _, key := range []string{"DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_API_VERSION"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd, cleanupFiles, nil
}

// ComposeError is docker compose refusing a file. Its Output can quote env values, so it is left out
// of the message, which may be logged.
type ComposeError struct {
	Output string
}

func (e *ComposeError) Error() string { return "docker compose refused the file" }

func (e *ComposeError) Unwrap() error { return ErrInvalidCompose }

var ErrTildePath = errors.New("paths starting with ~ are not supported, use a full path")

// Validate checks that docker compose accepts the YAML with the env, before either is saved. It
// returns the variables that have no value, which stop a deploy but not a save.
func (c *Catalog) Validate(ctx context.Context, name, compose, env string) (missing []string, err error) {
	if !validName.MatchString(name) {
		return nil, ErrInvalidName
	}
	global, _, err := c.ReadGlobalEnv(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to read the global env: %w", err)
	}
	values, err := ParseEnv(env, global)
	if err != nil {
		return nil, err
	}
	missing, err = MissingVariables(compose, values.Resolved)
	if err != nil {
		return nil, err
	}

	release, err := c.claim(name)
	if err != nil {
		return nil, err
	}
	defer release()
	c.mu.Lock()
	defer c.mu.Unlock()

	dir := filepath.Join(c.dir, name)
	_, statErr := os.Lstat(dir)
	if err := makeDir(dir); err != nil {
		return nil, fmt.Errorf("failed to create dir for stack(%q): %w", name, err)
	}
	// a stack that isn't saved yet leaves nothing behind
	if errors.Is(statErr, os.ErrNotExist) {
		defer func() {
			// a folder that isn't empty stays, as when a file was dropped in meanwhile
			if rmErr := os.Remove(dir); rmErr != nil && !errors.Is(rmErr, os.ErrExist) {
				err = errors.Join(err, fmt.Errorf("failed to remove dir for stack(%q): %w", name, rmErr))
			}
		}()
	}

	// compose refuses some good files when variables are blank, so don't fill them in
	if err := c.checkComposeValues(ctx, name, compose, values, len(missing) == 0); err != nil {
		return nil, err
	}
	return missing, nil
}

// checkComposeValues has docker compose check the YAML, in the folder of the stack, which must exist.
func (c *Catalog) checkComposeValues(ctx context.Context, name, compose string, env EnvValues, interpolate bool) error {
	args := []string{"--file", "-", "config", "--quiet"}
	if !interpolate {
		args = append(args, "--no-interpolate")
	}
	cmd, cleanup, err := c.composeCommand(ctx, name, env, args...)
	if err != nil {
		return err
	}
	defer cleanup()
	var output bytes.Buffer
	cmd.Stdin = strings.NewReader(compose)
	cmd.Stderr = &output

	err = cmd.Run()
	if _, refused := errors.AsType[*exec.ExitError](err); refused && ctx.Err() == nil {
		return fmt.Errorf("failed to validate stack(%q): %w", name, &ComposeError{Output: output.String()})
	}
	if err != nil {
		return fmt.Errorf("failed to run docker compose for stack(%q): %w", name, errors.Join(ctx.Err(), err))
	}
	// compose only warns, and would then use a folder literally named ~
	if strings.Contains(output.String(), "cannot expand '~'") {
		return fmt.Errorf("failed to validate stack(%q): %w: %w", name, ErrInvalidCompose, ErrTildePath)
	}
	return nil
}
