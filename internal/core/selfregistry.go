package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"golang.org/x/crypto/bcrypt"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

const (
	registryInternalPort = 5000
	// Releases before this one published the registry here.
	legacyRegistryPort = 996
	registryLabel      = "sraakdock.registry"
)

// selfRegistry returns nil when the built-in registry is not enabled.
func (c *Core) selfRegistry() (*model.Registry, error) {
	regs, err := c.Store.Registries()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(regs, func(r *model.Registry) bool { return r.SelfHosted })
	if i < 0 {
		return nil, nil
	}
	return regs[i], nil
}

func hostOnly(domain string) string {
	if h, _, err := net.SplitHostPort(domain); err == nil {
		return h
	}
	return domain
}

// registryAddress is how clients name the registry: no port when it is 443.
func (c *Core) registryAddress(host string) string {
	if c.Cfg.HTTPSPort == 443 {
		return host
	}
	return host + ":" + strconv.Itoa(c.Cfg.HTTPSPort)
}

// registrySpec describes the registry service, storing images on local disk or,
// if s3 is set, in a bucket. nginx terminates TLS in front of it.
func (c *Core) registrySpec(s3 *model.S3Storage) (swarm.ServiceSpec, error) {
	dir := c.Cfg.Data("registry")
	env := []string{
		"REGISTRY_AUTH=htpasswd", "REGISTRY_AUTH_HTPASSWD_REALM=sraakdock", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd",
		"OTEL_TRACES_EXPORTER=none",
	}
	mounts := []mount.Mount{bind(dir+"/htpasswd", "/auth/htpasswd", true)}
	secret := ""
	if s3 == nil {
		mounts = append(mounts, bind(dir+"/storage", "/var/lib/registry", false))
	} else {
		var err error
		if secret, err = c.Box.Open(s3.SecretKeyEnc); err != nil {
			return swarm.ServiceSpec{}, err
		}
		env = append(env,
			"REGISTRY_STORAGE=s3",
			"REGISTRY_STORAGE_S3_BUCKET="+s3.Bucket,
			"REGISTRY_STORAGE_S3_REGION="+s3.Region,
			"REGISTRY_STORAGE_S3_ACCESSKEY="+s3.AccessKey,
			"REGISTRY_STORAGE_S3_SECRETKEY="+secret,
			// Clients only ever talk to the registry, never to the bucket.
			"REGISTRY_STORAGE_REDIRECT_DISABLE=true",
		)
		if s3.Endpoint != "" {
			env = append(env,
				"REGISTRY_STORAGE_S3_REGIONENDPOINT="+s3.Endpoint,
				"REGISTRY_STORAGE_S3_SECURE="+strconv.FormatBool(strings.HasPrefix(s3.Endpoint, "https://")),
				"REGISTRY_STORAGE_S3_FORCEPATHSTYLE="+strconv.FormatBool(s3.PathStyle),
			)
		}
		if s3.Folder != "" {
			env = append(env, "REGISTRY_STORAGE_S3_ROOTDIRECTORY=/"+s3.Folder)
		}
	}
	// The label tells whether the running service still matches.
	sum := sha256.Sum256([]byte(c.Cfg.RegistryImage + "\n" + strings.Join(env, "\n")))
	env = append(env, "REGISTRY_HTTP_SECRET="+secure.Token(32))
	spec := c.infraSpec(config.RegistryService, &swarm.ContainerSpec{Image: c.Cfg.RegistryImage, Env: env, Mounts: mounts})
	spec.Labels = map[string]string{registryLabel: hex.EncodeToString(sum[:])}
	return spec, nil
}

func (c *Core) applyRegistry(ctx context.Context, s3 *model.S3Storage) error {
	spec, err := c.registrySpec(s3)
	if err != nil {
		return err
	}
	cur, err := c.Docker.Service(ctx, config.RegistryService)
	if err != nil {
		return err
	}
	if cur != nil && cur.Spec.Labels[registryLabel] == spec.Labels[registryLabel] {
		return nil
	}
	if err := c.Docker.Apply(ctx, spec, ""); err != nil {
		return err
	}
	return c.waitTask(ctx, config.RegistryService, spec.TaskTemplate.ContainerSpec.Env)
}

