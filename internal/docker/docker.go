// Package docker wraps the Docker Engine API and CLI.
package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

type Docker struct {
	API *client.Client
	// ConfigDir holds the CLI's registry logins.
	ConfigDir string
}

func New(configDir string) (*Docker, error) {
	api, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	return &Docker{API: api, ConfigDir: configDir}, nil
}

// Auth encodes registry credentials for swarm services.
func Auth(user, password, server string) string {
	b, _ := json.Marshal(map[string]string{"username": user, "password": password, "serveraddress": server})
	return base64.URLEncoding.EncodeToString(b)
}

// Run executes the docker CLI, streaming combined output to out.
func (d *Docker) Run(ctx context.Context, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(), "DOCKER_CONFIG="+d.ConfigDir, "DOCKER_BUILDKIT=1",
		// The image keeps CLI plugins in the default system directory, which DOCKER_CONFIG does not hide.
		"BUILDKIT_PROGRESS=plain")
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

// Output runs the docker CLI and returns its output, including it in errors.
func (d *Docker) Output(ctx context.Context, args ...string) (string, error) {
	var buf bytes.Buffer
	if err := d.Run(ctx, &buf, args...); err != nil {
		return buf.String(), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(buf.String()))
	}
	return buf.String(), nil
}

// Service returns nil without error when the service does not exist.
func (d *Docker) Service(ctx context.Context, name string) (*swarm.Service, error) {
	list, err := d.API.ServiceList(ctx, client.ServiceListOptions{Filters: client.Filters{}.Add("name", name)})
	if err != nil {
		return nil, err
	}
	for _, s := range list.Items {
		if s.Spec.Name == name {
			return &s, nil
		}
	}
	return nil, nil
}

// Apply creates the service or updates it to spec.
func (d *Docker) Apply(ctx context.Context, spec swarm.ServiceSpec, auth string) error {
	cur, err := d.Service(ctx, spec.Name)
	if err != nil {
		return err
	}
	if cur == nil {
		_, err = d.API.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: spec, EncodedRegistryAuth: auth})
		return err
	}
	spec.TaskTemplate.ForceUpdate = cur.Spec.TaskTemplate.ForceUpdate
	_, err = d.API.ServiceUpdate(ctx, cur.ID, client.ServiceUpdateOptions{
		Version: cur.Version, Spec: spec, EncodedRegistryAuth: auth,
	})
	return err
}

// Restart forces the tasks of a service to be replaced.
func (d *Docker) Restart(ctx context.Context, name string) error {
	cur, err := d.Service(ctx, name)
	if err != nil || cur == nil {
		return err
	}
	spec := cur.Spec
	spec.TaskTemplate.ForceUpdate++
	_, err = d.API.ServiceUpdate(ctx, cur.ID, client.ServiceUpdateOptions{
		Version: cur.Version, Spec: spec, RegistryAuthFrom: swarm.RegistryAuthFromSpec,
	})
	return err
}

func (d *Docker) Remove(ctx context.Context, name string) error {
	cur, err := d.Service(ctx, name)
	if err != nil || cur == nil {
		return err
	}
	_, err = d.API.ServiceRemove(ctx, cur.ID, client.ServiceRemoveOptions{})
	return err
}

// Exec runs a command in the local container of a service.
func (d *Docker) Exec(ctx context.Context, service string, cmd ...string) (string, error) {
	list, err := d.API.ContainerList(ctx, client.ContainerListOptions{
		Filters: client.Filters{}.Add("label", "com.docker.swarm.service.name="+service).Add("status", "running"),
	})
	if err != nil {
		return "", err
	}
	if len(list.Items) == 0 {
		return "", fmt.Errorf("%s has no running container", service)
	}
	return d.Output(ctx, append([]string{"exec", list.Items[0].ID}, cmd...)...)
}

// Logs returns the last lines of a service's output.
func (d *Docker) Logs(ctx context.Context, service string, lines int) (string, error) {
	svc, err := d.Service(ctx, service)
	if err != nil {
		return "", err
	}
	if svc == nil {
		return "", errors.New("service does not exist")
	}
	r, err := d.API.ServiceLogs(ctx, svc.ID, client.ServiceLogsOptions{
		ShowStdout: true, ShowStderr: true, Timestamps: true, Tail: fmt.Sprint(lines),
	})
	if err != nil {
		return "", err
	}
	defer r.Close()
	out, err := demux(r)
	return newest(out, lines), err
}

// newest returns the last n lines in time order. Docker returns a service's logs
// container by container, replaced ones included, so the latest lines are not
// necessarily at the end. Each line starts with a fixed width timestamp.
func newest(logs string, n int) string {
	all := strings.SplitAfter(logs, "\n")
	if all[len(all)-1] == "" {
		all = all[:len(all)-1]
	}
	stamp := func(line string) string {
		t, _, _ := strings.Cut(line, " ")
		return t
	}
	slices.SortStableFunc(all, func(a, b string) int { return strings.Compare(stamp(a), stamp(b)) })
	return strings.Join(all[max(0, len(all)-n):], "")
}

// demux strips Docker's 8 byte stream headers.
func demux(r io.Reader) (string, error) {
	var out strings.Builder
	var head [8]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
				return out.String(), nil
			}
			return out.String(), err
		}
		if _, err := io.CopyN(&out, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return out.String(), err
		}
	}
}
