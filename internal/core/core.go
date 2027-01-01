// Package core implements sraakdock's operations.
package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/moby/moby/client"
	"github.com/robfig/cron/v3"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

// Error is a problem with the caller's request, safe to show to them.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func Invalid(format string, a ...any) error  { return &Error{400, fmt.Sprintf(format, a...)} }
func NotFound(format string, a ...any) error { return &Error{404, fmt.Sprintf(format, a...)} }
func Conflict(format string, a ...any) error { return &Error{409, fmt.Sprintf(format, a...)} }

type Core struct {
	Cfg     *config.Config
	Store   *store.Store
	Docker  *docker.Docker
	Box     *secure.Box
	Log     *slog.Logger
	NodeID  string
	monitor monitor
	// registryMu keeps builds from pushing while registry images are copied.
	registryMu sync.Mutex

	// GitHubAPI replaces the GitHub API address in tests.
	GitHubAPI        string
	githubMu         sync.Mutex
	githubState      string
	githubStateUntil time.Time

	importMu  sync.Mutex
	imports   map[string]*ImportStatus
	importing bool

	// mu guards every change to apps, projects, registries and domains.
	// It is held only for the change itself, never for a build.
	mu      sync.Mutex
	proxyMu sync.Mutex
	certMu  sync.Mutex
	dbMu    sync.Mutex
	wake    chan struct{}
	cron    *cron.Cron

	dynamic dynamicState
	// Replaced in tests.
	appBase        func(*model.App) string
	proxyOverride  func() error
	verifyOverride func(context.Context, string) error
	issueOverride  func(context.Context, string) error
}

func New(cfg *config.Config, st *store.Store, d *docker.Docker, box *secure.Box, log *slog.Logger) *Core {
	return &Core{Cfg: cfg, Store: st, Docker: d, Box: box, Log: log, wake: make(chan struct{}, 1)}
}

// Start brings up the infrastructure services and the background workers.
func (c *Core) Start(ctx context.Context) error {
	info, err := c.Docker.API.Info(ctx, client.InfoOptions{})
	if err != nil {
		return err
	}
	if !info.Info.Swarm.ControlAvailable {
		return errors.New("this node is not a swarm manager")
	}
	c.NodeID = info.Info.Swarm.NodeID

	for _, dir := range []string{
		c.Cfg.Data("nginx", "conf.d"), c.Cfg.Data("nginx", "auth"), c.Cfg.Data("webroot", ".well-known"),
		c.Cfg.Data("letsencrypt"), c.Cfg.Data("letsencrypt-lib"), c.Cfg.Data("docker-config"),
		c.Cfg.Data("uploads"), c.Cfg.Temp(),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.Chmod(c.Cfg.Data("docker-config"), 0o700); err != nil {
		return err
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error {
		if s.InstanceID == "" {
			s.InstanceID = secure.Token(16)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := c.writeStaticPages(); err != nil {
		return err
	}
	if err := c.writeDockerAuth(); err != nil {
		return err
	}
	// Once the dashboard has HTTPS, its plain HTTP port must not stay open.
	// This also restarts sraakdock, if setup was interrupted before doing so.
	if s, err := c.settings(); err != nil {
		return err
	} else if s.DashboardSSL {
		if err := c.closeSetupPort(ctx); err != nil {
			c.Log.Error("closing the setup port", "error", err)
		}
	}
	if err := c.ensureInfrastructure(ctx); err != nil {
		return err
	}
	if err := c.ReloadProxy(ctx); err != nil {
		c.Log.Error("loading nginx config", "error", err)
	}
	if err := c.ensureRegistry(ctx); err != nil {
		c.Log.Error("updating the self-hosted registry", "error", err)
	}
	if err := c.Store.FailInterrupted(); err != nil {
		return err
	}
	if err := c.ensureAgent(ctx); err != nil {
		// Only the usage charts depend on it.
		c.Log.Error("starting the metrics collector", "error", err)
	}
	go c.collectMetrics(ctx)
	go c.buildWorker(ctx)
	go c.runDynamic(ctx)
	go c.every(ctx, 12*time.Hour, "certificate renewal", c.RenewCerts)
	c.scheduleCleanup()
	return nil
}

func (c *Core) every(ctx context.Context, d time.Duration, what string, fn func(context.Context) error) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := fn(ctx); err != nil {
				c.Log.Error(what, "error", err)
			}
		}
	}
}

func (c *Core) settings() (model.Settings, error) { return c.Store.Settings() }
