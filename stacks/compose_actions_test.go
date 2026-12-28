package stacks

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

func TestComposeUpAction_Refuses(t *testing.T) {
	const needsVariable = service + "    labels:\n      a: ${B}\n"
	tests := map[string]struct {
		compose     string
		setUp       func(t *testing.T, c *Catalog)
		projectDirs []string
		want        error
	}{
		"edited by hand": {
			setUp: func(t *testing.T, c *Catalog) {
				t.Helper()
				mustPlace(t, c, "web", composeFile, composeV2)
			},
			want: ErrUnsynced,
		},
		"file gone": {
			setUp: func(t *testing.T, c *Catalog) {
				t.Helper()
				if err := os.Remove(filepath.Join(c.dir, "web", composeFile)); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrUnsynced,
		},
		"unusable file": {
			setUp: func(t *testing.T, c *Catalog) {
				t.Helper()
				mustPlace(t, c, "web", composeFile, "\xff")
			},
			want: ErrUnusableFile,
		},
		"missing variable": {compose: needsVariable, want: ErrMissingVariables},
		"refused by compose": {
			compose: service + "    nonsense: true\n",
			want:    ErrInvalidCompose,
		},
		"another project": {projectDirs: []string{"/opt/stacks/web"}, want: ErrOtherProject},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newTestCatalog(t)
			compose := tt.compose
			if compose == "" {
				compose = composeV1
			}
			mustCreate(t, c, "web", compose, "")
			if tt.setUp != nil {
				tt.setUp(t, c)
			}

			if _, err := c.ComposeUpAction(t.Context(), "web", tt.projectDirs); !errors.Is(err, tt.want) {
				t.Errorf("want %v, got %v", tt.want, err)
			}
			// a refusal leaves the stack free
			if _, err := c.claim("web"); err != nil {
				t.Errorf("claim() error = %v", err)
			}
		})
	}
}

func TestComposeAction_UnknownStack(t *testing.T) {
	c := newTestCatalog(t)
	for name, makeAction := range map[string]func(context.Context, string, []string) (ComposeActionFunc, error){
		"deploy": c.ComposeUpAction, "stop": c.ComposeStopAction,
		"restart": c.ComposeRestartAction, "down": c.ComposeDownAction,
	} {
		if _, err := makeAction(t.Context(), "web", nil); !errors.Is(err, ErrStackNotFound) {
			t.Errorf("%s: want ErrStackNotFound, got %v", name, err)
		}
		if _, err := makeAction(t.Context(), "../web", nil); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%s: want ErrInvalidName, got %v", name, err)
		}
	}
	// left over containers of a stack that is gone
	if err := c.Delete(t.Context(), "web", []string{filepath.Join(c.dir, "web")}); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("delete: want ErrStackNotFound, got %v", err)
	}
}

// fakeCompose makes "docker" a shell script that runs body.
func fakeCompose(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDelete_Teardown(t *testing.T) {
	const own, other = "own", "/opt/stacks/web"
	tests := map[string]struct {
		projectDirs []string
		fail        bool
		want        error
		ran         bool
	}{
		"no containers":     {},
		"its containers":    {projectDirs: []string{own}, ran: true},
		"another project":   {projectDirs: []string{other}},
		"its and another's": {projectDirs: []string{own, other}, want: ErrOtherProject},
		"teardown fails":    {projectDirs: []string{own}, fail: true, ran: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			script := "echo \"$*\" >>'" + calls + "'"
			if tt.fail {
				script += "\necho boom >&2\nexit 1"
			}
			fakeCompose(t, script)
			c := newTestCatalog(t)
			mustCreate(t, c, "web", service, "")
			dirs := make([]string, len(tt.projectDirs))
			for i, dir := range tt.projectDirs {
				dirs[i] = dir
				if dir == own {
					dirs[i] = filepath.Join(c.dir, "web")
				}
			}

			err := c.Delete(t.Context(), "web", dirs)

			if tt.fail {
				failed, ok := errors.AsType[*TeardownError](err)
				if !ok || !strings.Contains(failed.Output, "boom") || strings.Contains(err.Error(), "boom") {
					t.Errorf("want a TeardownError that holds the output, got %v", err)
				}
			} else if !errors.Is(err, tt.want) {
				t.Errorf("want %v, got %v", tt.want, err)
			}
			got, _ := os.ReadFile(calls) //nolint:gosec // made by this test
			if ran := strings.Contains(string(got), " down --remove-orphans"); ran != tt.ran {
				t.Errorf("want compose down %v, got calls %q", tt.ran, got)
			}
			// a stack that wasn't deleted is whole, and free
			_, readErr := c.Read(t.Context(), "web")
			if kept := err != nil; kept != (readErr == nil) {
				t.Errorf("want kept = %v, got read error %v", kept, readErr)
			}
			if _, err := c.claim("web"); err != nil {
				t.Errorf("claim() error = %v", err)
			}
		})
	}
}

