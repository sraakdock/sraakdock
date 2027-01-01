package core

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
	"gopkg.in/yaml.v3"
)

var (
	appNameRe    = regexp.MustCompile(`^[a-z](-?[a-z0-9])*$`)
	envKeyRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	volumeNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	reservedApps = []string{"sraakdock", "registry", "dock"}
)

func validAppName(name string) error {
	if len(name) > 50 || !appNameRe.MatchString(name) || slices.Contains(reservedApps, name) {
		return Invalid("app name must be lower case letters, digits and single hyphens, start with a letter, be at most 50 characters and not be reserved")
	}
	return nil
}

func (c *Core) App(name string) (*model.App, error) {
	a, err := c.Store.App(name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, NotFound("app %s does not exist", name)
	}
	return a, err
}

func (c *Core) checkProject(id string) error {
	if id == "" {
		return nil
	}
	projects, err := c.Store.Projects()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(projects, func(p *model.Project) bool { return p.ID == id }) {
		return Invalid("project does not exist")
	}
	return nil
}

// CreateApp registers an app and starts a placeholder service for it.
func (c *Core) CreateApp(ctx context.Context, name, projectID string) (*model.App, error) {
	if err := validAppName(name); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.Store.App(name); err == nil {
		return nil, Conflict("app %s already exists", name)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err := c.checkProject(projectID); err != nil {
		return nil, err
	}
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	if d := DefaultDomain(s, name); d != "" {
		if err := c.domainFree(s, d); err != nil {
			return nil, err
		}
	}
	a := &model.App{
		Name: name, ProjectID: projectID, InstanceCount: 1,
		ContainerHTTPPort: 80, Websocket: true, RedirectCode: 302, CreatedAt: time.Now().UTC(),
		Tags: []string{}, EnvVars: []model.KeyValue{}, Volumes: []model.Volume{}, Ports: []model.Port{}, Domains: []model.Domain{},
	}
	if err := c.Store.PutApp(a); err != nil {
		return nil, err
	}
	if err := c.applyService(ctx, a); err != nil {
		c.Store.DeleteApp(name)
		return nil, err
	}
	return a, c.ReloadProxy(ctx)
}

// AppUpdate is the editable configuration of an app.
type AppUpdate struct {
	ProjectID         string               `json:"projectId"`
	Description       string               `json:"description"`
	Tags              []string             `json:"tags"`
	InstanceCount     uint64               `json:"instanceCount"`
	NotExposed        bool                 `json:"notExposed"`
	ContainerHTTPPort uint32               `json:"containerHttpPort"`
	Websocket         bool                 `json:"websocket"`
	NodeID            string               `json:"nodeId"`
	EnvVars           []model.KeyValue     `json:"envVars"`
	EnvInBuild        bool                 `json:"envInBuild"`
	Volumes           []model.Volume       `json:"volumes"`
	Ports             []model.Port         `json:"ports"`
	DynamicDomains    model.DynamicDomains `json:"dynamicDomains"`
	RedirectDomain    string               `json:"redirectDomain"`
	RedirectCode      int                  `json:"redirectCode"`
	CORS              *model.CORS          `json:"cors"`
	NginxTemplate     string               `json:"nginxTemplate"`
	ServiceOverride   string               `json:"serviceOverride"`
	BasicAuth         *struct {
		User     string `json:"user"`
		Password string `json:"password"` // empty keeps the current password
	} `json:"basicAuth"`
	Git *struct {
		Repo     string `json:"repo"`
		Branch   string `json:"branch"`
		User     string `json:"user"`
		Password string `json:"password"` // empty keeps the current secret
		SSHKey   string `json:"sshKey"`
		GitHub   bool   `json:"github"`
	} `json:"git"`
}

func (u *AppUpdate) validate(a *model.App, s model.Settings) error {
	if u.ContainerHTTPPort == 0 || u.ContainerHTTPPort > 65535 {
		return Invalid("container HTTP port must be between 1 and 65535")
	}
	if u.InstanceCount > 100 {
		return Invalid("instance count is too large")
	}
	if len(u.Volumes) > 0 && u.InstanceCount > 1 {
		return Invalid("an app with volumes can run only one instance")
	}
	for _, e := range u.EnvVars {
		if !envKeyRe.MatchString(e.Key) {
			return Invalid("invalid environment variable name %q", e.Key)
		}
	}
	for _, v := range u.Volumes {
		if !strings.HasPrefix(v.ContainerPath, "/") {
			return Invalid("container path %q must be absolute", v.ContainerPath)
		}
		switch {
		case (v.VolumeName == "") == (v.HostPath == ""):
			return Invalid("a volume needs either a name or a host path")
		case v.VolumeName != "" && !volumeNameRe.MatchString(v.VolumeName):
			return Invalid("invalid volume name %q", v.VolumeName)
		case v.HostPath != "" && !strings.HasPrefix(v.HostPath, "/"):
			return Invalid("host path %q must be absolute", v.HostPath)
		}
	}
	for _, p := range u.Ports {
		if p.ContainerPort == 0 || p.ContainerPort > 65535 || p.HostPort == 0 || p.HostPort > 65535 {
			return Invalid("ports must be between 1 and 65535")
		}
		if !slices.Contains([]string{"", "tcp", "udp"}, p.Protocol) || !slices.Contains([]string{"", "ingress", "host"}, p.PublishMode) {
			return Invalid("invalid port protocol or publish mode")
		}
	}
	if u.DynamicDomains.Enabled {
		if err := validDomainPath(u.DynamicDomains.Path); err != nil {
			return err
		}
		if _, err := parseInterval(u.DynamicDomains.Interval); err != nil {
			return err
		}
	}
	if u.RedirectDomain != "" {
		ok := u.RedirectDomain == DefaultDomain(s, a.Name) ||
			slices.ContainsFunc(a.Domains, func(d model.Domain) bool { return d.Domain == u.RedirectDomain })
		if !ok {
			return Invalid("redirect domain must be one of the app's domains")
		}
	}
	if u.RedirectCode != 301 && u.RedirectCode != 302 {
		return Invalid("redirect code must be 301 or 302")
	}
	if u.BasicAuth != nil && u.BasicAuth.User != "" {
		if strings.ContainsAny(u.BasicAuth.User, ":\n\r") {
			return Invalid("basic auth user name cannot contain ':'")
		}
		if len(u.BasicAuth.Password) > secure.MaxPassword {
			return Invalid("basic auth password is too long")
		}
		if u.BasicAuth.Password == "" && a.BasicAuth == nil {
			return Invalid("basic auth needs a password")
		}
	}
	if u.ServiceOverride != "" {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(u.ServiceOverride), &m); err != nil {
			return Invalid("service override is not a YAML mapping: %v", err)
		}
	}
	if u.Git != nil && u.Git.Repo != "" {
		if err := validRepo(u.Git.Repo, u.Git.Branch); err != nil {
			return err
		}
	}
	return nil
}

