package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/secure"
)

// A database may run on any server of the swarm, where Docker cannot run
// commands for us. So sraakdock talks to it over the apps' network with the
// psql and redis-cli that its image carries.

const cleanupImage = "docker:cli"

// run executes a client program, with the password kept out of its arguments.
func run(ctx context.Context, timeout time.Duration, env string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env, "PGCONNECT_TIMEOUT=5")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errs.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func psqlAt(ctx context.Context, host, password string, statements ...string) (string, error) {
	args := []string{"-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-h", host, "-U", "postgres", "-d", "postgres"}
	for _, s := range statements {
		args = append(args, "-c", s)
	}
	return run(ctx, time.Minute, "PGPASSWORD="+password, "psql", args...)
}

func redisAt(ctx context.Context, host, password string, args ...string) (string, error) {
	out, err := run(ctx, 5*time.Second, "REDISCLI_AUTH="+password, "redis-cli", append([]string{"-e", "-h", host}, args...)...)
	if err == nil && (strings.HasPrefix(out, "ERR ") || strings.HasPrefix(out, "NOAUTH") || strings.HasPrefix(out, "WRONGPASS")) {
		err = errors.New(out)
	}
	return out, err
}

// databaseNode turns a chosen server into what is stored: empty for the main one.
func (c *Core) databaseNode(ctx context.Context, id string) (string, error) {
	if id == "" || id == c.NodeID {
		return "", nil
	}
	nodes, err := c.Nodes(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(nodes, func(n Node) bool { return n.ID == id })
	if i < 0 {
		return "", Invalid("that server is not part of the cluster")
	}
	if nodes[i].State != "ready" {
		return "", Invalid("%s is not ready", nodes[i].Hostname)
	}
	return id, nil
}

// onNode is an infrastructure service pinned to a server ("" is the main one).
func (c *Core) onNode(node, name string, cs *swarm.ContainerSpec) swarm.ServiceSpec {
	spec := c.infraSpec(name, cs)
	if node != "" {
		spec.TaskTemplate.Placement = &swarm.Placement{Constraints: []string{"node.id == " + node}}
	}
	return spec
}

// removeVolumeOn removes a volume in the background. Docker only removes local
// volumes, so on another server a short-lived service does it there.
func (c *Core) removeVolumeOn(node, volume string) {
	if node == "" || node == c.NodeID {
		c.removeVolumes(volume)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		name := "sraakdock-cleanup-" + secure.Token(4)
		spec := c.onNode(node, name, &swarm.ContainerSpec{
			Image: cleanupImage,
			Command: []string{"sh", "-c", `for i in $(seq 60); do docker volume rm "$VOLUME" && exit 0; ` +
				`docker volume inspect "$VOLUME" >/dev/null 2>&1 || exit 0; sleep 3; done; exit 1`},
			Env:    []string{"VOLUME=" + volume},
			Mounts: []mount.Mount{{Type: mount.TypeBind, Source: "/var/run/docker.sock", Target: "/var/run/docker.sock"}},
		})
		spec.TaskTemplate.Networks = nil
		spec.TaskTemplate.RestartPolicy = &swarm.RestartPolicy{Condition: swarm.RestartPolicyConditionNone}
		if err := c.Docker.Apply(ctx, spec, ""); err != nil {
			c.Log.Warn("could not remove a database volume", "volume", volume, "error", err)
			return
		}
		defer c.Docker.Remove(context.Background(), name)
		for ctx.Err() == nil {
			time.Sleep(3 * time.Second)
			res, err := c.Docker.API.TaskList(ctx, client.TaskListOptions{Filters: client.Filters{}.Add("service", name)})
			if err != nil {
				continue
			}
			for _, t := range res.Items {
				switch t.Status.State {
				case swarm.TaskStateComplete:
					return
				case swarm.TaskStateFailed, swarm.TaskStateRejected:
					c.Log.Warn("could not remove a database volume", "volume", volume, "error", fmt.Sprint(t.Status.Err))
					return
				}
			}
		}
		c.Log.Warn("could not remove a database volume in time", "volume", volume)
	}()
}