func TestComposeAction_TimeLimit(t *testing.T) {
	// compose never ends
	fakeCompose(t, "exec sleep 10")
	limit := composeActionTimeout
	composeActionTimeout = 100 * time.Millisecond
	t.Cleanup(func() { composeActionTimeout = limit })

	c := newTestCatalog(t)
	mustCreate(t, c, "web", service, "")
	action, err := c.ComposeDownAction(t.Context(), "web", nil)
	if err != nil {
		t.Fatalf("ComposeDownAction() error = %v", err)
	}
	if err := action(io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want context.DeadlineExceeded, got %v", err)
	}
}

func TestComposeAction_OnePerStack(t *testing.T) {
	// nothing listens here, so the command fails without a daemon
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	c := newTestCatalog(t)
	mustCreate(t, c, "web", service, "")
	action, err := c.ComposeUpAction(t.Context(), "web", nil)
	if err != nil {
		t.Fatalf("ComposeUpAction() error = %v", err)
	}

	_, deployErr := c.ComposeUpAction(t.Context(), "web", nil)
	_, stopErr := c.ComposeStopAction(t.Context(), "web", nil)
	_, validateErr := c.Validate(t.Context(), "web", service, "")
	for name, err := range map[string]error{
		"deploy": deployErr, "stop": stopErr, "validate": validateErr, "delete": c.Delete(t.Context(), "web", nil),
	} {
		if !errors.Is(err, ErrBusy) {
			t.Errorf("%s: want ErrBusy, got %v", name, err)
		}
	}

	var output bytes.Buffer
	if err := action(&output); err == nil || output.Len() == 0 {
		t.Errorf("action(): want a failure with its reason, got %v, %q", err, output.String())
	}
	for link := range envLinks {
		if _, err := os.Lstat(filepath.Join(c.dir, "web", link)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("want %s to be removed, got %v", link, err)
		}
	}
	if err := c.Delete(t.Context(), "web", nil); err != nil {
		t.Errorf("Delete() after the command error = %v", err)
	}
}

// docker returns the output of a docker command.
func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput() //nolint:gosec // made by the tests
	if err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// This one uses the daemon. The random name keeps it away from every project of the host.
