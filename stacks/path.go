package stacks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

// pathOnHost returns where dir of the container is on the host, or "" if it isn't mounted from there.
func pathOnHost(mounts []container.MountPoint, dir string) string {
	var closest container.MountPoint // the deepest mount that holds dir
	var inClosest string             // the path of dir in it
	for _, m := range mounts {
		rel, err := filepath.Rel(m.Destination, dir)
		if err == nil && filepath.IsLocal(rel) && len(m.Destination) > len(closest.Destination) {
			closest, inClosest = m, rel
		}
	}
	if closest.Source == "" { // no mount, or one such as a tmpfs
		return ""
	}
	return filepath.Join(closest.Source, inClosest)
}

// ErrOtherPath is for a data folder that the daemon doesn't have at nawa's path.
var ErrOtherPath = errors.New("use the same path for the data folder on the host and in the container")

// Docker mounts this file of the container over /etc/hostname, whatever hostname it has. With the
// network of another container, it is the file of that one.
var hostnameMount = regexp.MustCompile(`/containers/([0-9a-f]{64})/hostname /etc/hostname `)

// CheckSamePath returns ErrOtherPath if dir has another path on the host, as relative paths in stacks
// need the same one: nil for nawa on the host or a mount of /opt/nawa:/opt/nawa, ErrOtherPath for
// /srv/nawa:/opt/nawa. Another error means that it can't be told. root is "/", except in tests.
func CheckSamePath(ctx context.Context, dc *client.Client, root, dir string) error {
	mountinfo, err := os.ReadFile(filepath.Join(root, "proc/self/mountinfo")) //nolint:gosec // root is not input
	if err != nil {
		return fmt.Errorf("failed to read mountinfo: %w", err)
	}
	match := hostnameMount.FindSubmatch(mountinfo)
	if match == nil {
		if _, err := os.Stat(filepath.Join(root, ".dockerenv")); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.New("nawa runs in a container whose id can't be found")
	}

	id := string(match[1])
	info, err := dc.ContainerInspect(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to inspect nawa's container(%q): %w", id, err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return fmt.Errorf("failed to resolve dir(%q): %w", dir, err)
	}
	onHost := pathOnHost(info.Mounts, dir)
	if onHost == dir {
		return nil
	}

	// with the network of another container, the file and so these mounts are of that one
	running, err := dc.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list containers: %w", err)
	}
	if slices.ContainsFunc(running, func(c container.Summary) bool {
		return c.HostConfig.NetworkMode == "container:"+id
	}) {
		return fmt.Errorf("can't tell which mounts are nawa's, as containers share the network of %q", id)
	}
	if onHost == "" {
		return fmt.Errorf("%w: %s is not mounted from the host", ErrOtherPath, dir)
	}
	return fmt.Errorf("%w: %s in the container is %s on the host", ErrOtherPath, dir, onHost)
}