// waitTask waits until a task with the new environment runs, so that the old
// one is not mistaken for it.
func (c *Core) waitTask(ctx context.Context, service string, env []string) error {
	for range 90 {
		tasks, err := c.Docker.API.TaskList(ctx, client.TaskListOptions{
			Filters: client.Filters{}.Add("service", service).Add("desired-state", "running"),
		})
		if err != nil {
			return err
		}
		for _, t := range tasks.Items {
			if t.Status.State == swarm.TaskStateRunning && t.Spec.ContainerSpec != nil && slices.Equal(t.Spec.ContainerSpec.Env, env) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("%s did not start with the new settings", service)
}

// waitRegistry waits until the registry answers through the proxy.
func waitRegistry(ctx context.Context, address string) error {
	client := &http.Client{Timeout: 10 * time.Second}
	var last error
	for range 45 {
		res, err := client.Get("https://" + address + "/v2/")
		if err == nil {
			res.Body.Close()
			// It asks for a password once it is up.
			if res.StatusCode == http.StatusUnauthorized {
				return nil
			}
			err = fmt.Errorf("status %d", res.StatusCode)
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("the registry did not come up: %w", last)
}

// EnableSelfRegistry runs a registry at registry.<root> with TLS and a password.
func (c *Core) EnableSelfRegistry(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.settings()
	if err != nil {
		return err
	}
	if !s.DashboardSSL {
		return Invalid("enable HTTPS on the dashboard first")
	}
	if s.ACMEStaging {
		return Invalid("Docker does not trust staging certificates; switch to real certificates first")
	}
	if r, err := c.selfRegistry(); err != nil {
		return err
	} else if r != nil {
		return Conflict("the self-hosted registry is already enabled")
	}
	host := "registry." + s.RootDomain
	if err := c.issueCert(ctx, host); err != nil {
		return err
	}
	password := secure.Token(24)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	dir := c.Cfg.Data("registry")
	if err := os.MkdirAll(dir+"/storage", 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dir+"/htpasswd", []byte("sraakdock:"+string(hash)+"\n"), 0o644); err != nil {
		return err
	}
	if err := c.applyRegistry(ctx, nil); err != nil {
		return err
	}
	r := &model.Registry{ID: secure.Token(8), Domain: c.registryAddress(host),
		User: "sraakdock", PasswordEnc: c.Box.Seal(password), SelfHosted: true}
	if err := c.Store.PutRegistry(r); err != nil {
		return err
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error {
		s.RegistryS3 = nil
		if s.DefaultRegistry == "" {
			s.DefaultRegistry = r.ID
		}
		return nil
	}); err != nil {
		return err
	}
	if err := c.ReloadProxy(ctx); err != nil {
		return err
	}
	return c.writeDockerAuth()
}

// ensureRegistry brings an enabled registry up to date at startup, moving one
// that still uses its own port behind the proxy.
func (c *Core) ensureRegistry(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.selfRegistry()
	if err != nil || r == nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	if err := c.applyRegistry(ctx, s.RegistryS3); err != nil {
		return err
	}
	host := hostOnly(r.Domain)
	if address := c.registryAddress(host); r.Domain != address {
		r.Domain = address
		if err := c.Store.PutRegistry(r); err != nil {
			return err
		}
		if err := c.writeDockerAuth(); err != nil {
			return err
		}
		if err := c.ReloadProxy(ctx); err != nil {
			return err
		}
	}
	// The same images, under their new name.
	old := host + ":" + strconv.Itoa(legacyRegistryPort) + "/"
	if err := c.Store.RenameImagePrefix(old, r.Domain+"/"); err != nil {
		return err
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	for _, a := range apps {
		svc, err := c.Docker.Service(ctx, config.AppPrefix+a.Name)
		if err != nil {
			return err
		}
		if svc == nil || !strings.HasPrefix(svc.Spec.TaskTemplate.ContainerSpec.Image, old) {
			continue
		}
		if err := waitRegistry(ctx, r.Domain); err != nil {
			return err
		}
		if err := c.applyService(ctx, a); err != nil {
			return fmt.Errorf("moving %s to the new registry address: %w", a.Name, err)
		}
	}
	return nil
}

// RegistryStorage is where the built-in registry keeps images. The secret key
// is accepted but never returned.
type RegistryStorage struct {
	Type      string `json:"type"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Endpoint  string `json:"endpoint"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey,omitempty"`
	Folder    string `json:"folder"`
	PathStyle bool   `json:"pathStyle"`
}

func (c *Core) RegistryStorage() (*RegistryStorage, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	if s3 := s.RegistryS3; s3 != nil {
		return &RegistryStorage{Type: "s3", Bucket: s3.Bucket, Region: s3.Region, Endpoint: s3.Endpoint,
			AccessKey: s3.AccessKey, Folder: s3.Folder, PathStyle: s3.PathStyle}, nil
	}
	return &RegistryStorage{Type: "local"}, nil
}

// s3Storage validates a request; an empty secret keeps the saved one while the
// endpoint and access key are unchanged.
func (c *Core) s3Storage(q RegistryStorage, saved *model.S3Storage) (*model.S3Storage, error) {
	out := &model.S3Storage{
		Bucket: strings.TrimSpace(q.Bucket), Region: strings.TrimSpace(q.Region),
		Endpoint:  strings.TrimRight(strings.TrimSpace(q.Endpoint), "/"),
		AccessKey: strings.TrimSpace(q.AccessKey), Folder: strings.Trim(strings.TrimSpace(q.Folder), "/"),
		PathStyle: q.PathStyle,
	}
	if out.Region == "" {
		out.Region = "us-east-1"
	}
	for _, v := range []string{out.Bucket, out.Region, out.Endpoint, out.AccessKey, out.Folder, q.SecretKey} {
		if strings.ContainsAny(v, " \r\n") {
			return nil, Invalid("S3 settings cannot contain spaces")
		}
	}
	if out.Bucket == "" || out.AccessKey == "" {
		return nil, Invalid("S3 storage needs a bucket and an access key")
	}
	if out.Endpoint != "" {
		u, err := url.Parse(out.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, Invalid("the endpoint must look like https://host or http://host:port")
		}
	}
	switch {
	case q.SecretKey != "":
		out.SecretKeyEnc = c.Box.Seal(q.SecretKey)
	case saved != nil && saved.Endpoint == out.Endpoint && saved.AccessKey == out.AccessKey:
		out.SecretKeyEnc = saved.SecretKeyEnc
	default:
		return nil, Invalid("enter the secret key")
	}
	return out, nil
}

// SetRegistryStorage moves the built-in registry to local disk or to S3. Images
// that builds refer to are copied over; if the new storage does not accept
// them, the registry stays where it was.
func (c *Core) SetRegistryStorage(ctx context.Context, q RegistryStorage) error {
	// Nothing may be pushed while images are being copied.
	if !c.registryMu.TryLock() {
		return Conflict("a build or another storage change is running; try again when it finishes")
	}
	defer c.registryMu.Unlock()
	// Closing the browser must not leave the copy half done.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()

	r, err := c.selfRegistry()
	if err != nil {
		return err
	}
	if r == nil {
		return Invalid("enable the self-hosted registry first")
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	var next *model.S3Storage
	switch q.Type {
	case "local":
	case "s3":
		if next, err = c.s3Storage(q, s.RegistryS3); err != nil {
			return err
		}
	default:
		return Invalid("storage type must be local or s3")
	}

	images, err := c.Store.ImagesWithPrefix(r.Domain + "/")
	if err != nil {
		return err
	}
	var present []string
	for _, image := range images {
		if _, err := c.Docker.Output(ctx, "pull", image); err != nil {
			c.Log.Warn("image is not in the registry, not copying it", "image", image, "error", err)
			continue
		}
		present = append(present, image)
	}

	copyAll := func() error {
		if err := c.applyRegistry(ctx, next); err != nil {
			return err
		}
		if err := waitRegistry(ctx, r.Domain); err != nil {
			return err
		}
		// A write even when there is nothing to copy, to prove it works.
		probe := r.Domain + "/sraakdock-probe:latest"
		if _, err := c.Docker.Output(ctx, "pull", c.Cfg.NginxImage); err != nil {
			return err
		}
		if _, err := c.Docker.Output(ctx, "tag", c.Cfg.NginxImage, probe); err != nil {
			return err
		}
		for _, image := range append([]string{probe}, present...) {
			if out, err := c.Docker.Output(ctx, "push", image); err != nil {
				return fmt.Errorf("pushing %s: %s", image, lastLine(out))
			}
		}
		return nil
	}
	if err := copyAll(); err != nil {
		back := c.applyRegistry(ctx, s.RegistryS3)
		if back == nil {
			back = waitRegistry(ctx, r.Domain)
		}
		if back != nil {
			err = errors.Join(err, back)
		}
		return Invalid("the storage was not changed: %v", err)
	}
	return c.Store.UpdateSettings(func(s *model.Settings) error { s.RegistryS3 = next; return nil })
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
