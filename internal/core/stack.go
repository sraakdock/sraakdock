package core

// Importing a stack creates everything its sd.yaml describes: databases and
// logins, generated secrets, and one app per service. The apps are ordinary
// apps afterwards; those built from the repository follow its branch.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/stack"
)

// fetchStack reads sd.yaml from a branch of a connected repository.
func (c *Core) fetchStack(ctx context.Context, repo, branch string) (*stack.Stack, error) {
	clone := "https://github.com/" + repo + ".git"
	if full, ok := githubRepo(clone); !ok || full != repo {
		return nil, Invalid("choose a repository")
	}
	if err := validRepo(clone, branch); err != nil {
		return nil, err
	}
	token, err := c.githubCloneToken(ctx, clone)
	if err != nil {
		return nil, err
	}
	var file struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	err = c.github(ctx, "GET", "/repos/"+repo+"/contents/"+stack.File+"?ref="+url.QueryEscape(branch), token, nil, &file)
	if err != nil {
		if strings.Contains(err.Error(), "(404)") {
			return nil, NotFound("%s has no %s on branch %s", repo, stack.File, branch)
		}
		return nil, err
	}
	if file.Encoding != "base64" {
		return nil, Invalid("%s cannot be read", stack.File)
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil {
		return nil, Invalid("%s cannot be read", stack.File)
	}
	s, err := stack.Parse(data)
	if err != nil {
		return nil, Invalid("%s: %v", stack.File, err)
	}
	return s, nil
}

type StackService struct {
	Name   string `json:"name"`
	Source string `json:"source"` // an image, or the Dockerfile that is built
	Built  bool   `json:"built"`
	Port   int    `json:"port"`
	Public string `json:"public"`
}

type StackDatabase struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Version   string   `json:"version"`
	Roles     []string `json:"roles"`
	Superuser bool     `json:"superuser"` // a login of it reaches the whole server
	Existing  []string `json:"existing"`  // servers that would do
}

type StackInput struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Default  string `json:"default"`
	Secret   bool   `json:"secret"`
}

type StackPreview struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Services    []StackService  `json:"services"`
	Databases   []StackDatabase `json:"databases"`
	Inputs      []StackInput    `json:"inputs"`
}

// newEnough reports whether a server's version satisfies the one asked for.
func newEnough(have, want string) bool {
	h, _ := strconv.Atoi(have)
	w, _ := strconv.Atoi(want)
	return h >= w
}

// newVersion picks the version of a new server: the one asked for, or the
// oldest supported one after it.
func newVersion(engine, want string) (string, bool) {
	best := ""
	for _, v := range DatabaseVersions[engine] {
		if v == want {
			return v, true
		}
		if newEnough(v, want) && (best == "" || !newEnough(v, best)) {
			best = v
		}
	}
	return best, best != ""
}

// PreviewStack lists what importing a repository would create.
func (c *Core) PreviewStack(ctx context.Context, repo, branch string) (*StackPreview, error) {
	s, err := c.fetchStack(ctx, repo, branch)
	if err != nil {
		return nil, err
	}
	servers, err := c.Store.DatabaseServers()
	if err != nil {
		return nil, err
	}
	p := &StackPreview{Name: s.Name, Description: s.Description, Services: []StackService{}, Databases: []StackDatabase{}, Inputs: []StackInput{}}
	for _, n := range s.Services.Keys {
		v := s.Services.Values[n]
		x := StackService{Name: n, Source: v.Image, Port: int(v.Port), Public: string(v.Public)}
		if v.Build != "" {
			x.Built, x.Source = true, or(s.Builds.Values[v.Build].Dockerfile, "Dockerfile")
		}
		p.Services = append(p.Services, x)
	}
	for _, n := range s.Databases.Keys {
		d := s.Databases.Values[n]
		x := StackDatabase{Name: n, Type: d.Type, Version: d.Version, Roles: nonNil(d.Roles.Keys), Existing: []string{}}
		for _, r := range d.Roles.Values {
			x.Superuser = x.Superuser || r.Superuser
		}
		for _, server := range servers {
			if DatabaseEngine(server) == d.Type && newEnough(server.Version, d.Version) {
				x.Existing = append(x.Existing, server.Name)
			}
		}
		p.Databases = append(p.Databases, x)
	}
	for _, n := range s.Inputs.Keys {
		v := s.Inputs.Values[n]
		p.Inputs = append(p.Inputs, StackInput{n, v.Required, v.Default, v.Secret})
	}
	return p, nil
}

