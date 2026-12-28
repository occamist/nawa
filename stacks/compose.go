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

	"golang.org/x/sys/unix"
)

// What an env_file in the YAML can name, and the file descriptor that each link leads to.
var envLinks = map[string]string{".env": "/proc/self/fd/4", ".global.env": "/proc/self/fd/5"}

// composeCommand makes a docker compose command for the stack in dir. The env is passed in memory,
// so that it never reaches the disk. Call cleanup after the command has run.
func composeCommand(ctx context.Context, dir, name string, env EnvValues, args ...string) (cmd *exec.Cmd, cleanup func(), err error) {
	files := make([]*os.File, 0, 3)
	cleanupFiles := func() {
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
			cleanupFiles()
			return nil, nil, fmt.Errorf("failed to create memfd for stack(%q): %w", name, err)
		}
		f := os.NewFile(uintptr(fd), "nawa-env")
		files = append(files, f)
		for key, value := range values {
			if _, err := fmt.Fprintf(f, "%s=\"%s\"\n", key, escapeEnv.Replace(value)); err != nil {
				cleanupFiles()
				return nil, nil, fmt.Errorf("failed to write memfd for stack(%q): %w", name, err)
			}
		}
	}

	// the links never change, so they can stay while other commands use them
	for link, target := range envLinks {
		path := filepath.Join(dir, link)
		err := os.Symlink(target, path)
		if got, _ := os.Readlink(path); errors.Is(err, os.ErrExist) && got == target {
			err = nil
		}
		if err != nil {
			cleanupFiles()
			return nil, nil, fmt.Errorf("failed to link env for stack(%q): %w", name, err)
		}
	}

	all := append([]string{"compose", "--project-name", name, "--project-directory", dir, "--env-file", "/proc/self/fd/3"}, args...)
	cmd = exec.CommandContext(ctx, "docker", all...) //nolint:gosec // no shell, and the name is checked by the caller
	cmd.ExtraFiles = files
	cmd.WaitDelay = 10 * time.Second
	// none of nawa's secrets, and no HOME, so that ${HOME} is for the user to set
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"DOCKER_CONFIG=" + cmp.Or(os.Getenv("DOCKER_CONFIG"), filepath.Join(os.Getenv("HOME"), ".docker")),
	}
	for _, key := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_API_VERSION"} {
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

	c.mu.Lock()
	defer c.mu.Unlock()

	dir := filepath.Join(c.dir, name)
	if _, statErr := os.Lstat(dir); errors.Is(statErr, os.ErrNotExist) {
		// a stack that isn't saved yet, leaves nothing behind
		defer func() { err = errors.Join(err, c.removeFile(name)) }()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create dir for stack(%q): %w", name, err)
	}

	args := []string{"--file", "-", "config", "--quiet"}
	if len(missing) > 0 {
		// compose refuses some good files when variables are blank, so don't fill them in
		args = append(args, "--no-interpolate")
	}
	cmd, cleanup, err := composeCommand(ctx, dir, name, values, args...)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var output bytes.Buffer
	cmd.Stdin = strings.NewReader(compose)
	cmd.Stderr = &output

	err = cmd.Run()
	if _, refused := errors.AsType[*exec.ExitError](err); refused && ctx.Err() == nil {
		return nil, fmt.Errorf("failed to validate stack(%q): %w", name, &ComposeError{Output: output.String()})
	}
	if err != nil {
		return nil, fmt.Errorf("failed to run docker compose for stack(%q): %w", name, errors.Join(ctx.Err(), err))
	}
	// compose only warns, and would then use a folder literally named ~
	if strings.Contains(output.String(), "cannot expand '~'") {
		return nil, fmt.Errorf("failed to validate stack(%q): %w: %w", name, ErrInvalidCompose, ErrTildePath)
	}
	return missing, nil
}
