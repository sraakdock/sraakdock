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
	"strings"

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
	root := f.String("root-domain", "", "apps are served at <app>.<root-domain>")
	dash := f.String("dashboard-domain", "", "dashboard address (default dock.<root-domain>)")
	email := f.String("email", "", "contact address for Let's Encrypt")
	staging := f.Bool("acme-staging", false, "use Let's Encrypt's test certificates")
	noSSL := f.Bool("no-ssl", false, "do not request a certificate for the dashboard")
	ip := f.String("ip", "", "address other swarm nodes reach this server at")
	adminPort := f.Int("admin-port", -1, "publish the dashboard on this port; 0 disables (default 3000 without --root-domain)")
	passwordFile := f.String("password-file", "", "read the admin password from this file instead of generating one")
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

	password, generated := "", false
	if *passwordFile != "" {
		b, err := os.ReadFile(*passwordFile)
		if err != nil {
			return err
		}
		password = strings.TrimSpace(string(b))
	} else {
		password, generated = secure.Token(12), true
	}
	if len(password) < 8 || len(password) > secure.MaxPassword {
		return errors.New("the password must be 8 to 72 characters")
	}
	hash, err := secure.HashPassword(password)
	if err != nil {
		return err
	}
	boot := bootstrap{
		RootDomain: strings.ToLower(*root), DashboardDomain: strings.ToLower(*dash), Email: *email,
		ACMEStaging: *staging, SSL: !*noSSL && *root != "", PasswordHash: hash,
	}
	if boot.RootDomain != "" && boot.DashboardDomain == "" {
		boot.DashboardDomain = "dock." + boot.RootDomain
	}
	b, err := json.Marshal(boot)
	if err != nil {
		return err
	}
	if err := os.WriteFile(cfg.Data("bootstrap.json"), b, 0o600); err != nil {
		return err
	}

	if *adminPort < 0 {
		*adminPort = 0
		if *root == "" {
			*adminPort = config.ControlPort
		}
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
	if *adminPort > 0 {
		spec.EndpointSpec = &swarm.EndpointSpec{Ports: []swarm.PortConfig{{
			Protocol: "tcp", TargetPort: config.ControlPort, PublishedPort: uint32(*adminPort),
			PublishMode: swarm.PortConfigPublishModeHost,
		}}}
	}
	if err := d.Apply(ctx, spec, ""); err != nil {
		return err
	}

	fmt.Println("\nsraakdock is starting.")
	switch {
	case boot.SSL:
		fmt.Printf("Dashboard: https://%s (the certificate takes about a minute)\n", boot.DashboardDomain)
	case boot.DashboardDomain != "":
		fmt.Printf("Dashboard: http://%s\n", boot.DashboardDomain)
	}
	if *adminPort > 0 {
		fmt.Printf("Dashboard: http://%s:%d (unencrypted)\n", *ip, *adminPort)
	}
	if generated {
		fmt.Println("Admin password:", password)
	}
	fmt.Println("Logs: docker service logs -f", config.ControlService)
	return nil
}