type ImportDatabase struct {
	Server         string `json:"server"` // empty for a new one
	AllowSuperuser bool   `json:"allowSuperuser"`
}

type ImportRequest struct {
	Repo      string                    `json:"repo"`
	Branch    string                    `json:"branch"`
	Prefix    string                    `json:"prefix"`
	Databases map[string]ImportDatabase `json:"databases"`
	Inputs    map[string]string         `json:"inputs"`
	Public    map[string]bool           `json:"public"` // optional services to expose
}

type ImportedApp struct {
	Name    string   `json:"name"`
	Missing []string `json:"missing"` // inputs to fill in before deploying
}

type ImportStatus struct {
	ID    string        `json:"id"`
	Log   []string      `json:"log"`
	Done  bool          `json:"done"`
	Error string        `json:"error"`
	Apps  []ImportedApp `json:"apps"`
}

func (c *Core) ImportStatus(id string) (*ImportStatus, error) {
	c.importMu.Lock()
	defer c.importMu.Unlock()
	st, ok := c.imports[id]
	if !ok {
		return nil, NotFound("no such import")
	}
	out := *st
	out.Log, out.Apps = slices.Clone(st.Log), slices.Clone(st.Apps)
	return &out, nil
}

func (c *Core) importUpdate(id string, change func(*ImportStatus)) {
	c.importMu.Lock()
	defer c.importMu.Unlock()
	change(c.imports[id])
}

// importPlan is a checked request.
type importPlan struct {
	req      ImportRequest
	stack    *stack.Stack
	settings model.Settings
	inputs   map[string]string
}

func (p *importPlan) app(service string) string { return p.req.Prefix + "-" + service }

func (p *importPlan) public(service string) bool {
	switch p.stack.Services.Values[service].Public {
	case stack.Exposed:
		return true
	case stack.Optional:
		return p.req.Public[service]
	}
	return false
}

func (p *importPlan) server(db string) string {
	return or(p.req.Databases[db].Server, p.req.Prefix+"-"+db)
}

func sqlPrefix(prefix string) string { return strings.ReplaceAll(prefix, "-", "_") }

// names returns the database and the logins a stack database gets.
func (p *importPlan) names(db string) (database, owner string, roles map[string]string) {
	d := p.stack.Databases.Values[db]
	database = sqlPrefix(p.req.Prefix) + "_" + or(d.Database, strings.ReplaceAll(db, "-", "_"))
	owner, roles = database, map[string]string{}
	if len(d.Roles.Keys) > 0 {
		owner = sqlPrefix(p.req.Prefix) + "_owner"
		for _, r := range d.Roles.Keys {
			roles[r] = sqlPrefix(p.req.Prefix) + "_" + r
		}
	}
	return database, owner, roles
}

