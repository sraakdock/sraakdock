package api

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/core"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
	"github.com/sraakdock/sraakdock/internal/secure"
)

type authKind int

const (
	public authKind = iota
	sessionAuth
	deployAuth
)

type route struct {
	pattern string
	auth    authKind
	handler handler
}

type appView struct {
	*model.App
	BasicAuth     *basicView `json:"basicAuth"`
	Git           *gitView   `json:"git"`
	DefaultDomain string     `json:"defaultDomain"`
	Building      bool       `json:"building"` // running or queued
	// QueuePosition is 0 while the app builds, and else its place in the queue.
	QueuePosition int `json:"queuePosition"`
}

type basicView struct {
	User string `json:"user"`
}

type gitView struct {
	Repo         string `json:"repo"`
	Branch       string `json:"branch"`
	User         string `json:"user"`
	HasPassword  bool   `json:"hasPassword"`
	HasSSHKey    bool   `json:"hasSshKey"`
	WebhookToken string `json:"webhookToken"`
	GitHub       bool   `json:"github"`
}

// view hides stored secrets and adds computed fields.
func (s *Server) view(set model.Settings, a *model.App) (appView, error) {
	shown := *a
	shown.EnvVars = slices.Clone(a.EnvVars)
	for i := range shown.EnvVars {
		if shown.EnvVars[i].Secret {
			value, err := s.core.Box.Open(shown.EnvVars[i].Value)
			if err != nil {
				return appView{}, err
			}
			shown.EnvVars[i].Unset = value == ""
			shown.EnvVars[i].Value = ""
		}
	}
	v := appView{App: &shown, DefaultDomain: core.DefaultDomain(set, a.Name)}
	if a.BasicAuth != nil {
		v.BasicAuth = &basicView{a.BasicAuth.User}
	}
	if g := a.Git; g != nil {
		v.Git = &gitView{g.Repo, g.Branch, g.User, g.PasswordEnc != "", g.SSHKeyEnc != "", g.WebhookToken, g.GitHub}
	}
	active, err := s.core.Store.ActiveBuilds()
	queued := 0
	for _, b := range active {
		if b.Status == model.BuildQueued {
			queued++
		}
		if b.App != a.Name {
			continue
		}
		if b.Status == model.BuildQueued {
			v.QueuePosition = queued
		}
		v.Building = true
		break
	}
	return v, err
}

func (s *Server) appViewByName(name string) (any, error) {
	a, err := s.core.App(name)
	if err != nil {
		return nil, err
	}
	set, err := s.core.Store.Settings()
	if err != nil {
		return nil, err
	}
	return s.view(set, a)
}

type registryView struct {
	ID         string `json:"id"`
	Domain     string `json:"domain"`
	User       string `json:"user"`
	Prefix     string `json:"prefix"`
	SelfHosted bool   `json:"selfHosted"`
}

func regView(r *model.Registry) registryView {
	return registryView{r.ID, r.Domain, r.User, r.Prefix, r.SelfHosted}
}

type systemView struct {
	Version         string `json:"version"`
	RootDomain      string `json:"rootDomain"`
	DashboardDomain string `json:"dashboardDomain"`
	DashboardSSL    bool   `json:"dashboardSsl"`
	Email           string `json:"email"`
	ACMEStaging     bool   `json:"acmeStaging"`
	OTPEnabled      bool   `json:"otpEnabled"`
	DefaultRegistry string `json:"defaultRegistry"`
	DemoMode        bool   `json:"demoMode"`
}

func (s *Server) system(http.ResponseWriter, *http.Request) (any, error) {
	m, err := s.core.Store.Settings()
	if err != nil {
		return nil, err
	}
	return systemView{config.Version, m.RootDomain, m.DashboardDomain, m.DashboardSSL, m.Email,
		m.ACMEStaging, m.OTPSecretEnc != "", m.DefaultRegistry, s.demoIP != ""}, nil
}

