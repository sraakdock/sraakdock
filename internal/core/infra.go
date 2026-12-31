package core

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
	"github.com/sraakdock/sraakdock/internal/config"
)

func bind(source, target string, readOnly bool) mount.Mount {
	return mount.Mount{Type: mount.TypeBind, Source: source, Target: target, ReadOnly: readOnly}
}

func replicas(n uint64) swarm.ServiceMode {
	return swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &n}}
}

func hostPort(published, target uint32, proto network.IPProtocol) swarm.PortConfig {
	return swarm.PortConfig{Protocol: proto, TargetPort: target, PublishedPort: published, PublishMode: swarm.PortConfigPublishModeHost}
}

// infraSpec is a single-replica service pinned to this manager node.
func (c *Core) infraSpec(name string, cs *swarm.ContainerSpec, ports ...swarm.PortConfig) swarm.ServiceSpec {
	spec := swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: name},
		Mode:        replicas(1),
		TaskTemplate: swarm.TaskSpec{
			ContainerSpec: cs,
			Placement:     &swarm.Placement{Constraints: []string{"node.id == " + c.NodeID}},
			Networks:      []swarm.NetworkAttachmentConfig{{Target: config.NetworkName}},
		},
		// Host ports cannot be bound twice, so the old task stops first.
		UpdateConfig: &swarm.UpdateConfig{Order: swarm.UpdateOrderStopFirst},
	}
	if len(ports) > 0 {
		spec.EndpointSpec = &swarm.EndpointSpec{Ports: ports}
	}
	return spec
}

func (c *Core) ensureInfrastructure(ctx context.Context) error {
	nginxDir := c.Cfg.Data("nginx")
	webroot := c.Cfg.Data("webroot")
	// nginx needs a config before it can start.
	if _, err := os.Stat(filepath.Join(nginxDir, "nginx.conf")); os.IsNotExist(err) {
		files, err := c.proxyFiles()
		if err != nil {
			return err
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(nginxDir, name), []byte(content), 0o644); err != nil {
				return err
			}
		}
	}

	existing, err := c.Docker.Service(ctx, config.NginxService)
	if err != nil {
		return err
	}
	if existing == nil {
		spec := c.infraSpec(config.NginxService, &swarm.ContainerSpec{
			Image:   c.Cfg.NginxImage,
			Command: []string{"nginx", "-c", filepath.Join(nginxDir, "nginx.conf"), "-g", "daemon off;"},
			Mounts: []mount.Mount{
				bind(nginxDir, nginxDir, true),
				bind(webroot, webroot, true),
				bind(c.Cfg.Data("letsencrypt"), "/etc/letsencrypt", true),
			},
		},
			hostPort(uint32(c.Cfg.HTTPPort), 80, network.TCP),
			hostPort(uint32(c.Cfg.HTTPSPort), 443, network.TCP))
		if err := c.Docker.Apply(ctx, spec, ""); err != nil {
			return err
		}
	}
	if err := c.ensureCertbot(ctx); err != nil {
		return err
	}
	return c.waitExec(ctx, config.NginxService, "true")
}

func (c *Core) ensureCertbot(ctx context.Context) error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	image := c.Cfg.CertbotImage
	if s.CertbotImage != "" {
		image = s.CertbotImage
	}
	cur, err := c.Docker.Service(ctx, config.CertbotService)
	if err != nil {
		return err
	}
	// Swarm appends the resolved digest to the image name.
	if cur != nil && trimDigest(cur.Spec.TaskTemplate.ContainerSpec.Image) == image {
		return nil
	}
	webroot := c.Cfg.Data("webroot")
	return c.Docker.Apply(ctx, c.infraSpec(config.CertbotService, &swarm.ContainerSpec{
		Image:   image,
		Command: []string{"/bin/sh", "-c", "trap exit TERM; while :; do sleep 3600 & wait $!; done"},
		Mounts: []mount.Mount{
			bind(webroot, webroot, false),
			bind(c.Cfg.Data("letsencrypt"), "/etc/letsencrypt", false),
			bind(c.Cfg.Data("letsencrypt-lib"), "/var/lib/letsencrypt", false),
		},
	}), "")
}

// waitExec waits for a service's container to accept commands.
func (c *Core) waitExec(ctx context.Context, service string, cmd ...string) error {
	var err error
	for range 90 {
		if _, err = c.Docker.Exec(ctx, service, cmd...); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return err
}
