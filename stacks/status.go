package stacks

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"

	"github.com/occamist/nawa/store"
)

const (
	StateNone    = "none"    // it has no containers
	StateRunning = "running" // every container runs
	StatePartial = "partial" // only some run
	StateStopped = "stopped" // none runs
)

// State sums up the containers of a stack, and returns them ordered by service. containers can be of
// any compose project, only those that run from the stack's folder are the stack's.
func (c *Catalog) State(name string, containers []container.Summary) (string, []container.Summary) {
	dir := filepath.Join(c.dir, name)
	own, running := []container.Summary{}, 0
	for _, ctr := range containers {
		if ctr.Labels["com.docker.compose.project.working_dir"] != dir {
			continue
		}
		own = append(own, ctr)
		if ctr.State == container.StateRunning {
			running++
		}
	}
	slices.SortFunc(own, func(a, b container.Summary) int {
		return cmp.Compare(a.Labels["com.docker.compose.service"], b.Labels["com.docker.compose.service"])
	})
	switch running {
	case len(own):
		if running == 0 {
			return StateNone, own
		}
		return StateRunning, own
	case 0:
		return StateStopped, own
	}
	return StatePartial, own
}

type Status struct {
	State           string // one of the State constants
	Containers      []container.Summary
	DeployedVersion string    // id of the version that was last deployed, "" if never
	DeployedAt      time.Time // zero if never deployed
	// Undeployed is true if a deploy would change something, nil if that can't be told
	Undeployed *bool
	CompareErr error // why Undeployed is nil, safe to log
}

// Status reports on a stack. containers are as for State.
//
// Compose labels each container with a hash of its service, which the YAML and env of today must still
// give. The hash leaves out some of the YAML, such as replicas and networks, so the YAML is also
// compared with the one that was deployed.
func (c *Catalog) Status(ctx context.Context, name string, containers []container.Summary) (Status, error) {
	if !validName.MatchString(name) {
		return Status{}, ErrInvalidName
	}
	var s Stack
	var global string
	var deployed store.DeployedStackVersion
	err := c.db.WithTx(ctx, func(tx *store.Tx) (err error) {
		if s, _, err = c.read(ctx, tx, name); err != nil {
			return err
		}
		if global, err = c.readEnv(ctx, tx, ""); err != nil {
			return fmt.Errorf("failed to read the global env: %w", err)
		}
		deployed, err = tx.QueryDeployedStackVersion(ctx, name)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("failed to query deployed version of stack(%q): %w", name, err)
		}
		return nil
	})
	if err != nil {
		return Status{}, fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	status := Status{DeployedVersion: deployed.ID, DeployedAt: deployed.DeployedAt}
	status.State, status.Containers = c.State(name, containers)

	recorded := deployed.ID != ""
	if len(status.Containers) == 0 || recorded && deployed.Compose != s.Compose {
		status.Undeployed = new(true)
		return status, nil
	}

	env, err := ParseEnv(s.Env, global)
	if err != nil {
		status.CompareErr = err
		return status, nil
	}
	cmd, cleanup, err := c.composeCommand(ctx, name, env, "--file", "-", "config", "--hash", "*")
	if err != nil {
		status.CompareErr = err
		return status, nil
	}
	defer cleanup()
	var output bytes.Buffer
	cmd.Stdin = strings.NewReader(s.Compose)
	cmd.Stdout = &output // stderr is dropped, as it can quote env values
	if err := cmd.Run(); err != nil {
		status.CompareErr = fmt.Errorf("failed to hash the services of stack(%q): %w", name, errors.Join(ctx.Err(), err))
		return status, nil
	}
	hashes := map[string]string{} // of each service, as "web 9f86d081..." lines
	for line := range strings.Lines(output.String()) {
		if service, hash, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			hashes[service] = hash
		}
	}

	differs := false
	deployedServices := map[string]bool{}
	for _, ctr := range status.Containers {
		service := ctr.Labels["com.docker.compose.service"]
		deployedServices[service] = true
		differs = differs || hashes[service] != ctr.Labels["com.docker.compose.config-hash"]
	}
	// without a record a deploy may have failed half way. With one, a service can be scaled to nothing
	if !recorded {
		for service := range hashes {
			differs = differs || !deployedServices[service]
		}
	}
	status.Undeployed = &differs
	return status, nil
}