// UpdateApp saves new configuration and applies it. On failure the old one stays.
func (c *Core) UpdateApp(ctx context.Context, name string, u AppUpdate) (*model.App, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(name)
	if err != nil {
		return nil, err
	}
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	if err := u.validate(a, s); err != nil {
		return nil, err
	}
	if err := c.checkProject(u.ProjectID); err != nil {
		return nil, err
	}
	env, err := c.sealEnv(a.EnvVars, u.EnvVars)
	if err != nil {
		return nil, err
	}
	old := *a
	a.ProjectID, a.Description, a.Tags = u.ProjectID, u.Description, nonNil(u.Tags)
	a.InstanceCount, a.NotExposed, a.ContainerHTTPPort = u.InstanceCount, u.NotExposed, u.ContainerHTTPPort
	a.Websocket, a.NodeID = u.Websocket, u.NodeID
	a.EnvVars, a.Volumes, a.Ports = env, nonNil(u.Volumes), nonNil(u.Ports)
	a.EnvInBuild = u.EnvInBuild
	a.RedirectDomain, a.RedirectCode = u.RedirectDomain, u.RedirectCode
	cors, err := cleanCORS(u.CORS)
	if err != nil {
		return nil, err
	}
	a.CORS = cors
	a.DynamicDomains = u.DynamicDomains
	if !a.DynamicDomains.Enabled {
		a.Domains = slices.DeleteFunc(slices.Clone(a.Domains), func(d model.Domain) bool { return d.Dynamic })
		dropRedirect(s, a)
	}
	a.NginxTemplate, a.ServiceOverride = u.NginxTemplate, u.ServiceOverride
	// A volume lives on one server, so the app has to stay there.
	if len(a.Volumes) > 0 && a.NodeID == "" {
		a.NodeID = c.NodeID
	}

	switch {
	case u.BasicAuth == nil || u.BasicAuth.User == "":
		a.BasicAuth = nil
	case u.BasicAuth.Password != "":
		hash, err := secure.HashPassword(u.BasicAuth.Password)
		if err != nil {
			return nil, err
		}
		a.BasicAuth = &model.BasicAuth{User: u.BasicAuth.User, PasswordHash: hash}
	default:
		a.BasicAuth = &model.BasicAuth{User: u.BasicAuth.User, PasswordHash: old.BasicAuth.PasswordHash}
	}

	if u.Git == nil || u.Git.Repo == "" {
		a.Git = nil
	} else {
		g := &model.GitRepo{Repo: u.Git.Repo, Branch: u.Git.Branch, User: u.Git.User, WebhookToken: secure.Token(24)}
		if old.Git != nil {
			g.WebhookToken = old.Git.WebhookToken
		}
		// Saved secrets are reused only for the same repository, so editing the
		// URL cannot send them to another server.
		if u.Git.GitHub {
			// Credentials come from the GitHub app, only ever for github.com.
			if _, ok := githubRepo(g.Repo); !ok {
				return nil, Invalid("not a GitHub repository URL")
			}
			if s.GitHub == nil {
				return nil, Invalid("GitHub is not connected")
			}
			g.GitHub, g.User = true, ""
		} else if old.Git != nil && !old.Git.GitHub && old.Git.Repo == g.Repo && u.Git.Password == "" && u.Git.SSHKey == "" {
			g.PasswordEnc, g.SSHKeyEnc = old.Git.PasswordEnc, old.Git.SSHKeyEnc
		} else {
			key := strings.TrimSpace(strings.ReplaceAll(u.Git.SSHKey, "\r\n", "\n"))
			if key != "" {
				key += "\n"
			}
			g.PasswordEnc, g.SSHKeyEnc = c.Box.Seal(u.Git.Password), c.Box.Seal(key)
		}
		a.Git = g
	}

	if err := c.commitApp(ctx, a, &old); err != nil {
		return nil, err
	}
	return a, nil
}

