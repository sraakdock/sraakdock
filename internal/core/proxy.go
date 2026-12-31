package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
)

type nginxRunner struct{ c *Core }

func (n nginxRunner) exec(ctx context.Context, args ...string) error {
	conf := n.c.Cfg.Data("nginx", "nginx.conf")
	_, err := n.c.Docker.Exec(ctx, config.NginxService, append([]string{"nginx", "-c", conf}, args...)...)
	return err
}
func (n nginxRunner) Test(ctx context.Context) error   { return n.exec(ctx, "-t") }
func (n nginxRunner) Reload(ctx context.Context) error { return n.exec(ctx, "-s", "reload") }

// ReloadProxy regenerates the nginx configuration from the stored state and
// reloads, which also picks up renewed certificates.
func (c *Core) ReloadProxy(ctx context.Context) error { return c.applyProxy(ctx, true) }

// syncProxy reloads only if the configuration changed. A reload closes open
// HTTP/2 connections, and Safari then fails the dashboard's next request.
func (c *Core) syncProxy(ctx context.Context) error { return c.applyProxy(ctx, false) }

func (c *Core) applyProxy(ctx context.Context, always bool) error {
	c.proxyMu.Lock()
	defer c.proxyMu.Unlock()
	files, err := c.proxyFiles()
	if err != nil {
		return err
	}
	dir := c.Cfg.Data("nginx")
	if !always {
		if same, err := proxy.Unchanged(dir, files); same || err != nil {
			return err
		}
	}
	return proxy.Apply(ctx, dir, files, nginxRunner{c})
}

func certPaths(domain string) (string, string) {
	d := "/etc/letsencrypt/live/" + domain + "/"
	return d + "fullchain.pem", d + "privkey.pem"
}

// DefaultDomain is the app's subdomain of the root domain.
func DefaultDomain(s model.Settings, app string) string {
	if s.RootDomain == "" {
		return ""
	}
	return app + "." + s.RootDomain
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (c *Core) proxyFiles() (map[string]string, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return nil, err
	}
	webroot := c.Cfg.Data("webroot")
	files := map[string]string{}

	files["nginx.conf"], err = proxy.Render(or(s.NginxBase, proxy.BaseTemplate), proxy.Base{ConfDir: c.Cfg.Data("nginx", "conf.d")})
	if err != nil {
		return nil, err
	}
	root := proxy.Root{
		Domain: s.DashboardDomain, Upstream: fmt.Sprintf("%s:%d", config.ControlService, config.ControlPort),
		WebRoot: webroot, SSL: s.DashboardSSL, ForceSSL: s.DashboardSSL,
	}
	root.CertPath, root.KeyPath = certPaths(s.DashboardDomain)
	files["conf.d/00-root.conf"], err = proxy.Render(or(s.NginxRoot, proxy.RootTemplate), root)
	if err != nil {
		return nil, err
	}

	registry, err := c.selfRegistry()
	if err != nil {
		return nil, err
	}
	if registry != nil {
		view := proxy.Registry{Domain: hostOnly(registry.Domain), WebRoot: webroot,
			Upstream: fmt.Sprintf("%s:%d", config.RegistryService, registryInternalPort)}
		view.CertPath, view.KeyPath = certPaths(view.Domain)
		if files["conf.d/01-registry.conf"], err = proxy.Render(proxy.RegistryTemplate, view); err != nil {
			return nil, err
		}
	}

	// Which hostnames nginx can answer for itself, and which wildcards there are.
	var local, wildcards []string
	if root.SSL && root.Domain != "" {
		local = append(local, root.Domain)
	}
	if registry != nil {
		local = append(local, hostOnly(registry.Domain))
	}
	for _, a := range apps {
		if a.NotExposed {
			continue
		}
		view, err := c.appProxy(s, a)
		if err != nil {
			return nil, err
		}
		if len(view.Servers) == 0 {
			continue
		}
		out, err := proxy.Render(or(a.NginxTemplate, proxy.AppTemplate), view)
		if err != nil {
			return nil, fmt.Errorf("app %s: %w", a.Name, err)
		}
		files["conf.d/app-"+a.Name+".conf"] = out
		for _, srv := range view.Servers {
			if srv.Wildcard {
				wildcards = append(wildcards, srv.Domain)
			} else if srv.SSL {
				local = append(local, srv.Domain)
			}
		}
	}
	if len(wildcards) > 0 {
		proxy.FrontTLS(files, fmt.Sprintf("%s:%d", config.ControlService, config.OnDemandPort), wildcards, local)
	}
	return files, nil
}

func (c *Core) appProxy(s model.Settings, a *model.App) (proxy.App, error) {
	view := proxy.App{
		Name: a.Name, Upstream: fmt.Sprintf("%s%s:%d", config.AppPrefix, a.Name, a.ContainerHTTPPort),
		WebRoot: c.Cfg.Data("webroot"), Websocket: a.Websocket, RedirectCode: a.RedirectCode,
	}
	if a.BasicAuth != nil {
		view.AuthFile = c.Cfg.Data("nginx", "auth", a.Name+".htpasswd")
		line := a.BasicAuth.User + ":" + a.BasicAuth.PasswordHash + "\n"
		if err := os.WriteFile(view.AuthFile, []byte(line), 0o644); err != nil {
			return view, err
		}
	}
	domains := a.Domains
	if d := DefaultDomain(s, a.Name); d != "" {
		domains = append([]model.Domain{{Domain: d, SSL: a.SubdomainSSL}}, domains...)
	}
	redirectSSL := false
	for _, d := range domains {
		if d.Domain == a.RedirectDomain {
			redirectSSL = d.SSL
		}
	}
	for _, d := range domains {
		// HTTPS is always used where there is a certificate.
		srv := proxy.Server{Domain: d.Domain, SSL: d.SSL, ForceSSL: d.SSL}
		srv.CertPath, srv.KeyPath = certPaths(d.Domain)
		if strings.HasPrefix(d.Domain, "*.") {
			srv.Wildcard, srv.SSL, srv.ForceSSL = true, false, false
		}
		if a.RedirectDomain != "" && d.Domain != a.RedirectDomain {
			scheme := "$scheme"
			if redirectSSL {
				scheme = "https"
			}
			srv.RedirectTo = scheme + "://" + a.RedirectDomain
		}
		view.Servers = append(view.Servers, srv)
	}
	return view, nil
}

const page = `<!doctype html><meta charset="utf-8"><title>%[1]s</title>
<style>body{font:16px system-ui;display:grid;place-content:center;height:90vh;text-align:center;color:#334}</style>
<h1>%[1]s</h1><p>%[2]s</p>`

func (c *Core) writeStaticPages() error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	pages := map[string]string{
		"default.html":       fmt.Sprintf(page, "Nothing here yet", "No app is configured for this address."),
		"sraakdock-502.html": fmt.Sprintf(page, "502: app unavailable", "If this is your app, check its logs."),
		filepath.Join(".well-known", "sraakdock-id"): strings.TrimSpace(s.InstanceID),
	}
	for name, content := range pages {
		if err := os.WriteFile(c.Cfg.Data("webroot", name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