func (s *Server) routes() []route {
	c := s.core
	ok := func(err error) (any, error) { return nil, err }
	app := func(r *http.Request) string { return r.PathValue("name") }

	return []route{
		{"GET /api/v1/health", public, func(http.ResponseWriter, *http.Request) (any, error) {
			return map[string]string{"status": "ok", "version": config.Version}, nil
		}},
		{"POST /api/v1/auth/login", public, s.login},
		{"GET /api/v1/system/update", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.CheckUpdate(r.Context())
		}},
		{"POST /api/v1/webhooks/{name}", public, s.webhook},
		{"POST /api/v1/github/webhook", public, s.githubWebhook},
		{"GET /api/v1/github/callback", public, s.githubCallback},

		{"GET /api/v1/github", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			return c.GitHubStatus()
		}},
		{"GET /api/v1/stacks/preview", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.PreviewStack(r.Context(), r.URL.Query().Get("repo"), r.URL.Query().Get("branch"))
		}},
		{"POST /api/v1/stacks", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[core.ImportRequest](w, r)
			if err != nil {
				return nil, err
			}
			return c.ImportStack(r.Context(), q)
		}},
		{"GET /api/v1/stacks/imports/{id}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.ImportStatus(r.PathValue("id"))
		}},
		{"GET /api/v1/github/repos", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.GitHubRepos(r.Context())
		}},
		{"POST /api/v1/github/manifest", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Organization string `json:"organization"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return c.ConnectGitHub(q.Organization)
		}},
		{"DELETE /api/v1/github", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			return ok(c.DisconnectGitHub())
		}},

		{"GET /api/v1/setup", public, func(http.ResponseWriter, *http.Request) (any, error) {
			return c.SetupState()
		}},
		{"POST /api/v1/setup/domains", public, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Code            string `json:"code"`
				RootDomain      string `json:"rootDomain"`
				DashboardDomain string `json:"dashboardDomain"`
				Email           string `json:"email"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			url, err := c.SetupDomains(r.Context(), q.Code, q.RootDomain, q.DashboardDomain, q.Email)
			return map[string]string{"url": url}, err
		}},
		{"POST /api/v1/setup/password", public, s.setupPassword},
		{"POST /api/v1/auth/logout", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.Store.DeleteSession(secure.Hash(bearer(r))))
		}},
		{"POST /api/v1/auth/password", sessionAuth, s.changePassword},
		{"POST /api/v1/auth/otp/setup", sessionAuth, s.otpSetup},
		{"POST /api/v1/auth/otp/enable", sessionAuth, s.otpEnable},
		{"POST /api/v1/auth/otp/disable", sessionAuth, s.otpDisable},

		{"GET /api/v1/databases", sessionAuth, s.databases},
		{"POST /api/v1/databases", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Name    string `json:"name"`
				Engine  string `json:"engine"`
				Version string `json:"version"`
				NodeID  string `json:"nodeId"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.CreateDatabaseServer(r.Context(), q.Name, q.Engine, q.Version, q.NodeID))
		}},
		{"POST /api/v1/databases/{server}/replica", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				NodeID string `json:"nodeId"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.AddReplica(r.Context(), r.PathValue("server"), q.NodeID))
		}},
		{"DELETE /api/v1/databases/{server}/replica", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RemoveReplica(r.Context(), r.PathValue("server")))
		}},
		{"GET /api/v1/databases/{server}/replica/logs", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.ReplicaLogs(r.Context(), r.PathValue("server"), r.URL.Query().Get("instance"))
		}},
		{"POST /api/v1/databases/{server}/restart", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RestartDatabase(r.Context(), r.PathValue("server")))
		}},
		{"DELETE /api/v1/databases/{server}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.DeleteDatabaseServer(r.Context(), r.PathValue("server")))
		}},
		{"POST /api/v1/databases/{server}/users", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Name string `json:"name"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.CreateDatabaseUser(r.Context(), r.PathValue("server"), q.Name))
		}},
		{"DELETE /api/v1/databases/{server}/users/{user}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.DropDatabaseUser(r.Context(), r.PathValue("server"), r.PathValue("user")))
		}},
		{"POST /api/v1/databases/{server}/databases", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Name  string `json:"name"`
				Owner string `json:"owner"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.CreateDatabase(r.Context(), r.PathValue("server"), q.Name, q.Owner))
		}},
		{"DELETE /api/v1/databases/{server}/databases/{database}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.DropDatabase(r.Context(), r.PathValue("server"), r.PathValue("database")))
		}},
		{"GET /api/v1/databases/{server}/metrics", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.DatabaseMetrics(r.Context(), r.PathValue("server"))
		}},
		{"GET /api/v1/databases/{server}/runtime", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.DatabaseRuntime(r.Context(), r.PathValue("server"))
		}},
		{"GET /api/v1/databases/{server}/logs", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.DatabaseLogs(r.Context(), r.PathValue("server"), r.URL.Query().Get("instance"))
		}},
		{"PUT /api/v1/databases/{server}/pooler", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[model.Pooler](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetPooler(r.Context(), r.PathValue("server"), q))
		}},
		{"DELETE /api/v1/databases/{server}/pooler", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RemovePooler(r.Context(), r.PathValue("server")))
		}},
		{"GET /api/v1/databases/{server}/pooler/logs", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.PoolerLogs(r.Context(), r.PathValue("server"), r.URL.Query().Get("instance"))
		}},
		{"GET /api/v1/databases/{server}/passwords", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.DatabasePasswords(r.PathValue("server"))
		}},
		{"GET /api/v1/databases/{server}/databases/{database}/url", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			url, err := c.DatabaseURL(r.PathValue("server"), r.PathValue("database"))
			return map[string]string{"url": url}, err
		}},

		{"GET /api/v1/system", sessionAuth, s.system},
		{"PUT /api/v1/system/domain", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				RootDomain      string `json:"rootDomain"`
				DashboardDomain string `json:"dashboardDomain"`
				Force           bool   `json:"force"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetRootDomain(r.Context(), q.RootDomain, q.DashboardDomain, q.Force))
		}},
		{"POST /api/v1/system/ssl", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Email string `json:"email"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.EnableDashboardSSL(r.Context(), q.Email))
		}},
		{"GET /api/v1/system/nginx", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			m, err := c.Store.Settings()
			return map[string]string{"base": m.NginxBase, "root": m.NginxRoot,
				"defaultBase": proxy.BaseTemplate, "defaultRoot": proxy.RootTemplate, "defaultApp": proxy.AppTemplate}, err
		}},
		{"PUT /api/v1/system/nginx", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Base string `json:"base"`
				Root string `json:"root"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetNginxTemplates(r.Context(), q.Base, q.Root))
		}},
		{"GET /api/v1/system/certbot", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			m, err := c.Store.Settings()
			if m.CertRules == nil {
				m.CertRules = []model.CertRule{}
			}
			return map[string]any{"rules": m.CertRules, "image": m.CertbotImage, "defaultImage": c.Cfg.CertbotImage}, err
		}},
		{"PUT /api/v1/system/certbot", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Rules []model.CertRule `json:"rules"`
				Image string           `json:"image"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetCertConfig(r.Context(), q.Rules, q.Image))
		}},
		{"GET /api/v1/system/disk", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			return c.Disk()
		}},
		{"GET /api/v1/system/images", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			keep, _ := strconv.Atoi(r.URL.Query().Get("keepLast"))
			return c.UnusedImages(r.Context(), keep)
		}},
		{"POST /api/v1/system/images/delete", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				IDs      []string `json:"ids"`
				KeepLast int      `json:"keepLast"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			if q.IDs == nil {
				q.IDs = []string{}
			}
			n, err := c.DeleteImages(r.Context(), q.IDs, q.KeepLast)
			return map[string]int{"deleted": n}, err
		}},
		{"GET /api/v1/system/cleanup", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			m, err := c.Store.Settings()
			return m.Cleanup, err
		}},
		{"PUT /api/v1/system/cleanup", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[model.CleanupSchedule](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetCleanup(q))
		}},

		{"GET /api/v1/apps", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			apps, err := c.Store.Apps()
			if err != nil {
				return nil, err
			}
			set, err := c.Store.Settings()
			if err != nil {
				return nil, err
			}
			out := []appView{}
			for _, a := range apps {
				v, err := s.view(set, a)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			return out, nil
		}},
		{"POST /api/v1/apps", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Name      string `json:"name"`
				ProjectID string `json:"projectId"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			if _, err := c.CreateApp(r.Context(), q.Name, q.ProjectID); err != nil {
				return nil, err
			}
			return s.appViewByName(q.Name)
		}},
		{"POST /api/v1/apps/delete", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Names         []string `json:"names"`
				DeleteVolumes bool     `json:"deleteVolumes"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.DeleteApps(r.Context(), q.Names, q.DeleteVolumes))
		}},
		{"GET /api/v1/apps/{name}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return s.appViewByName(app(r))
		}},
		{"PUT /api/v1/apps/{name}", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[core.AppUpdate](w, r)
			if err != nil {
				return nil, err
			}
			if _, err := c.UpdateApp(r.Context(), app(r), q); err != nil {
				return nil, err
			}
			return s.appViewByName(app(r))
		}},
		{"POST /api/v1/apps/{name}/restart", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RestartApp(r.Context(), app(r)))
		}},
		{"POST /api/v1/apps/{name}/rename", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				NewName string `json:"newName"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.RenameApp(r.Context(), app(r), q.NewName))
		}},
		{"POST /api/v1/apps/{name}/domains", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Domain string `json:"domain"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.AddDomain(r.Context(), app(r), q.Domain))
		}},
		{"DELETE /api/v1/apps/{name}/domains/{domain}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RemoveDomain(r.Context(), app(r), r.PathValue("domain")))
		}},
		{"GET /api/v1/apps/{name}/ports", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			ports, err := c.ExposedPorts(r.Context(), app(r))
			return map[string][]int{"ports": ports}, err
		}},
		{"GET /api/v1/apps/{name}/dynamic-domains", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.DynamicDomainStatus(app(r))
		}},
		{"POST /api/v1/apps/{name}/dynamic-domains/fetch", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.FetchDynamicDomains(r.Context(), app(r))
		}},
		{"POST /api/v1/apps/{name}/ssl", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Domain string `json:"domain"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.EnableAppSSL(r.Context(), app(r), q.Domain))
		}},
		{"PUT /api/v1/apps/{name}/token", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Enabled bool `json:"enabled"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			token, err := c.SetDeployToken(app(r), q.Enabled)
			return map[string]string{"token": token}, err
		}},
		{"POST /api/v1/apps/{name}/deploy", deployAuth, s.deploy},
		{"GET /api/v1/apps/{name}/builds", deployAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			if _, err := c.App(app(r)); err != nil {
				return nil, err
			}
			return c.Store.Builds(app(r))
		}},
		{"GET /api/v1/apps/{name}/builds/{version}", deployAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			version, err := strconv.Atoi(r.PathValue("version"))
			if err != nil {
				return nil, core.Invalid("invalid version")
			}
			b, err := c.Store.BuildByVersion(app(r), version)
			if err != nil {
				return nil, core.NotFound("no such build")
			}
			log, err := c.Store.BuildLog(b.ID)
			return map[string]any{"build": b, "log": log}, err
		}},
		{"POST /api/v1/apps/{name}/rollback", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				Version int `json:"version"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.Rollback(r.Context(), app(r), q.Version))
		}},
		{"GET /api/v1/apps/{name}/logs", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.AppLogs(r.Context(), app(r), r.URL.Query().Get("instance"))
		}},
		{"GET /api/v1/apps/{name}/runtime", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.Runtime(r.Context(), app(r))
		}},

		{"GET /api/v1/projects", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			return c.Store.Projects()
		}},
		{"POST /api/v1/projects", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[model.Project](w, r)
			if err != nil {
				return nil, err
			}
			q.ID = ""
			return c.SaveProject(q)
		}},
		{"PUT /api/v1/projects/{id}", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[model.Project](w, r)
			if err != nil {
				return nil, err
			}
			q.ID = r.PathValue("id")
			return c.SaveProject(q)
		}},
		{"DELETE /api/v1/projects/{id}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.DeleteProject(r.PathValue("id")))
		}},

		{"GET /api/v1/registries", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			regs, err := c.Store.Registries()
			out := []registryView{}
			for _, r := range regs {
				out = append(out, regView(r))
			}
			return out, err
		}},
		{"POST /api/v1/registries", sessionAuth, s.saveRegistry},
		{"PUT /api/v1/registries/{id}", sessionAuth, s.saveRegistry},
		{"DELETE /api/v1/registries/{id}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.DeleteRegistry(r.Context(), r.PathValue("id")))
		}},
		{"PUT /api/v1/registries/default", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[struct {
				ID string `json:"id"`
			}](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetDefaultRegistry(r.Context(), q.ID))
		}},
		{"GET /api/v1/registries/self/storage", sessionAuth, func(http.ResponseWriter, *http.Request) (any, error) {
			return c.RegistryStorage()
		}},
		{"PUT /api/v1/registries/self/storage", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[core.RegistryStorage](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.SetRegistryStorage(r.Context(), q))
		}},
		{"POST /api/v1/registries/self", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.EnableSelfRegistry(r.Context()))
		}},

		{"GET /api/v1/apps/{name}/metrics", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.AppMetrics(r.Context(), app(r))
		}},
		{"GET /api/v1/system/metrics", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.Metrics(r.Context(), r.URL.Query().Get("node"))
		}},

		{"GET /api/v1/nodes", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return c.Nodes(r.Context())
		}},
		{"GET /api/v1/nodes/key", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			key, err := c.NodePublicKey()
			return map[string]string{"publicKey": key}, err
		}},
		{"POST /api/v1/nodes", sessionAuth, func(w http.ResponseWriter, r *http.Request) (any, error) {
			q, err := decode[core.NewNode](w, r)
			if err != nil {
				return nil, err
			}
			return ok(c.AddNode(r.Context(), q))
		}},
		{"DELETE /api/v1/nodes/{id}", sessionAuth, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			return ok(c.RemoveNode(r.Context(), r.PathValue("id")))
		}},
	}
}