// checkImport finds everything that would stop an import before anything is made.
func (c *Core) checkImport(p *importPlan) error {
	st := p.stack
	for _, n := range st.Services.Keys {
		app := p.app(n)
		if err := validAppName(app); err != nil {
			return Invalid("%q: %v", app, err)
		}
		if _, err := c.Store.App(app); err == nil {
			return Conflict("app %s already exists; choose another prefix", app)
		}
		if d := DefaultDomain(p.settings, app); d != "" {
			if err := c.domainFree(p.settings, d); err != nil {
				return err
			}
		} else if p.public(n) {
			return Invalid("set the root domain first")
		}
	}
	for _, n := range st.Databases.Keys {
		d := st.Databases.Values[n]
		choice := p.req.Databases[n]
		database, owner, roles := p.names(n)
		for _, r := range d.Roles.Values {
			if r.Superuser && choice.Server != "" && !choice.AllowSuperuser {
				return Invalid("%s needs a superuser; use a new server, or allow it to reach all of %s", n, choice.Server)
			}
		}
		if d.Type == Postgres {
			for _, name := range append([]string{database, owner}, mapValues(roles)...) {
				if err := checkSQLName("database", name); err != nil {
					return Invalid("choose a shorter or simpler prefix: %v", err)
				}
			}
		}
		server, err := c.Store.DatabaseServer(p.server(n))
		switch {
		case choice.Server == "" && err == nil:
			return Conflict("a database server named %s already exists", p.server(n))
		case choice.Server == "":
			if _, ok := newVersion(d.Type, d.Version); !ok {
				return Invalid("%s %s or newer is not available", d.Type, d.Version)
			}
			if name := p.server(n); !serverName.MatchString(name) || strings.HasSuffix(name, "-") {
				return Invalid("choose a shorter prefix: %q is not a valid server name", name)
			}
		case err != nil:
			return Invalid("database server %q does not exist", choice.Server)
		case DatabaseEngine(server) != d.Type || !newEnough(server.Version, d.Version):
			return Invalid("%s is not %s %s or newer", choice.Server, d.Type, d.Version)
		default:
			if slices.ContainsFunc(server.Databases, func(x model.Database) bool { return x.Name == database }) ||
				slices.ContainsFunc(server.Users, func(u model.DatabaseUser) bool {
					return u.Name == owner || slices.Contains(mapValues(roles), u.Name)
				}) {
				return Conflict("%s already has databases or users for the prefix %s", server.Name, p.req.Prefix)
			}
		}
	}
	return nil
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// ImportStack checks a request and carries it out in the background.
func (c *Core) ImportStack(ctx context.Context, req ImportRequest) (*ImportStatus, error) {
	st, err := c.fetchStack(ctx, req.Repo, req.Branch)
	if err != nil {
		return nil, err
	}
	settings, err := c.settings()
	if err != nil {
		return nil, err
	}
	p := &importPlan{req: req, stack: st, settings: settings, inputs: map[string]string{}}
	for _, n := range st.Inputs.Keys {
		p.inputs[n] = or(strings.TrimSpace(req.Inputs[n]), st.Inputs.Values[n].Default)
	}

	c.importMu.Lock()
	defer c.importMu.Unlock()
	if c.importing {
		return nil, Conflict("another import is running")
	}
	if err := c.checkImport(p); err != nil {
		return nil, err
	}
	status := &ImportStatus{ID: secure.Token(8), Log: []string{}, Apps: []ImportedApp{}}
	if c.imports == nil {
		c.imports = map[string]*ImportStatus{}
	}
	c.imports[status.ID], c.importing = status, true
	out := *status

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		err := c.runImport(ctx, status.ID, p)
		c.importMu.Lock()
		defer c.importMu.Unlock()
		c.importing, status.Done = false, true
		if err != nil {
			status.Error = err.Error()
			c.Log.Error("importing a stack", "repo", p.req.Repo, "error", err)
		}
	}()
	return &out, nil
}

// undo collects how to take back what an import made.
type undo []func(context.Context) error

func (c *Core) runImport(ctx context.Context, id string, p *importPlan) (err error) {
	logf := func(s string) { c.importUpdate(id, func(st *ImportStatus) { st.Log = append(st.Log, s) }) }
	var made undo
	defer func() {
		if err == nil {
			return
		}
		logf("Undoing...")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for _, f := range slices.Backward(made) {
			if e := f(ctx); e != nil {
				c.Log.Error("undoing an import", "error", e)
				logf("Could not remove everything: " + e.Error())
			}
		}
	}()

	values, err := c.secretValues(p.stack)
	if err != nil {
		return err
	}
	for _, n := range p.stack.Databases.Keys {
		logf("Setting up " + n + " on " + p.server(n))
		if err := c.importDatabase(ctx, p, n, values, &made); err != nil {
			return err
		}
	}

	project, err := c.importProject(p.req.Prefix, &made)
	if err != nil {
		return err
	}
	for _, n := range p.stack.Services.Keys {
		logf("Creating " + p.app(n))
		if err := c.importApp(ctx, p, n, project, values, &made); err != nil {
			return err
		}
	}
	if err := c.ReloadProxy(ctx); err != nil {
		return err
	}

	// From here on the apps exist and whatever fails can be retried on them.
	made = nil
	for _, n := range p.stack.Services.Keys {
		if p.public(n) {
			logf("Enabling HTTPS for " + p.app(n))
			if err := c.EnableAppSSL(ctx, p.app(n), ""); err != nil {
				logf("HTTPS is not on yet for " + p.app(n) + ": " + err.Error())
			}
		}
	}
	// Ready-made images first: what is built usually needs them.
	services := slices.Clone(p.stack.Services.Keys)
	slices.SortStableFunc(services, func(a, b string) int {
		built := func(n string) int {
			if p.stack.Services.Values[n].Build != "" {
				return 1
			}
			return 0
		}
		return built(a) - built(b)
	})
	for _, n := range services {
		app := ImportedApp{Name: p.app(n), Missing: nonNil(p.stack.Missing(n, p.inputs))}
		c.importUpdate(id, func(st *ImportStatus) { st.Apps = append(st.Apps, app) })
		if len(app.Missing) > 0 {
			logf(app.Name + " waits for " + strings.Join(app.Missing, ", "))
			continue
		}
		v := p.stack.Services.Values[n]
		src := model.Source{Type: model.SourceGit}
		if v.Build == "" {
			src = model.Source{Type: model.SourceImage, Content: v.Image}
		}
		if _, err := c.Deploy(app.Name, src); err != nil {
			logf("Could not deploy " + app.Name + ": " + err.Error())
		}
	}
	logf("Imported.")
	return nil
}