func TestComposeLifecycle(t *testing.T) {
	// the daemon that composeCommand uses, so that docker() and the cleanup ask the same one
	t.Setenv("DOCKER_HOST", cmp.Or(os.Getenv("DOCKER_HOST"), client.DefaultDockerHost))
	name := "nawa-test-" + strings.ToLower(rand.Text()[:10])
	t.Cleanup(func() {
		//nolint:usetesting // the test's context has ended by now
		ctx := context.Background()
		//nolint:gosec // the name made above
		out, err := exec.CommandContext(ctx, "docker", "compose", "--project-name", name,
			"down", "--volumes", "--remove-orphans").CombinedOutput()
		if err != nil {
			t.Errorf("clean up: %v: %s", err, out)
		}
	})
	c := newTestCatalog(t)
	mustCreate(t, c, name, `services:
  a:
    image: busybox:latest
    command: sleep 300
    stop_grace_period: 1s
    env_file: [.env]
    environment:
      HELLO: ${GREETING}
    volumes: [data:/data]
volumes:
  data:
`, "GREETING=hello")
	dc, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dc.Close() })
	wantUndeployed := func(want bool) {
		t.Helper()
		containers, err := dc.ContainerList(t.Context(), container.ListOptions{All: true})
		if err != nil {
			t.Fatal(err)
		}
		status, err := c.Status(t.Context(), name, containers)
		if err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		if status.Undeployed == nil || *status.Undeployed != want {
			t.Errorf("want undeployed %v, got %v (%v)", want, status.Undeployed, status.CompareErr)
		}
	}
	// saves the env of the stack and the global one
	setEnv := func(env, global string) {
		t.Helper()
		s := mustRead(t, c, name)
		if _, err := c.Update(t.Context(), name, s.Compose, env, s.ContentHash); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		_, hash, err := c.ReadGlobalEnv(t.Context())
		if err != nil {
			t.Fatalf("ReadGlobalEnv() error = %v", err)
		}
		if _, err := c.WriteGlobalEnv(t.Context(), global, hash); err != nil {
			t.Fatalf("WriteGlobalEnv() error = %v", err)
		}
	}

	run := func(makeAction func(context.Context, string, []string) (ComposeActionFunc, error), projectDirs []string) {
		t.Helper()
		action, err := makeAction(t.Context(), name, projectDirs)
		if err != nil {
			t.Fatalf("makeAction error = %v", err)
		}
		var output bytes.Buffer
		if err := action(&output); err != nil {
			t.Fatalf("action() error = %v: %s", err, output.String())
		}
	}
	filter := "label=com.docker.compose.project=" + name

	run(c.ComposeUpAction, nil)
	// compose labels the containers with the folder that claimProject expects
	dir := docker(t, "ps", "--filter", filter, "--format", `{{.Label "com.docker.compose.project.working_dir"}}`)
	if want := filepath.Join(c.dir, name); dir != want {
		t.Fatalf("want a running container of %q, got %q", want, dir)
	}
	id := docker(t, "ps", "--filter", filter, "--quiet")
	if env := docker(t, "inspect", "--format", "{{.Config.Env}}", id); !strings.Contains(env, "GREETING=hello") {
		t.Errorf("want the env of the stack in the container, got %s", env)
	}
	wantUndeployed(false)
	setEnv("GREETING=hello", "UNUSED=1")
	wantUndeployed(false)
	setEnv("GREETING=changed", "UNUSED=1")
	wantUndeployed(true)
	setEnv("GREETING=hello", "UNUSED=1")
	wantUndeployed(false)

	run(c.ComposeUpAction, []string{dir}) // again, over its own containers

	state := func() string { return docker(t, "ps", "--all", "--filter", filter, "--format", "{{.State}}") }
	run(c.ComposeStopAction, []string{dir})
	if got := state(); got != "exited" {
		t.Errorf("want the container to be stopped, got %q", got)
	}
	run(c.ComposeRestartAction, []string{dir})
	if got := state(); got != "running" {
		t.Errorf("want the container to run again, got %q", got)
	}

	run(c.ComposeDownAction, []string{dir})
	if left := docker(t, "ps", "--all", "--filter", filter, "--quiet"); left != "" {
		t.Errorf("want no containers, got %s", left)
	}
	if volumes := docker(t, "volume", "ls", "--filter", filter, "--quiet"); volumes == "" {
		t.Error("want the volume to be kept")
	}

	run(c.ComposeUpAction, nil)
	if err := c.Delete(t.Context(), name, []string{dir}); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if left := docker(t, "ps", "--all", "--filter", filter, "--quiet"); left != "" {
		t.Errorf("want no containers after the delete, got %s", left)
	}
	if volumes := docker(t, "volume", "ls", "--filter", filter, "--quiet"); volumes == "" {
		t.Error("want the volume to be kept after the delete")
	}
}
