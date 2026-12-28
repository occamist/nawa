package stacks

// These tests run the real `docker compose config`, which needs no daemon, image or container.

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/docker/docker/client"
	"github.com/google/go-cmp/cmp"
)

const service = "services:\n  a:\n    image: nginx\n"

// newComposeCatalog has a folder for the stack, which composeCommand runs in.
func newComposeCatalog(t *testing.T, name string) *Catalog {
	t.Helper()
	c := newTestCatalog(t)
	if err := makeDir(filepath.Join(c.dir, name)); err != nil {
		t.Fatal(err)
	}
	return c
}

// environmentOf is what compose would give the service "a".
func environmentOf(t *testing.T, env EnvValues, compose string) map[string]string {
	t.Helper()
	cmd, cleanup, err := newComposeCatalog(t, "web").composeCommand(t.Context(), "web", env, "--file", "-", "config", "--format", "json")
	if err != nil {
		t.Fatalf("composeCommand() error = %v", err)
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(compose), &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker compose config: %v: %s", err, stderr.String())
	}
	var config struct {
		Services map[string]struct {
			Environment map[string]string
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &config); err != nil {
		t.Fatalf("decode: %v", err)
	}
	got := config.Services["a"].Environment
	// config writes $ as $$
	for key, value := range got {
		got[key] = strings.ReplaceAll(value, "$$", "$")
	}
	return got
}

func TestComposeCommand_Env(t *testing.T) {
	values := map[string]string{
		"PLAIN": "hello", "DOLLAR": "pa$word", "DOUBLE": "a$$b", "BRACE": "${PLAIN}", "QUOTE": `say "hi"`,
		"SINGLE": "it's", "BACKSLASH": `c:\new\table`, "TRAILING": `end\`, "MIXED": `\$"\n`, "HASH": "a #b",
		"LINES": "one\ntwo", "CRLF": "one\r\ntwo", "SPACES": "  padded  ", "UNICODE": "ไทย ✓", "EQUALS": "a=b=c",
	}
	global := map[string]string{"GLOBAL": "g$1"}
	resolved := maps.Clone(values)
	maps.Copy(resolved, global)

	compose := service + "    env_file: [.env, .global.env]\n    environment:\n"
	want := maps.Clone(resolved)
	for key, value := range resolved {
		compose += "      REF_" + key + ": ${" + key + "}\n"
		want["REF_"+key] = value
	}

	got := environmentOf(t, EnvValues{Stack: values, Global: global, Resolved: resolved}, compose)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("environment mismatch (-want +got):\n%s", diff)
	}
}

// --dry-run loads the project as a deploy does, and then changes nothing
func TestComposeCommand_DryRunUp(t *testing.T) {
	env := EnvValues{Stack: map[string]string{"A": "1"}, Global: map[string]string{"B": "2"}}
	const name = "nawa-test-dry-run"
	cmd, cleanup, err := newComposeCatalog(t, name).composeCommand(t.Context(), name, env, "--file", "-", "--dry-run", "up", "--detach")
	if err != nil {
		t.Fatalf("composeCommand() error = %v", err)
	}
	defer cleanup()
	var output bytes.Buffer
	cmd.Stdin, cmd.Stderr = strings.NewReader(service+"    env_file: [.env, .global.env]\n"), &output
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker compose up: %v: %s", err, output.String())
	}
}

func TestComposeCommand_ProcessEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "nawa-secret")
	t.Setenv("ENCRYPTION_KEY", "nawa-key")
	compose := service + "    environment:\n      J: ${JWT_SECRET}\n      E: ${ENCRYPTION_KEY}\n      H: ${HOME}\n"

	got := environmentOf(t, EnvValues{}, compose)
	if diff := cmp.Diff(map[string]string{"J": "", "E": "", "H": ""}, got); diff != "" {
		t.Errorf("want nothing from nawa's env (-want +got):\n%s", diff)
	}
}

func TestComposeCommand_SameDaemon(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "elsewhere")

	cmd, cleanup, err := newComposeCatalog(t, "web").composeCommand(t.Context(), "web", EnvValues{}, "config")
	if err != nil {
		t.Fatalf("composeCommand() error = %v", err)
	}
	t.Cleanup(cleanup)

	if !slices.Contains(cmd.Env, "DOCKER_HOST="+client.DefaultDockerHost) {
		t.Errorf("want the default daemon, got %v", cmd.Env)
	}
}

