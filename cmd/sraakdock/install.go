package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/secure"
)

// outboundIP is the address of the default route's interface. No packet is sent.
func outboundIP() (string, error) {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}

func install(args []string) error {
	f := flagSet("install")
	image := f.String("image", "sraakdock:"+config.Version, "image the server runs from")
	staging := f.Bool("acme-staging", false, "use Let's Encrypt's test certificates")
	ip := f.String("ip", "", "address other swarm nodes reach this server at")
	setupPort := f.Int("setup-port", config.ControlPort, "port of the first-time setup page")
	httpPort := f.Int("http-port", 0, "public HTTP port (default 80)")
	httpsPort := f.Int("https-port", 0, "public HTTPS port (default 443)")
	if err := f.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	cfg, err := config.Load(baseDir())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Data(), 0o755); err != nil {
		return err
	}
	d, err := docker.New(cfg.Data("docker-config"))
	if err != nil {
		return err
	}

	// The advertise address is that of the host, so install needs --network host.
	if *ip == "" {
		if *ip, err = outboundIP(); err != nil {
			return fmt.Errorf("cannot detect this server's address, pass --ip: %w", err)
		}
	}
	if _, err := netip.ParseAddr(*ip); err != nil {
		return fmt.Errorf("invalid --ip: %w", err)
	}
	info, err := d.API.Info(ctx, client.InfoOptions{})
	if err != nil {
		return fmt.Errorf("cannot talk to Docker (is /var/run/docker.sock mounted?): %w", err)
	}
	if info.Info.Swarm.LocalNodeState == swarm.LocalNodeStateInactive {
		fmt.Println("Initialising Docker Swarm at", *ip)
		if _, err := d.API.SwarmInit(ctx, client.SwarmInitOptions{ListenAddr: "0.0.0.0:2377", AdvertiseAddr: *ip}); err != nil {
			return err
		}
		if info, err = d.API.Info(ctx, client.InfoOptions{}); err != nil {
			return err
		}
	}
	if !info.Info.Swarm.ControlAvailable {
		return errors.New("this server is in a swarm but is not a manager")
	}
	if existing, err := d.Service(ctx, config.ControlService); err != nil {
		return err
	} else if existing != nil {
		return errors.New("sraakdock is already installed on this swarm")
	}

	nets, err := d.API.NetworkList(ctx, client.NetworkListOptions{Filters: client.Filters{}.Add("name", config.NetworkName)})
	if err != nil {
		return err
	}
	if len(nets.Items) == 0 {
		if _, err := d.API.NetworkCreate(ctx, config.NetworkName, client.NetworkCreateOptions{Driver: "overlay", Attachable: true}); err != nil {
			return err
		}
	}
	secrets, err := d.API.SecretList(ctx, client.SecretListOptions{Filters: client.Filters{}.Add("name", config.KeySecretName)})
	if err != nil {
		return err
	}
	var secretID string
	for _, s := range secrets.Items {
		if s.Spec.Name == config.KeySecretName {
			secretID = s.ID
		}
	}
	if secretID == "" {
		key := make([]byte, 32)
		rand.Read(key)
		res, err := d.API.SecretCreate(ctx, client.SecretCreateOptions{Spec: swarm.SecretSpec{
			Annotations: swarm.Annotations{Name: config.KeySecretName}, Data: key,
		}})
		if err != nil {
			return err
		}
		secretID = res.ID
	}

	if *httpPort > 0 || *httpsPort > 0 {
		override := map[string]int{}
		if *httpPort > 0 {
			override["httpPort"] = *httpPort
		}
		if *httpsPort > 0 {
			override["httpsPort"] = *httpsPort
		}
		b, _ := json.Marshal(override)
		if err := os.WriteFile(cfg.Data("config-override.json"), b, 0o644); err != nil {
			return err
		}
	}

	code := secure.Token(16)
	boot := bootstrap{ACMEStaging: *staging, SetupCodeHash: secure.Hash(code)}
	b, err := json.Marshal(boot)
	if err != nil {
		return err
	}
	if err := os.WriteFile(cfg.Data("bootstrap.json"), b, 0o600); err != nil {
		return err
	}

	one := uint64(1)
	spec := swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: config.ControlService},
		Mode:        swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &one}},
		TaskTemplate: swarm.TaskSpec{
			ContainerSpec: &swarm.ContainerSpec{
				Image: *image,
				Args:  []string{"serve"},
				Env:   []string{"SRAAKDOCK_BASE=" + cfg.BaseDir},
				Mounts: []mount.Mount{
					{Type: mount.TypeBind, Source: "/var/run/docker.sock", Target: "/var/run/docker.sock"},
					{Type: mount.TypeBind, Source: cfg.BaseDir, Target: cfg.BaseDir},
				},
				Secrets: []*swarm.SecretReference{{
					SecretID: secretID, SecretName: config.KeySecretName,
					File: &swarm.SecretReferenceFileTarget{Name: config.KeySecretName, UID: "0", GID: "0", Mode: 0o400},
				}},
			},
			Placement: &swarm.Placement{Constraints: []string{"node.id == " + info.Info.Swarm.NodeID}},
			Networks:  []swarm.NetworkAttachmentConfig{{Target: config.NetworkName}},
		},
		// Only one instance may use the database at a time.
		UpdateConfig: &swarm.UpdateConfig{Order: swarm.UpdateOrderStopFirst},
	}
	// Published only until the dashboard has a domain and HTTPS.
	spec.EndpointSpec = &swarm.EndpointSpec{Ports: []swarm.PortConfig{{
		Protocol: "tcp", TargetPort: config.ControlPort, PublishedPort: uint32(*setupPort),
		PublishMode: swarm.PortConfigPublishModeHost,
	}}}
	if err := d.Apply(ctx, spec, ""); err != nil {
		return err
	}

	// Behind NAT the address found here is private; the public one is needed.
	host := *ip
	if addr, err := netip.ParseAddr(host); err == nil && addr.IsPrivate() {
		host = "<public-ip>"
	}
	fmt.Println("\nsraakdock is starting. Finish the setup in a browser:")
	fmt.Printf("\n  http://%s/#setup=%s\n\n", net.JoinHostPort(host, strconv.Itoa(*setupPort)), code)
	fmt.Println("Logs: docker service logs -f", config.ControlService)
	return nil
}
