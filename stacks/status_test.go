package stacks

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/google/go-cmp/cmp"
)

// a docker that hashes the services a and b as h1 and h2
const fakeHashes = `case "$*" in *--hash*) echo "a h1"; echo "b h2" ;; esac`

// ownContainer is one that compose made for the stack web
func ownContainer(c *Catalog, service, hash string) container.Summary {
	return container.Summary{ID: service, State: "running", Labels: map[string]string{
		"com.docker.compose.project.working_dir": c.dir + "/web",
		"com.docker.compose.service":             service,
		"com.docker.compose.config-hash":         hash,
	}}
}

func mustDeploy(t *testing.T, c *Catalog) {
	t.Helper()
	time.Sleep(5 * time.Millisecond) // more than the precision of deployed_at
	action, err := c.ComposeUpAction(t.Context(), "web", nil)
	if err != nil {
		t.Fatalf("ComposeUpAction() error = %v", err)
	}
	if err := action(io.Discard); err != nil {
		t.Fatalf("action() error = %v", err)
	}
}

func mustStatus(t *testing.T, c *Catalog, containers ...container.Summary) Status {
	t.Helper()
	status, err := c.Status(t.Context(), "web", containers)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	return status
}

func mustUpdate(t *testing.T, c *Catalog, compose string) {
	t.Helper()
	if _, err := c.Update(t.Context(), "web", compose, "", mustRead(t, c, "web").ContentHash); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
}

func TestStatus_Undeployed(t *testing.T) {
	tests := map[string]struct {
		deployed bool              // by nawa, before the change
		change   string            // the YAML saved since, if any
		hashes   map[string]string // of the containers, by service
		want     bool
	}{
		"no containers":                          {deployed: true, want: true},
		"as the containers are":                  {deployed: true, hashes: map[string]string{"a": "h1", "b": "h2"}},
		"another hash":                           {deployed: true, hashes: map[string]string{"a": "h1", "b": "old"}, want: true},
		"a service that is gone":                 {deployed: true, hashes: map[string]string{"a": "h1", "b": "h2", "c": "h3"}, want: true},
		"the YAML, in what the hash leaves out":  {deployed: true, change: composeV2, hashes: map[string]string{"a": "h1", "b": "h2"}, want: true},
		"a service without a container":          {deployed: true, hashes: map[string]string{"a": "h1"}},
		"never recorded":                         {hashes: map[string]string{"a": "h1", "b": "h2"}},
		"never recorded, a service is not there": {hashes: map[string]string{"a": "h1"}, want: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fakeCompose(t, fakeHashes)
			c := newTestCatalog(t)
			mustCreate(t, c, "web", composeV1, "")
			if tt.deployed {
				mustDeploy(t, c)
			}
			if tt.change != "" {
				mustUpdate(t, c, tt.change)
			}
			containers := make([]container.Summary, 0, len(tt.hashes))
			for service, hash := range tt.hashes {
				containers = append(containers, ownContainer(c, service, hash))
			}

			got := mustStatus(t, c, containers...)
			if got.Undeployed == nil || *got.Undeployed != tt.want {
				t.Errorf("want undeployed %v, got %v (%v)", tt.want, got.Undeployed, got.CompareErr)
			}
			if (got.DeployedVersion != "") != tt.deployed || got.DeployedAt.IsZero() == tt.deployed {
				t.Errorf("want a record %v, got %+v", tt.deployed, got)
			}
		})
	}
}

func TestStatus_CannotTell(t *testing.T) {
	fakeCompose(t, "echo secret >&2; exit 1")
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	got := mustStatus(t, c, ownContainer(c, "a", "h1"))
	if got.Undeployed != nil || got.CompareErr == nil || got.State != StateRunning {
		t.Errorf("want a status that can't tell, got %+v", got)
	}

	if _, err := c.Status(t.Context(), "nope", nil); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("want ErrStackNotFound, got %v", err)
	}
}

// the deployed version is the one deployed last, not the newest
func TestStatus_DeployedVersion(t *testing.T) {
	fakeCompose(t, "exit 0")
	c := newTestCatalog(t)
	mustCreate(t, c, "web", composeV1, "")
	mustDeploy(t, c)
	mustUpdate(t, c, composeV2)
	mustDeploy(t, c)
	second := mustRead(t, c, "web").Version
	mustUpdate(t, c, composeV1)

	if got := mustStatus(t, c); got.DeployedVersion != second {
		t.Errorf("want %s to be deployed, got %+v", second, got)
	}
}

func TestComposeUpAction_Records(t *testing.T) {
	t.Run("nothing when compose fails", func(t *testing.T) {
		fakeCompose(t, `case "$*" in *config*) exit 0 ;; esac; exit 1`)
		c := newTestCatalog(t)
		mustCreate(t, c, "web", composeV1, "")
		action, err := c.ComposeUpAction(t.Context(), "web", nil)
		if err != nil {
			t.Fatalf("ComposeUpAction() error = %v", err)
		}
		if err := action(io.Discard); err == nil || errors.Is(err, ErrNotRecorded) {
			t.Errorf("want compose to fail, got %v", err)
		}
		if got := mustStatus(t, c); got.DeployedVersion != "" {
			t.Errorf("want no deploy, got %+v", got)
		}
	})
	t.Run("a failure to record", func(t *testing.T) {
		fakeCompose(t, "exit 0")
		c := newTestCatalog(t)
		mustCreate(t, c, "web", composeV1, "")
		action, err := c.ComposeUpAction(t.Context(), "web", nil)
		if err != nil {
			t.Fatalf("ComposeUpAction() error = %v", err)
		}
		if err := c.db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := action(io.Discard); !errors.Is(err, ErrNotRecorded) {
			t.Errorf("want ErrNotRecorded, got %v", err)
		}
		if _, err := c.claim("web"); err != nil {
			t.Errorf("want the stack to be free, got %v", err)
		}
	})
}

func TestState(t *testing.T) {
	c := newTestCatalog(t)
	ctr := func(dir, service string, state container.ContainerState) container.Summary {
		return container.Summary{ID: service, State: state, Labels: map[string]string{
			"com.docker.compose.project.working_dir": dir,
			"com.docker.compose.service":             service,
		}}
	}
	own, other := c.dir+"/web", "/opt/stacks/web"
	tests := map[string]struct {
		containers []container.Summary
		state      string
		services   []string
	}{
		"none":                        {nil, StateNone, []string{}},
		"running":                     {[]container.Summary{ctr(own, "b", "running"), ctr(own, "a", "running")}, StateRunning, []string{"a", "b"}},
		"partial":                     {[]container.Summary{ctr(own, "a", "running"), ctr(own, "b", "exited")}, StatePartial, []string{"a", "b"}},
		"stopped":                     {[]container.Summary{ctr(own, "a", "exited")}, StateStopped, []string{"a"}},
		"another project of the name": {[]container.Summary{ctr(other, "a", "running")}, StateNone, []string{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			state, containers := c.State("web", tt.containers)
			services := make([]string, 0, len(containers))
			for _, ctr := range containers {
				services = append(services, ctr.ID)
			}
			if state != tt.state {
				t.Errorf("want %s, got %s", tt.state, state)
			}
			if diff := cmp.Diff(tt.services, services); diff != "" {
				t.Errorf("containers mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