// secretValues generates the stack's secrets, keyed by how they are referenced.
func (c *Core) secretValues(s *stack.Stack) (map[string]string, error) {
	values := map[string]string{}
	for _, n := range s.Secrets.Keys {
		if s.Secrets.Values[n].Type == "ed25519" {
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return nil, err
			}
			values["secrets."+n+".seed"] = base64.StdEncoding.EncodeToString(private.Seed())
			values["secrets."+n+".public"] = base64.StdEncoding.EncodeToString(public)
			continue
		}
		values["secrets."+n] = secure.Token(32)
	}
	return values, nil
}

func (c *Core) waitForDatabase(ctx context.Context, name string) error {
	for {
		s, err := c.DatabaseServer(name)
		if err != nil {
			return err
		}
		if c.DatabaseReady(ctx, s) {
			return nil
		}
		select {
		case <-ctx.Done():
			return Invalid("%s did not become ready", name)
		case <-time.After(2 * time.Second):
		}
	}
}

// importDatabase makes the server if needed, then the database and logins, and
// records their addresses in values.
func (c *Core) importDatabase(ctx context.Context, p *importPlan, n string, values map[string]string, made *undo) error {
	d := p.stack.Databases.Values[n]
	server := p.server(n)
	isNew := p.req.Databases[n].Server == ""
	if isNew {
		version, _ := newVersion(d.Type, d.Version)
		if err := c.CreateDatabaseServer(ctx, server, d.Type, version, ""); err != nil {
			return err
		}
		*made = append(*made, func(ctx context.Context) error { return c.DeleteDatabaseServer(ctx, server) })
	}
	if err := c.waitForDatabase(ctx, server); err != nil {
		return err
	}
	values[n+".host"] = DatabaseHost(server)
	database, owner, roles := p.names(n)
	// A new server is removed whole; in an existing one, each thing on its own.
	drop := func(f func(context.Context) error) {
		if !isNew {
			*made = append(*made, f)
		}
	}
	dropDatabase := func(ctx context.Context) error { return c.DropDatabase(ctx, server, database) }

	if d.Type == Redis {
		if err := c.CreateDatabase(ctx, server, database, ""); err != nil {
			return err
		}
		drop(dropDatabase)
		address, err := c.DatabaseURL(server, database)
		values[n+".url"] = address
		return err
	}

	addUser := func(name string) error {
		if err := c.CreateDatabaseUser(ctx, server, name); err != nil {
			return err
		}
		drop(func(ctx context.Context) error { return c.DropDatabaseUser(ctx, server, name) })
		return nil
	}
	// Dropped in reverse, so the database goes before the users.
	for _, role := range d.Roles.Keys {
		if err := addUser(roles[role]); err != nil {
			return err
		}
	}
	if err := addUser(owner); err != nil {
		return err
	}
	if err := c.CreateDatabase(ctx, server, database, owner); err != nil {
		return err
	}
	drop(dropDatabase)

	var grants []string
	for _, role := range d.Roles.Keys {
		r, user := d.Roles.Values[role], `"`+roles[role]+`"`
		grants = append(grants, `GRANT CONNECT, CREATE ON DATABASE "`+database+`" TO `+user)
		if r.Superuser {
			grants = append(grants, `ALTER ROLE `+user+` SUPERUSER`)
		}
		if r.CreateRole {
			grants = append(grants, `ALTER ROLE `+user+` CREATEROLE`)
		}
		for _, m := range r.MemberOf {
			grants = append(grants, `GRANT "`+roles[m]+`" TO `+user)
		}
	}
	if len(grants) > 0 {
		if err := c.editDatabaseServer(server, func(s *model.DatabaseServer) error { return c.psql(ctx, s, grants...) }); err != nil {
			return err
		}
	}

	passwords, err := c.DatabasePasswords(server)
	if err != nil {
		return err
	}
	address := func(user string) string {
		return (&url.URL{Scheme: "postgresql", User: url.UserPassword(user, passwords[user]),
			Host: DatabaseHost(server) + ":5432", Path: "/" + database, RawQuery: "sslmode=disable"}).String()
	}
	values[n+".url"] = address(owner)
	for role, user := range roles {
		values[n+".url."+role] = address(user)
	}
	return nil
}

