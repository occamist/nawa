package handlers

// These tests put a script in docker's place, so that no daemon is used.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/occamist/nawa/dockertest"
)

// fakeDocker makes "docker" a shell script. compose config succeeds, with the hash h1 for a service a,
// and the rest runs body.
func fakeDocker(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in *--hash*) echo a h1; exit 0 ;; *config*) exit 0 ;; esac\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestStackActions_Stream(t *testing.T) {
	const lastArg = `eval echo "\${$#}"`
	tests := map[string]struct {
		path, body, want string
	}{
		"deploy": {
			"/stacks/web/deploy", "echo pulling\necho started >&2",
			"data: pulling\n\ndata: started\n\nevent: done\ndata:\n\n",
		},
		"teardown": {
			"/stacks/web/teardown", "echo removed",
			"data: removed\n\nevent: done\ndata:\n\n",
		},
		"long line": {
			"/stacks/web/deploy", `head -c 100000 /dev/zero | tr '\0' a; echo; echo end`,
			"data: " + strings.Repeat("a", 100_000) + "\n\ndata: end\n\nevent: done\ndata:\n\n",
		},
		"stop":    {"/stacks/web/stop", lastArg, "data: stop\n\nevent: done\ndata:\n\n"},
		"restart": {"/stacks/web/restart", lastArg, "data: restart\n\nevent: done\ndata:\n\n"},
		"compose fails": {
			"/stacks/web/deploy", "echo no such image >&2\nexit 1",
			"data: no such image\n\nevent: failed\ndata: docker compose failed\n\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fakeDocker(t, tt.body)
			h, catalog, _ := newStackServer(t)
			if _, err := catalog.Create(t.Context(), "web", testCompose, ""); err != nil {
				t.Fatalf("Create() error = %v", err)
			}

			w := send(t, h, http.MethodPost, tt.path, nil)
			if w.Code != http.StatusOK || w.Body.String() != tt.want {
				t.Errorf("want 200 %q, got %d %q", tt.want, w.Code, w.Body)
			}
			if got := w.Header().Get("Content-Type"); got != "text/event-stream" {
				t.Errorf("want an event stream, got %q", got)
			}
		})
	}
}

func TestStackActions_Refused(t *testing.T) {
	fakeDocker(t, "exit 1")
	h, catalog, _ := newStackServer(t)
	for name, compose := range map[string]string{"taken": testCompose, "web": testCompose + "    labels:\n      a: ${B}\n"} {
		if _, err := catalog.Create(t.Context(), name, compose, ""); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}

	tests := []struct {
		path, message string
		status        int
	}{
		{"/stacks/nope/deploy", "stack not found", http.StatusNotFound},
		{"/stacks/web/deploy", "these variables have no value: B", http.StatusBadRequest},
		{"/stacks/taken/deploy", "nawa didn't deploy", http.StatusConflict},
		// it would remove the other project's containers
		{"/stacks/taken/teardown", "nawa didn't deploy", http.StatusConflict},
		{"/stacks/taken/stop", "nawa didn't deploy", http.StatusConflict},
	}
	for _, tt := range tests {
		w := send(t, h, http.MethodPost, tt.path, nil)
		if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.message) {
			t.Errorf("%s: want %d %q, got %d %q", tt.path, tt.status, tt.message, w.Code, w.Body)
		}
	}
}

func TestDeleteStack_TeardownFails(t *testing.T) {
	fakeDocker(t, "echo boom >&2\nexit 1")
	_, catalog, stacksDir := newStackServer(t)
	if _, err := catalog.Create(t.Context(), "web", testCompose, ""); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	// a container that nawa deployed
	dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"Id":"a","Labels":{"com.docker.compose.project.working_dir":%q}}]`, filepath.Join(stacksDir, "web"))
	}))

	r := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/stacks/web", nil)
	r.SetPathValue("name", "web")
	w := httptest.NewRecorder()
	DeleteStack(catalog, dc)(w, r)

	want := "failed to delete stack: its containers couldn't be torn down, so the stack is kept\nboom\n\n"
	if w.Code != http.StatusInternalServerError || w.Body.String() != want {
		t.Errorf("want 500 %q, got %d %q", want, w.Code, w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("want no-store, got %q", got)
	}
	if _, err := catalog.Read(t.Context(), "web"); err != nil {
		t.Errorf("want the stack to be kept, got %v", err)
	}
}

func TestStackActions_ChecksTimeOut(t *testing.T) {
	// compose config never answers
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, catalog, _ := newStackServer(t)
	if _, err := catalog.Create(t.Context(), "web", testCompose, ""); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "[]")
	}))

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/stacks/web/deploy", nil)
	r.SetPathValue("name", "web")
	w := httptest.NewRecorder()
	DeployStack(catalog, dc, time.Second, time.Minute)(w, r)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("want the checks to be given up, got %d %q", w.Code, w.Body)
	}
}

func TestStackActions_OutliveTheClient(t *testing.T) {
	finished := filepath.Join(t.TempDir(), "finished")
	fakeDocker(t, "echo started\nsleep 1\n: > '"+finished+"'")
	h, catalog, _ := newStackServer(t)
	if _, err := catalog.Create(t.Context(), "web", testCompose, ""); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)

	ctx, leave := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/stacks/web/deploy", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || line != "data: started\n" {
		t.Fatalf("want the first line while compose runs, got %q, %v", line, err)
	}
	leave()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(finished); !errors.Is(err, os.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("compose was stopped when the client left")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