func TestValidate(t *testing.T) {
	c := newTestCatalog(t)
	mustWriteGlobalEnv(t, c, "IMAGE=nginx")
	tests := []struct {
		name, compose, env string
		missing            []string
	}{
		{"plain", service, "", nil},
		{"global env", "services:\n  a:\n    image: ${IMAGE}\n", "", nil},
		{"env files", service + "    env_file: [.env, .global.env]\n", "A=1", nil},
		{"HOME set by the user", service + "    volumes: ['${HOME}/d:/d', './e:/e']\n", "HOME=/home/me", nil},
		{"missing", service + "    labels:\n      a: ${B}\n      b: ${C:?set it}\n", "", []string{"B", "C"}},
		// compose refuses this one when it fills in a blank
		{"missing number", service + "    deploy:\n      replicas: ${R}\n", "", []string{"R"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			missing, err := c.Validate(t.Context(), "web", tt.compose, tt.env)
			if err != nil {
				refused, _ := errors.AsType[*ComposeError](err)
				t.Fatalf("Validate() error = %v, %+v", err, refused)
			}
			if diff := cmp.Diff(tt.missing, missing); diff != "" {
				t.Errorf("missing mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidate_Rejects(t *testing.T) {
	c := newTestCatalog(t)
	tests := []struct {
		name, stack, compose, env string
		want                      error
	}{
		{"name", "../web", service, "", ErrInvalidName},
		{"env", "web", service, `A="open`, ErrInvalidEnv},
		{"YAML", "web", "services: [", "", ErrInvalidCompose},
		{"schema", "web", service + "    nonsense: true\n", "", ErrInvalidCompose},
		{"schema with missing", "web", service + "    nonsense: ${A}\n", "", ErrInvalidCompose},
		{"no such env file", "web", service + "    env_file: nope.env\n", "", ErrInvalidCompose},
		{"tilde", "web", service + "    volumes: ['~/d:/d']\n", "", ErrTildePath},
		{"tilde from env", "web", service + "    volumes: ['${D}:/d']\n", "D=~/d", ErrTildePath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := c.Validate(t.Context(), tt.stack, tt.compose, tt.env); !errors.Is(err, tt.want) {
				t.Errorf("want %v, got %v", tt.want, err)
			}
		})
	}
	// none of these stacks was saved
	if left, err := os.ReadDir(c.dir); err != nil || len(left) != 0 {
		t.Errorf("want nothing left behind, got %v, %v", left, err)
	}
}

func TestValidate_SecretInOutput(t *testing.T) {
	c := newTestCatalog(t)
	_, err := c.Validate(t.Context(), "web", service+"    ports: ['${PORT}:80']\n", "PORT=hunter2")

	refused, ok := errors.AsType[*ComposeError](err)
	if !ok || !errors.Is(err, ErrInvalidCompose) {
		t.Fatalf("want a ComposeError, got %v", err)
	}
	if !strings.Contains(refused.Output, "hunter2") {
		t.Errorf("want compose's reason in the output, got %q", refused.Output)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("want no env in the message, got %v", err)
	}
}

func TestValidate_ExistingStack(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	// one left by a command that was killed is used again
	if err := os.Symlink(envLinks[".env"], filepath.Join(c.dir, "web", ".env")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Validate(t.Context(), "web", composeV2, ""); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	checkFile(t, c, composeV1)
	// none are left, so that compose can be run by hand
	for link := range envLinks {
		if _, err := os.Lstat(filepath.Join(c.dir, "web", link)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("want %s to be removed, got %v", link, err)
		}
	}

	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(c.dir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want the stack dir to be removed, got %v", err)
	}
}

func TestValidate_FileInTheWay(t *testing.T) {
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	mine := filepath.Join(c.dir, "web", ".env")
	if err := os.WriteFile(mine, []byte("A=mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := c.Validate(t.Context(), "web", composeV1, "")
	blocked, ok := errors.AsType[*FileInTheWayError](err)
	if !ok || blocked.File != "web/.env" || !errors.Is(err, os.ErrExist) {
		t.Errorf("want web/.env to be in the way, got %v", err)
	}
	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if got, err := os.ReadFile(mine); err != nil || string(got) != "A=mine" { //nolint:gosec // a path made above
		t.Errorf("want the user's .env to be kept, got %q, %v", got, err)
	}
}

func TestValidate_NoDocker(t *testing.T) {
	c := newTestCatalog(t)
	t.Setenv("PATH", "")

	_, err := c.Validate(t.Context(), "web", service, "")
	if err == nil || errors.Is(err, ErrInvalidCompose) {
		t.Errorf("want an error that doesn't blame the file, got %v", err)
	}
}

func TestComposeCommand_SharedLinks(t *testing.T) {
	c := newComposeCatalog(t, "web")
	dir := filepath.Join(c.dir, "web")
	cleanups := make([]func(), 0, 2)
	for range 2 {
		_, cleanup, err := c.composeCommand(t.Context(), "web", EnvValues{}, "config")
		if err != nil {
			t.Fatalf("composeCommand() error = %v", err)
		}
		cleanups = append(cleanups, cleanup)
	}

	cleanups[0]()
	if _, err := os.Readlink(filepath.Join(dir, ".env")); err != nil {
		t.Errorf("want the link to stay for the other command, got %v", err)
	}
	cleanups[1]()
	if _, err := os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want the last command to remove the link, got %v", err)
	}
}