// importProject groups the stack's apps in a project named after the prefix.
func (c *Core) importProject(name string, made *undo) (string, error) {
	projects, err := c.Store.Projects()
	if err != nil {
		return "", err
	}
	for _, x := range projects {
		if x.ParentID == "" && strings.EqualFold(x.Name, name) {
			return x.ID, nil
		}
	}
	x, err := c.SaveProject(model.Project{Name: name})
	if err != nil {
		return "", err
	}
	*made = append(*made, func(context.Context) error { return c.DeleteProject(x.ID) })
	return x.ID, nil
}

func (c *Core) importApp(ctx context.Context, p *importPlan, n, project string, values map[string]string, made *undo) error {
	v := p.stack.Services.Values[n]
	lookup := func(ref string) string {
		if value, ok := values[ref]; ok {
			return value
		}
		name, what, _ := strings.Cut(ref, ".")
		if name == "inputs" {
			return p.inputs[what]
		}
		host := config.AppPrefix + p.app(name)
		switch what {
		case "host":
			return host
		case "url":
			return "http://" + host + ":" + strconv.Itoa(int(p.stack.Services.Values[name].Port))
		case "publicUrl":
			if p.public(name) {
				return "https://" + DefaultDomain(p.settings, p.app(name))
			}
		}
		return ""
	}

	a := &model.App{
		Name: p.app(n), ProjectID: project, Description: p.stack.Name + " · " + n, InstanceCount: 1,
		NotExposed: !p.public(n), ContainerHTTPPort: 80, Websocket: true, RedirectCode: 302, CreatedAt: time.Now().UTC(),
		Tags: []string{}, EnvVars: []model.KeyValue{}, Volumes: []model.Volume{}, Ports: []model.Port{}, Domains: []model.Domain{},
		Command: v.Command,
	}
	if v.Port > 0 {
		a.ContainerHTTPPort = v.Port
	}
	if v.Instances != nil {
		a.InstanceCount = *v.Instances
	}
	for _, k := range v.Env.Keys {
		raw := v.Env.Values[k]
		e := model.KeyValue{Key: k, Value: stack.Expand(raw, lookup), Secret: p.stack.IsSecret(raw)}
		if e.Secret {
			e.Value = c.Box.Seal(e.Value)
		}
		a.EnvVars = append(a.EnvVars, e)
	}
	for _, k := range v.Volumes.Keys {
		a.Volumes = append(a.Volumes, model.Volume{VolumeName: a.Name + "-" + k, ContainerPath: v.Volumes.Values[k]})
		a.NodeID = c.NodeID
	}
	if v.Build != "" {
		a.Dockerfile = p.stack.Builds.Values[v.Build].Dockerfile
		a.Git = &model.GitRepo{Repo: "https://github.com/" + p.req.Repo + ".git", Branch: p.req.Branch, GitHub: true, WebhookToken: secure.Token(24)}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.Store.App(a.Name); err == nil {
		return Conflict("app %s already exists", a.Name)
	}
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	*made = append(*made, func(ctx context.Context) error { return c.DeleteApps(ctx, []string{a.Name}, true) })
	return c.applyService(ctx, a)
}
