package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

// authFor returns the swarm registry credentials matching an image, if any.
func (c *Core) authFor(image string) (string, error) {
	regs, err := c.Store.Registries()
	if err != nil {
		return "", err
	}
	host, _, found := strings.Cut(image, "/")
	if !found || !strings.ContainsAny(host, ".:") && host != "localhost" {
		host = "docker.io"
	}
	for _, r := range regs {
		if r.Domain != host {
			continue
		}
		pw, err := c.Box.Open(r.PasswordEnc)
		if err != nil {
			return "", err
		}
		return docker.Auth(r.User, pw, r.Domain), nil
	}
	return "", nil
}

// writeDockerAuth gives the docker CLI the logins of all registries.
func (c *Core) writeDockerAuth() error {
	regs, err := c.Store.Registries()
	if err != nil {
		return err
	}
	auths := map[string]any{}
	for _, r := range regs {
		pw, err := c.Box.Open(r.PasswordEnc)
		if err != nil {
			return err
		}
		key := r.Domain
		if key == "docker.io" {
			key = "https://index.docker.io/v1/"
		}
		auths[key] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(r.User + ":" + pw))}
	}
	b, err := json.Marshal(map[string]any{"auths": auths})
	if err != nil {
		return err
	}
	return os.WriteFile(c.Cfg.Data("docker-config", "config.json"), b, 0o600)
}

// SaveRegistry creates or updates an external registry. An empty password keeps
// the saved one while the address is unchanged.
func (c *Core) SaveRegistry(id, domain, user, password, prefix string) (*model.Registry, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" || strings.ContainsAny(domain, "/ \n") || user == "" {
		return nil, Invalid("a registry needs a host (without https://) and a user name")
	}
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	c.mu.Lock()
	defer c.mu.Unlock()
	r := &model.Registry{ID: id, Domain: domain, User: user, Prefix: prefix}
	regs, err := c.Store.Registries()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(regs, func(x *model.Registry) bool { return x.ID != id && x.Domain == domain }) {
		return nil, Conflict("this registry is already configured")
	}
	if id == "" {
		if password == "" {
			return nil, Invalid("password is required")
		}
		r.ID = secure.Token(8)
	} else {
		old, err := c.Store.Registry(id)
		if err != nil || old.SelfHosted {
			return nil, NotFound("registry cannot be edited")
		}
		if password == "" && old.Domain != domain {
			return nil, Invalid("enter the password again for a new address")
		}
		r.PasswordEnc = old.PasswordEnc
	}
	if password != "" {
		r.PasswordEnc = c.Box.Seal(password)
	}
	if err := c.Store.PutRegistry(r); err != nil {
		return nil, err
	}
	return r, c.writeDockerAuth()
}

func (c *Core) DeleteRegistry(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.Store.Registry(id)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("registry does not exist")
	}
	if err != nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	if s.DefaultRegistry == id {
		multi, err := c.multiNode(ctx)
		if err != nil {
			return err
		}
		if multi {
			return Conflict("a cluster needs a push registry; choose another one first")
		}
		if err := c.Store.UpdateSettings(func(s *model.Settings) error { s.DefaultRegistry = ""; return nil }); err != nil {
			return err
		}
	}
	if r.SelfHosted {
		if err := c.Docker.Remove(ctx, config.RegistryService); err != nil {
			return err
		}
		if err := c.Store.UpdateSettings(func(s *model.Settings) error { s.RegistryS3 = nil; return nil }); err != nil {
			return err
		}
	}
	if err := c.Store.DeleteRegistry(id); err != nil {
		return err
	}
	if r.SelfHosted {
		if err := c.ReloadProxy(ctx); err != nil {
			return err
		}
	}
	return c.writeDockerAuth()
}

// SetDefaultRegistry chooses where builds are pushed; "" keeps them local.
func (c *Core) SetDefaultRegistry(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" {
		multi, err := c.multiNode(ctx)
		if err != nil {
			return err
		}
		if multi {
			return Conflict("a cluster needs a push registry")
		}
	} else if _, err := c.Store.Registry(id); err != nil {
		return NotFound("registry does not exist")
	}
	return c.Store.UpdateSettings(func(s *model.Settings) error { s.DefaultRegistry = id; return nil })
}

func (c *Core) multiNode(ctx context.Context) (bool, error) {
	nodes, err := c.Docker.API.NodeList(ctx, client.NodeListOptions{})
	if err != nil {
		return false, err
	}
	return len(nodes.Items) > 1, nil
}

// imageTag names a build's image and says whether to push it.
func (c *Core) imageTag(b *model.Build) (string, bool, error) {
	name := localImagePrefix + b.App + ":" + strconv.Itoa(b.Version)
	s, err := c.settings()
	if err != nil {
		return "", false, err
	}
	if s.DefaultRegistry == "" {
		multi, err := c.multiNode(context.Background())
		if err != nil {
			return "", false, err
		}
		if multi {
			return "", false, errors.New("a cluster needs a default push registry")
		}
		return name, false, nil
	}
	r, err := c.Store.Registry(s.DefaultRegistry)
	if err != nil {
		return "", false, err
	}
	parts := []string{r.Domain}
	if r.Prefix != "" {
		parts = append(parts, r.Prefix)
	}
	return strings.Join(append(parts, name), "/"), true, nil
}
