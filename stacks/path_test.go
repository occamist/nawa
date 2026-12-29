package stacks

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/occamist/nawa/dockertest"
)

func TestCheckSamePath(t *testing.T) {
	id := strings.Repeat("ab", 32)
	inContainer := "1320 1311 0:35 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - btrfs /dev/x rw\n"
	onHost := "25 1 0:23 / / rw - btrfs /dev/x rw\n"
	tests := map[string]struct {
		mountinfo string
		dockerenv bool
		mounts    string // of the container, as the daemon lists them
		running   string // the containers that the daemon lists
		status    int    // of the daemon's answer, 200 if 0
		want      string // text of the error, "" if the path is accepted
		otherPath bool   // the error is ErrOtherPath, which stops nawa
	}{
		"on the host": {mountinfo: onHost},
		"same path": {
			mountinfo: inContainer,
			mounts:    `{"Source":"/opt/nawa","Destination":"/opt/nawa"}`,
		},
		"a parent at the same path": {
			mountinfo: inContainer,
			mounts:    `{"Source":"/opt","Destination":"/opt"}`,
		},
		"another path on the host": {
			mountinfo: inContainer, otherPath: true,
			mounts: `{"Source":"/srv/nawa","Destination":"/opt/nawa"}`,
			want:   "/opt/nawa/stacks in the container is /srv/nawa/stacks on the host",
		},
		"a named volume": {
			mountinfo: inContainer, otherPath: true,
			mounts: `{"Source":"/var/lib/docker/volumes/data/_data","Destination":"/opt/nawa"}`,
			want:   "is /var/lib/docker/volumes/data/_data/stacks on the host",
		},
		"a deeper mount from elsewhere": {
			mountinfo: inContainer, otherPath: true,
			mounts: `{"Source":"/opt","Destination":"/opt"},{"Source":"/srv/stacks","Destination":"/opt/nawa/stacks"}`,
			want:   "is /srv/stacks on the host",
		},
		"not mounted": {
			mountinfo: inContainer, otherPath: true,
			mounts: `{"Source":"/opt/naw","Destination":"/opt/naw"}`,
			want:   "/opt/nawa/stacks is not mounted from the host",
		},
		"a tmpfs": {
			mountinfo: inContainer, otherPath: true,
			mounts: `{"Source":"","Destination":"/opt/nawa"}`,
			want:   "is not mounted from the host",
		},
		"the network of another container": {
			mountinfo: inContainer,
			running:   fmt.Sprintf(`{"Id":"nawa","HostConfig":{"NetworkMode":"container:%s"}}`, id),
			want:      "containers share the network",
		},
		"unknown to the daemon":        {mountinfo: inContainer, status: http.StatusNotFound, want: "failed to inspect"},
		"in a container without an id": {mountinfo: onHost, dockerenv: true, want: "can't be found"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(t, filepath.Join(root, "proc/self/mountinfo"), tt.mountinfo)
			if tt.dockerenv {
				write(t, filepath.Join(root, ".dockerenv"), "")
			}
			dc := dockertest.NewFakeClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				switch {
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					_, _ = fmt.Fprintf(w, `[%s]`, tt.running)
				case strings.HasSuffix(r.URL.Path, "/containers/"+id+"/json"):
					_, _ = fmt.Fprintf(w, `{"Id":%q,"Mounts":[%s]}`, id, tt.mounts)
				default:
					t.Errorf("unexpected request for %s", r.URL.Path)
				}
			}))

			err := CheckSamePath(t.Context(), dc, root, "/opt/nawa/stacks")
			if tt.want == "" {
				if err != nil {
					t.Fatalf("CheckSamePath() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, ErrOtherPath) != tt.otherPath {
				t.Errorf("want an error with %q and ErrOtherPath %v, got %v", tt.want, tt.otherPath, err)
			}
		})
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
