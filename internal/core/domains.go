package core

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
)

var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

func cleanDomain(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	if len(d) > 253 || !domainRe.MatchString(d) {
		return "", Invalid("%q is not a valid domain name", d)
	}
	return d, nil
}

// domainFree fails if the domain already belongs to the dashboard, registry or an app.
func (c *Core) domainFree(s model.Settings, domain string) error {
	if domain == s.DashboardDomain || domain == s.RootDomain || (s.RootDomain != "" && domain == "registry."+s.RootDomain) {
		return Conflict("%s is reserved", domain)
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	for _, a := range apps {
		if domain == DefaultDomain(s, a.Name) || slices.ContainsFunc(a.Domains, func(d model.Domain) bool { return d.Domain == domain }) {
			return Conflict("%s is already used by app %s", domain, a.Name)
		}
	}
	return nil
}

// verifyDomain checks that HTTP requests for the domain reach this server.
func (c *Core) verifyDomain(ctx context.Context, domain string) error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	url := "http://" + domain
	if c.Cfg.HTTPPort != 80 {
		url += ":" + strconv.Itoa(c.Cfg.HTTPPort)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url+"/.well-known/sraakdock-id", nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return Invalid("could not reach %s: %v. Check its DNS record", domain, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 100))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(body)) != s.InstanceID {
		return Invalid("%s does not point to this server", domain)
	}
	return nil
}

// issuer returns the certificate's issuer, or "" if there is no certificate.
func (c *Core) issuer(domain string) string {
	b, err := os.ReadFile(c.Cfg.Data("letsencrypt", "live", domain, "fullchain.pem"))
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return cert.Issuer.String()
}

// splitCommand splits a command line honouring single and double quotes.
func splitCommand(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

func (c *Core) certCommand(s model.Settings, domain string) ([]string, error) {
	sub, _, _ := strings.Cut(domain, ".")
	for _, r := range s.CertRules {
		if r.Command == "" || (r.Domain != "*" && r.Domain != domain && !strings.HasSuffix(domain, "."+r.Domain)) {
			continue
		}
		args, err := splitCommand(r.Command)
		if err != nil {
			return nil, Invalid("certbot rule for %s: %v", r.Domain, err)
		}
		for i := range args {
			args[i] = strings.NewReplacer("${domainName}", domain, "${subdomain}", sub).Replace(args[i])
		}
		return args, nil
	}
	args := []string{"certbot", "certonly", "--webroot", "-w", c.Cfg.Data("webroot"), "-d", domain,
		"--cert-name", domain, "--agree-tos", "--non-interactive", "--keep-until-expiring"}
	if s.Email != "" {
		args = append(args, "--email", s.Email)
	} else {
		args = append(args, "--register-unsafely-without-email")
	}
	if s.ACMEStaging {
		args = append(args, "--staging")
	} else if strings.Contains(c.issuer(domain), "STAGING") {
		args = append(args, "--force-renewal")
	}
	return args, nil
}

// issueCert obtains a certificate for a domain that points here.
func (c *Core) issueCert(ctx context.Context, domain string) error {
	if err := c.verifyDomain(ctx, domain); err != nil {
		return err
	}
	s, err := c.settings()
	if err != nil {
		return err
	}
	args, err := c.certCommand(s, domain)
	if err != nil {
		return err
	}
	c.certMu.Lock()
	defer c.certMu.Unlock()
	if err := c.waitExec(ctx, config.CertbotService, "true"); err != nil {
		return err
	}
	out, err := c.Docker.Exec(ctx, config.CertbotService, args...)
	if err != nil {
		return Invalid("certificate request failed: %v", err)
	}
	if c.issuer(domain) == "" {
		return Invalid("certbot finished without creating a certificate for %s: %s", domain, out)
	}
	return nil
}

// RenewCerts renews certificates, removes expired ones that nothing uses, and reloads.
func (c *Core) RenewCerts(ctx context.Context) error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	used := map[string]bool{s.DashboardDomain: true, "registry." + s.RootDomain: true}
	for _, a := range apps {
		if a.SubdomainSSL {
			used[DefaultDomain(s, a.Name)] = true
		}
		for _, d := range a.Domains {
			if d.SSL {
				used[d.Domain] = true
			}
		}
	}
	c.certMu.Lock()
	defer c.certMu.Unlock()
	entries, err := os.ReadDir(c.Cfg.Data("letsencrypt", "live"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || used[e.Name()] || !c.expired(e.Name()) {
			continue
		}
		if _, err := c.Docker.Exec(ctx, config.CertbotService, "certbot", "delete", "--cert-name", e.Name(), "--non-interactive"); err != nil {
			c.Log.Error("deleting orphaned certificate", "domain", e.Name(), "error", err)
		}
	}
	if _, err := c.Docker.Exec(ctx, config.CertbotService, "certbot", "renew", "--non-interactive"); err != nil {
		c.Log.Error("certbot renew", "error", err)
	}
	// The self-hosted registry reads its certificate only at start.
	if c.certExpiresAfterRenewal("registry." + s.RootDomain) {
		if err := c.Docker.Restart(ctx, config.RegistryService); err != nil {
			return err
		}
	}
	return c.ReloadProxy(ctx)
}

func (c *Core) notAfter(domain string) time.Time {
	b, err := os.ReadFile(c.Cfg.Data("letsencrypt", "live", domain, "fullchain.pem"))
	if err != nil {
		return time.Time{}
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return time.Time{}
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}
	}
	return cert.NotAfter
}