// commitApp stores and applies an app, restoring old if either step fails.
func (c *Core) commitApp(ctx context.Context, a, old *model.App) error {
	restore := func(cause error) error {
		if err := c.Store.PutApp(old); err != nil {
			return errors.Join(cause, err)
		}
		if err := c.applyService(ctx, old); err != nil {
			c.Log.Error("restoring service", "app", old.Name, "error", err)
		}
		if err := c.ReloadProxy(ctx); err != nil {
			c.Log.Error("restoring proxy", "error", err)
		}
		return Invalid("%v", cause)
	}
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	if err := c.syncProxy(ctx); err != nil {
		return restore(err)
	}
	if err := c.applyService(ctx, a); err != nil {
		return restore(err)
	}
	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// image returns the deployed image and its git hash, or the placeholder.
func (c *Core) image(a *model.App) (string, string, error) {
	if a.DeployedVersion == 0 {
		return c.Cfg.NginxImage, "", nil
	}
	b, err := c.Store.BuildByVersion(a.Name, a.DeployedVersion)
	if err != nil {
		return "", "", err
	}
	return b.Image, b.GitHash, nil
}

// ServiceSpec describes the swarm service of an app.
func (c *Core) ServiceSpec(a *model.App, image, gitHash string) (swarm.ServiceSpec, error) {
	cs := &swarm.ContainerSpec{Image: image, Labels: map[string]string{config.LabelApp: a.Name}}
	if a.DeployedVersion == 0 {
		cs.Command = []string{"/bin/sh", "-c", `echo '<h1>Waiting for the first deployment</h1>' > /usr/share/nginx/html/index.html; exec nginx -g 'daemon off;'`}
	} else {
		cs.Args = a.Command
	}
	env, err := c.envList(a)
	if err != nil {
		return swarm.ServiceSpec{}, err
	}
	cs.Env = env
	if gitHash != "" {
		cs.Env = append(cs.Env, config.GitShaEnv+"="+gitHash)
	}
	for _, v := range a.Volumes {
		m := mount.Mount{Target: v.ContainerPath, ReadOnly: v.ReadOnly}
		if v.HostPath != "" {
			m.Type, m.Source = mount.TypeBind, v.HostPath
		} else {
			m.Type, m.Source = mount.TypeVolume, config.VolumePrefix+v.VolumeName
		}
		cs.Mounts = append(cs.Mounts, m)
	}
	order := swarm.UpdateOrderStartFirst
	var ports []swarm.PortConfig
	for _, p := range a.Ports {
		pc := swarm.PortConfig{Protocol: network.TCP, TargetPort: p.ContainerPort, PublishedPort: p.HostPort, PublishMode: swarm.PortConfigPublishModeIngress}
		if p.Protocol == "udp" {
			pc.Protocol = network.UDP
		}
		if p.PublishMode == "host" {
			pc.PublishMode, order = swarm.PortConfigPublishModeHost, swarm.UpdateOrderStopFirst
		}
		ports = append(ports, pc)
	}
	// Two copies must not use the same data during an update.
	if len(a.Volumes) > 0 {
		order = swarm.UpdateOrderStopFirst
	}
	spec := swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: config.AppPrefix + a.Name, Labels: map[string]string{config.LabelApp: a.Name}},
		Mode:        replicas(a.InstanceCount),
		TaskTemplate: swarm.TaskSpec{
			ContainerSpec: cs,
			Networks:      []swarm.NetworkAttachmentConfig{{Target: config.NetworkName}},
			Placement:     &swarm.Placement{},
			LogDriver:     &swarm.Driver{Name: "json-file", Options: map[string]string{"max-size": "20m", "max-file": "3"}},
		},
		UpdateConfig: &swarm.UpdateConfig{Order: order},
		EndpointSpec: &swarm.EndpointSpec{Ports: ports},
	}
	node := a.NodeID
	// An image that was never pushed exists only on this server.
	if node == "" && strings.HasPrefix(image, localImagePrefix) {
		node = c.NodeID
	}
	if node != "" {
		spec.TaskTemplate.Placement.Constraints = []string{"node.id == " + node}
	}
	return mergeOverride(spec, a.ServiceOverride)
}