func (s *Server) saveRegistry(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := decode[struct {
		Domain   string `json:"domain"`
		User     string `json:"user"`
		Password string `json:"password"`
		Prefix   string `json:"prefix"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	reg, err := s.core.SaveRegistry(r.PathValue("id"), q.Domain, q.User, q.Password, q.Prefix)
	if err != nil {
		return nil, err
	}
	return regView(reg), nil
}

// setupPassword sets the first password and logs in. nginx says how the
// request arrived; the password is only accepted over HTTPS.
func (s *Server) setupPassword(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := decode[struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	if r.Header.Get("X-Forwarded-Proto") != "https" {
		return nil, core.Invalid("set the password on the HTTPS dashboard")
	}
	if err := s.core.SetupPassword(q.Code, q.Password); err != nil {
		return nil, err
	}
	token, err := s.newSession()
	if err != nil {
		return nil, err
	}
	s.core.Log.Info("setup complete", "ip", clientIP(r))
	return map[string]string{"token": token}, nil
}

type databaseServerView struct {
	Name      string           `json:"name"`
	Engine    string           `json:"engine"`
	Version   string           `json:"version"`
	Host      string           `json:"host"`
	Ready     bool             `json:"ready"`
	Databases []model.Database `json:"databases"`
	Users     []string         `json:"users"`
	Pooler    *model.Pooler    `json:"pooler"`
	// PoolerReady is whether PgBouncer accepts connections.
	PoolerReady bool `json:"poolerReady"`
	// NodeID is the server it runs on.
	NodeID  string       `json:"nodeId"`
	Replica *replicaView `json:"replica"`
}

type replicaView struct {
	NodeID string `json:"nodeId"`
	Host   string `json:"host"`
	Ready  bool   `json:"ready"`
	// Lag is how many bytes of changes it has yet to apply.
	Lag int64 `json:"lag"`
}

// databases lists the servers without any password.
func (s *Server) databases(_ http.ResponseWriter, r *http.Request) (any, error) {
	servers, err := s.core.Store.DatabaseServers()
	if err != nil {
		return nil, err
	}
	views := []databaseServerView{}
	for _, d := range servers {
		v := databaseServerView{Name: d.Name, Engine: core.DatabaseEngine(d), Version: d.Version, Host: core.DatabaseHost(d.Name),
			Ready: s.core.DatabaseReady(r.Context(), d), Databases: d.Databases, Users: []string{}}
		if v.NodeID = d.NodeID; v.NodeID == "" {
			v.NodeID = s.core.NodeID
		}
		if d.Replica != nil {
			rv := &replicaView{NodeID: d.Replica.NodeID, Host: core.ReplicaHost(d.Name)}
			if rv.NodeID == "" {
				rv.NodeID = s.core.NodeID
			}
			rv.Ready, rv.Lag = s.core.ReplicaState(r.Context(), d)
			v.Replica = rv
		}
		if d.Pooler != nil {
			v.Pooler, v.PoolerReady = d.Pooler, s.core.PoolerReady(r.Context(), d.Name)
		}
		for _, u := range d.Users {
			v.Users = append(v.Users, u.Name)
		}
		views = append(views, v)
	}
	return map[string]any{"versions": core.DatabaseVersions, "poolerDefaults": core.DefaultPooler, "servers": views}, nil
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := decode[struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	if len(q.NewPassword) < 8 || len(q.NewPassword) > secure.MaxPassword {
		return nil, core.Invalid("the new password must be 8 to %d characters", secure.MaxPassword)
	}
	if err := s.throttle(); err != nil {
		return nil, err
	}
	err = s.core.Store.UpdateSettings(func(m *model.Settings) error {
		if !secure.CheckPassword(m.PasswordHash, q.OldPassword) {
			s.failed()
			return core.Invalid("the current password is wrong")
		}
		hash, err := secure.HashPassword(q.NewPassword)
		m.PasswordHash = hash
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := s.core.Store.DeleteAllSessions(); err != nil {
		return nil, err
	}
	token, err := s.newSession()
	return map[string]string{"token": token}, err
}

func (s *Server) otpSetup(http.ResponseWriter, *http.Request) (any, error) {
	secret := secure.NewOTPSecret()
	var host string
	err := s.core.Store.UpdateSettings(func(m *model.Settings) error {
		if m.OTPSecretEnc != "" {
			return core.Conflict("two-factor login is already on")
		}
		m.OTPPendingEnc, host = s.core.Box.Seal(secret), m.DashboardDomain
		return nil
	})
	return map[string]string{"secret": secret, "uri": secure.OTPURI(secret, host)}, err
}

func (s *Server) otpEnable(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := decode[struct {
		Code string `json:"code"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	return nil, s.useOTP(q.Code, func(m *model.Settings) string { return m.OTPPendingEnc },
		func(m *model.Settings) { m.OTPSecretEnc, m.OTPPendingEnc = m.OTPPendingEnc, "" })
}

func (s *Server) otpDisable(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := decode[struct {
		Code string `json:"code"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	if err := s.throttle(); err != nil {
		return nil, err
	}
	err = s.useOTP(q.Code, func(m *model.Settings) string { return m.OTPSecretEnc },
		func(m *model.Settings) { m.OTPSecretEnc = "" })
	if err != nil {
		s.failed()
	}
	return nil, err
}

func (s *Server) deploy(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("name")
	if _, err := s.core.App(name); err != nil {
		return nil, err
	}
	// Large uploads outlast the server's default deadlines.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(30 * time.Minute))
	rc.SetWriteDeadline(time.Now().Add(31 * time.Minute))

	var src model.Source
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		file, err := s.saveUpload(w, r)
		if err != nil {
			return nil, err
		}
		src = model.Source{Type: model.SourceArchive, Content: file, GitHash: r.URL.Query().Get("gitHash")}
	} else {
		q, err := decode[struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}](w, r)
		if err != nil {
			return nil, err
		}
		if q.Type == model.SourceArchive {
			return nil, core.Invalid("upload archives as multipart/form-data")
		}
		src = model.Source{Type: q.Type, Content: q.Content}
	}
	return s.core.Deploy(name, src)
}

// webhook starts a git build when the configured branch was pushed.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) (any, error) {
	a, err := s.core.Store.App(r.PathValue("name"))
	token := r.URL.Query().Get("token")
	if err != nil || a.Git == nil || !secure.Equal(a.Git.WebhookToken, token) {
		return nil, &core.Error{Status: http.StatusUnauthorized, Message: "invalid webhook"}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 25<<20))
	if err != nil {
		return nil, core.Invalid("cannot read the payload")
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		if err := r.ParseForm(); err != nil {
			return nil, core.Invalid("cannot read the payload")
		}
		body = []byte(r.PostForm.Get("payload"))
	}
	if !pushedTo(body, a.Git.Branch) {
		return map[string]string{"status": "ignored: another branch was pushed"}, nil
	}
	return s.core.Deploy(a.Name, model.Source{Type: model.SourceGit})
}

// pushedTo understands GitHub, GitLab, Gitea and Bitbucket payloads. A payload
// that names no branch (a manual trigger) counts as a match.
func pushedTo(body []byte, branch string) bool {
	var p struct {
		Ref  string `json:"ref"`
		Push struct {
			Changes []struct {
				New *struct {
					Name string `json:"name"`
				} `json:"new"`
			} `json:"changes"`
		} `json:"push"`
	}
	if json.Unmarshal(body, &p) != nil {
		return true
	}
	if p.Ref != "" {
		return p.Ref == "refs/heads/"+branch
	}
	if len(p.Push.Changes) > 0 {
		for _, c := range p.Push.Changes {
			if c.New != nil && c.New.Name == branch {
				return true
			}
		}
		return false
	}
	return true
}

func (s *Server) githubWebhook(w http.ResponseWriter, r *http.Request) (any, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 25<<20))
	if err != nil {
		return nil, core.Invalid("could not read the event: %v", err)
	}
	started, err := s.core.GitHubWebhook(r.Header.Get("X-GitHub-Event"), r.Header.Get("X-Hub-Signature-256"), body)
	if err != nil {
		return nil, err
	}
	return map[string]any{"started": started}, nil
}

// githubCallback is where GitHub sends the browser after creating the app. It
// carries no session, so the single use state is what authorises it.
func (s *Server) githubCallback(w http.ResponseWriter, r *http.Request) (any, error) {
	next, err := s.core.FinishGitHub(r.Context(), r.URL.Query().Get("code"), r.URL.Query().Get("state"))
	if err != nil {
		s.core.Log.Warn("connecting GitHub", "error", err)
		next = "/system?github=failed"
	}
	http.Redirect(w, r, next, http.StatusFound)
	return responded, nil
}