func (c *Core) expired(domain string) bool {
	t := c.notAfter(domain)
	return !t.IsZero() && time.Now().After(t.Add(24*time.Hour))
}

// certExpiresAfterRenewal reports whether the certificate file changed recently.
func (c *Core) certExpiresAfterRenewal(domain string) bool {
	fi, err := os.Stat(c.Cfg.Data("letsencrypt", "live", domain, "fullchain.pem"))
	return err == nil && time.Since(fi.ModTime()) < 13*time.Hour
}

// SetRootDomain changes the root and dashboard domains.
func (c *Core) SetRootDomain(ctx context.Context, root, dashboard string, force bool) error {
	root, err := cleanDomain(root)
	if err != nil {
		return err
	}
	if dashboard == "" {
		dashboard = "dock." + root
	}
	if dashboard, err = cleanDomain(dashboard); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.settings()
	if err != nil {
		return err
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return err
	}
	hasSSL := s.DashboardSSL || slices.ContainsFunc(apps, func(a *model.App) bool { return a.SubdomainSSL })
	if hasSSL && !force && (root != s.RootDomain || dashboard != s.DashboardDomain) {
		return Conflict("changing the domain removes HTTPS from the dashboard and app subdomains; confirm with force")
	}
	if !force {
		if err := c.verifyDomain(ctx, dashboard); err != nil {
			return err
		}
	}
	rootChanged := root != s.RootDomain
	dashChanged := dashboard != s.DashboardDomain
	if rootChanged {
		if regs, err := c.Store.Registries(); err != nil {
			return err
		} else if slices.ContainsFunc(regs, func(r *model.Registry) bool { return r.SelfHosted }) {
			return Conflict("disable the self-hosted registry before changing the root domain")
		}
		for _, a := range apps {
			a.SubdomainSSL = false
			if a.RedirectDomain == DefaultDomain(s, a.Name) {
				a.RedirectDomain = ""
			}
			if err := c.Store.PutApp(a); err != nil {
				return err
			}
		}
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error {
		s.RootDomain, s.DashboardDomain = root, dashboard
		if dashChanged {
			s.DashboardSSL, s.ForceSSL = false, false
		}
		return nil
	}); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// EnableDashboardSSL issues the dashboard's certificate and remembers the email.
func (c *Core) EnableDashboardSSL(ctx context.Context, email string) error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	if s.DashboardDomain == "" {
		return Invalid("set the root domain first")
	}
	email = strings.TrimSpace(email)
	if email != "" && (!strings.Contains(email, "@") || strings.ContainsAny(email, " \n") || strings.HasPrefix(email, "-")) {
		return Invalid("invalid email address")
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error { s.Email = email; return nil }); err != nil {
		return err
	}
	if err := c.issueCert(ctx, s.DashboardDomain); err != nil {
		return err
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error { s.DashboardSSL = true; return nil }); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

func (c *Core) SetForceSSL(ctx context.Context, on bool) error {
	if err := c.Store.UpdateSettings(func(s *model.Settings) error {
		if on && !s.DashboardSSL {
			return Invalid("enable HTTPS first")
		}
		s.ForceSSL = on
		return nil
	}); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// SetNginxTemplates replaces the base and root templates; empty means default.
func (c *Core) SetNginxTemplates(ctx context.Context, base, root string) error {
	if base == proxy.BaseTemplate {
		base = ""
	}
	if root == proxy.RootTemplate {
		root = ""
	}
	old, err := c.settings()
	if err != nil {
		return err
	}
	set := func(base, root string) error {
		return c.Store.UpdateSettings(func(s *model.Settings) error { s.NginxBase, s.NginxRoot = base, root; return nil })
	}
	if err := set(base, root); err != nil {
		return err
	}
	if err := c.ReloadProxy(ctx); err != nil {
		if restore := set(old.NginxBase, old.NginxRoot); restore != nil {
			return restore
		}
		return Invalid("%v", err)
	}
	return nil
}

func (c *Core) SetCertConfig(ctx context.Context, rules []model.CertRule, image string) error {
	for _, r := range rules {
		if r.Domain == "" {
			return Invalid("every certbot rule needs a domain (or *)")
		}
		if _, err := splitCommand(r.Command); err != nil {
			return Invalid("certbot rule for %s: %v", r.Domain, err)
		}
	}
	if err := c.Store.UpdateSettings(func(s *model.Settings) error {
		s.CertRules, s.CertbotImage = rules, strings.TrimSpace(image)
		return nil
	}); err != nil {
		return err
	}
	return c.ensureCertbot(ctx)
}