// mergeOverride deep merges a YAML mapping, using Docker's field names, into spec.
func mergeOverride(spec swarm.ServiceSpec, override string) (swarm.ServiceSpec, error) {
	if strings.TrimSpace(override) == "" {
		return spec, nil
	}
	var patch map[string]any
	if err := yaml.Unmarshal([]byte(override), &patch); err != nil {
		return spec, Invalid("service override: %v", err)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return spec, err
	}
	var base map[string]any
	if err := json.Unmarshal(raw, &base); err != nil {
		return spec, err
	}
	merge(base, patch)
	if raw, err = json.Marshal(base); err != nil {
		return spec, Invalid("service override: %v", err)
	}
	var out swarm.ServiceSpec
	if err := json.Unmarshal(raw, &out); err != nil {
		return spec, Invalid("service override: %v", err)
	}
	out.Name = spec.Name // the name identifies the app and cannot change
	return out, nil
}

// merge replaces scalars and lists, and merges mappings. Keys match case-insensitively.
func merge(dst, src map[string]any) {
	for k, v := range src {
		for existing := range dst {
			if strings.EqualFold(existing, k) {
				k = existing
				break
			}
		}
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				merge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}

func (c *Core) applyService(ctx context.Context, a *model.App) error {
	image, hash, err := c.image(a)
	if err != nil {
		return err
	}
	spec, err := c.ServiceSpec(a, image, hash)
	if err != nil {
		return err
	}
	auth, err := c.authFor(image)
	if err != nil {
		return err
	}
	return c.Docker.Apply(ctx, spec, auth)
}

// RenameApp keeps the app's history and volumes; its subdomain changes.
func (c *Core) RenameApp(ctx context.Context, name, newName string) error {
	if err := validAppName(newName); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(name)
	if err != nil {
		return err
	}
	if _, err := c.Store.App(newName); err == nil {
		return Conflict("app %s already exists", newName)
	}
	if err := c.notBuilding(name); err != nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	if d := DefaultDomain(s, newName); d != "" {
		if err := c.domainFree(s, d); err != nil {
			return err
		}
	}
	if a.RedirectDomain == DefaultDomain(s, name) {
		a.RedirectDomain = DefaultDomain(s, newName)
	}
	a.Name, a.SubdomainSSL = newName, false
	if err := c.Docker.Remove(ctx, config.AppPrefix+name); err != nil {
		return err
	}
	if err := c.Store.RenameApp(name, a); err != nil {
		return err
	}
	if err := c.applyService(ctx, a); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// DeleteApps removes apps and, on request, the volumes no other app uses.
func (c *Core) DeleteApps(ctx context.Context, names []string, withVolumes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	volumes := map[string]bool{}
	for _, name := range names {
		a, err := c.App(name)
		if err != nil {
			return err
		}
		if err := c.notBuilding(name); err != nil {
			return err
		}
		for _, v := range a.Volumes {
			if v.VolumeName != "" {
				volumes[config.VolumePrefix+v.VolumeName] = true
			}
		}
	}
	for _, name := range names {
		if err := c.Docker.Remove(ctx, config.AppPrefix+name); err != nil {
			return err
		}
		if err := c.Store.DeleteApp(name); err != nil {
			return err
		}
	}
	if err := c.ReloadProxy(ctx); err != nil {
		return err
	}
	if !withVolumes {
		return nil
	}
	rest, err := c.Store.Apps()
	if err != nil {
		return err
	}
	for _, a := range rest {
		for _, v := range a.Volumes {
			delete(volumes, config.VolumePrefix+v.VolumeName)
		}
	}
	c.removeVolumes(slices.Collect(maps.Keys(volumes))...)
	return nil
}

// removeVolumes deletes volumes in the background, as containers take a few
// seconds to release them.
func (c *Core) removeVolumes(names ...string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, v := range names {
			for {
				_, err := c.Docker.API.VolumeRemove(ctx, v, client.VolumeRemoveOptions{})
				if err == nil || ctx.Err() != nil || strings.Contains(err.Error(), "no such volume") {
					break
				}
				time.Sleep(3 * time.Second)
			}
		}
	}()
}

// AddDomain attaches a custom domain that already points to this server.
func (c *Core) AddDomain(ctx context.Context, app, domain string) error {
	domain, err := cleanDomain(domain)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	if err := c.domainFree(s, domain); err != nil {
		return err
	}
	if err := c.verifyDomain(ctx, domain); err != nil {
		return err
	}
	a.Domains = append(a.Domains, model.Domain{Domain: domain})
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

func (c *Core) RemoveDomain(ctx context.Context, app, domain string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(a.Domains, func(d model.Domain) bool { return d.Domain == domain && d.Dynamic }) {
		return Invalid("%s comes from the app's own list; remove it there", domain)
	}
	a.Domains = slices.DeleteFunc(a.Domains, func(d model.Domain) bool { return d.Domain == domain })
	if a.RedirectDomain == domain {
		a.RedirectDomain = ""
	}
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// EnableAppSSL issues a certificate for the app's subdomain or a custom domain.
func (c *Core) EnableAppSSL(ctx context.Context, app, domain string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	var mark func()
	if d := DefaultDomain(s, app); domain == "" || domain == d {
		if d == "" {
			return Invalid("set the root domain first")
		}
		domain, mark = d, func() { a.SubdomainSSL = true }
	} else {
		i := slices.IndexFunc(a.Domains, func(x model.Domain) bool { return x.Domain == domain })
		if i < 0 {
			return NotFound("the app has no domain %s", domain)
		}
		mark = func() { a.Domains[i].SSL = true }
	}
	if err := c.issueCert(ctx, domain); err != nil {
		return err
	}
	mark()
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// SetDeployToken enables (with a fresh token) or disables token deploys.
func (c *Core) SetDeployToken(app string, on bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return "", err
	}
	a.DeployToken = ""
	if on {
		a.DeployToken = secure.Token(32)
	}
	return a.DeployToken, c.Store.PutApp(a)
}

type Task struct {
	ID      string    `json:"id"`
	NodeID  string    `json:"nodeId"`
	State   string    `json:"state"`
	Desired string    `json:"desiredState"`
	Message string    `json:"message"`
	Error   string    `json:"error"`
	Time    time.Time `json:"time"`
}

type Runtime struct {
	Running uint64 `json:"running"`
	Desired uint64 `json:"desired"`
	Tasks   []Task `json:"tasks"`
}

// Runtime reports instance counts and recent task history.
func (c *Core) Runtime(ctx context.Context, app string) (*Runtime, error) {
	a, err := c.App(app)
	if err != nil {
		return nil, err
	}
	return c.serviceRuntime(ctx, config.AppPrefix+app, a.InstanceCount)
}

// serviceRuntime reports the instances of a service and their recent history.
func (c *Core) serviceRuntime(ctx context.Context, service string, desired uint64) (*Runtime, error) {
	r := &Runtime{Desired: desired, Tasks: []Task{}}
	res, err := c.Docker.API.TaskList(ctx, client.TaskListOptions{Filters: client.Filters{}.Add("service", service)})
	if err != nil {
		return nil, err
	}
	for _, t := range res.Items {
		if t.Status.State == swarm.TaskStateRunning && t.DesiredState == swarm.TaskStateRunning {
			r.Running++
		}
		r.Tasks = append(r.Tasks, Task{t.ID, t.NodeID, string(t.Status.State), string(t.DesiredState), t.Status.Message, t.Status.Err, t.Status.Timestamp})
	}
	slices.SortFunc(r.Tasks, func(a, b Task) int { return b.Time.Compare(a.Time) })
	r.Tasks = r.Tasks[:min(len(r.Tasks), 20)]
	return r, nil
}

func (c *Core) AppLogs(ctx context.Context, app, instance string) (*docker.ServiceOutput, error) {
	if _, err := c.App(app); err != nil {
		return nil, err
	}
	return c.serviceLogs(ctx, config.AppPrefix+app, instance)
}

func (c *Core) serviceLogs(ctx context.Context, service, instance string) (*docker.ServiceOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return c.Docker.Logs(ctx, service, instance, c.Cfg.LogLines)
}

// SaveProject creates (empty ID) or updates a project.
func (c *Core) SaveProject(p model.Project) (*model.Project, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 60 {
		return nil, Invalid("project name must be 1 to 60 characters")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.Store.Projects()
	if err != nil {
		return nil, err
	}
	byID := map[string]*model.Project{}
	for _, x := range all {
		byID[x.ID] = x
		if x.ID != p.ID && x.ParentID == p.ParentID && strings.EqualFold(x.Name, p.Name) {
			return nil, Conflict("a project with this name already exists here")
		}
	}
	if p.ID == "" {
		p.ID = secure.Token(8)
	} else if byID[p.ID] == nil {
		return nil, NotFound("project does not exist")
	}
	for id := p.ParentID; id != ""; id = byID[id].ParentID {
		if id == p.ID || byID[id] == nil {
			return nil, Invalid("invalid parent project")
		}
	}
	return &p, c.Store.PutProject(&p)
}

// DeleteProject removes an empty project.
func (c *Core) DeleteProject(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	projects, err := c.Store.Projects()
	if err != nil {
		return err
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(projects, func(p *model.Project) bool { return p.ParentID == id }) ||
		slices.ContainsFunc(apps, func(a *model.App) bool { return a.ProjectID == id }) {
		return Conflict("move or delete the apps and projects inside it first")
	}
	return c.Store.DeleteProject(id)
}
