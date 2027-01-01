package core

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

// A database server is a PostgreSQL or Redis service on the main server,
// reachable only from the apps' network. PostgreSQL databases and users are
// managed with psql inside its container. Redis has a single password.

const (
	Postgres = "postgres"
	Redis    = "redis"
)

// DatabaseVersions are the supported major versions of each engine, newest first.
var DatabaseVersions = map[string][]string{
	Postgres: {"19", "18", "17", "16", "15"},
	Redis:    {"8", "7"},
}

// DatabaseEngine is the engine of a server; the first ones did not record it.
func DatabaseEngine(s *model.DatabaseServer) string {
	if s.Engine == "" {
		return Postgres
	}
	return s.Engine
}

var (
	serverName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	// Names that need no quoting and cannot break out of a statement.
	sqlName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

// DatabaseHost is the name apps reach a database server by.
func DatabaseHost(server string) string { return "db-" + server }

func databaseVolume(server string) string { return "sraakdock-db-" + server }

func checkSQLName(kind, name string) error {
	if !sqlName.MatchString(name) || name == "postgres" || name == "public" ||
		strings.HasPrefix(name, "pg_") || strings.HasPrefix(name, "template") {
		return Invalid("a %s name starts with a letter and has only lower case letters, digits and _; postgres, public, pg_ and template are reserved", kind)
	}
	return nil
}

func (c *Core) DatabaseServer(name string) (*model.DatabaseServer, error) {
	s, err := c.Store.DatabaseServer(name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, NotFound("database server %q does not exist", name)
	}
	return s, err
}

func (c *Core) databaseSpec(s *model.DatabaseServer) (swarm.ServiceSpec, error) {
	password, err := c.Box.Open(s.PasswordEnc)
	if err != nil {
		return swarm.ServiceSpec{}, err
	}
	if DatabaseEngine(s) == Redis {
		// The image's entry point is run again so that Redis drops root.
		return c.infraSpec(DatabaseHost(s.Name), &swarm.ContainerSpec{
			Image:  "redis:" + s.Version + "-alpine",
			Env:    []string{"REDIS_PASSWORD=" + password},
			Args:   []string{"sh", "-c", `exec docker-entrypoint.sh redis-server --appendonly yes --requirepass "$REDIS_PASSWORD"`},
			Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: databaseVolume(s.Name), Target: "/data"}},
		}), nil
	}
	// From version 18 the image keeps each major version in its own folder.
	data := "/var/lib/postgresql/data"
	if s.Version >= "18" {
		data = "/var/lib/postgresql"
	}
	return c.infraSpec(DatabaseHost(s.Name), &swarm.ContainerSpec{
		Image:  "postgres:" + s.Version + "-alpine",
		Env:    []string{"POSTGRES_PASSWORD=" + password},
		Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: databaseVolume(s.Name), Target: data}},
	}), nil
}

// CreateDatabaseServer starts a new, empty server.
func (c *Core) CreateDatabaseServer(ctx context.Context, name, engine, version string) error {
	if !serverName.MatchString(name) || strings.HasSuffix(name, "-") {
		return Invalid("a server name starts with a letter and has only lower case letters, digits and dashes, up to 40")
	}
	if !slices.Contains(DatabaseVersions[engine], version) {
		return Invalid("unsupported %s version %q", engine, version)
	}
	c.dbMu.Lock()
	defer c.dbMu.Unlock()
	if _, err := c.Store.DatabaseServer(name); err == nil {
		return Conflict("a database server named %s already exists", name)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// A volume left by a deleted server would keep its old data and password.
	if _, err := c.Docker.API.VolumeInspect(ctx, databaseVolume(name), client.VolumeInspectOptions{}); err == nil {
		return Conflict("data of an earlier server named %s is still being removed; try again shortly or use another name", name)
	}
	s := &model.DatabaseServer{
		Name: name, Engine: engine, Version: version, PasswordEnc: c.Box.Seal(secure.Token(24)), Created: time.Now().UTC(),
		Databases: []model.Database{}, Users: []model.DatabaseUser{},
	}
	spec, err := c.databaseSpec(s)
	if err != nil {
		return err
	}
	if err := c.Docker.Apply(ctx, spec, ""); err != nil {
		return err
	}
	return c.Store.PutDatabaseServer(s)
}

// DatabaseReady reports whether the server accepts connections.
func (c *Core) DatabaseReady(ctx context.Context, s *model.DatabaseServer) bool {
	// Over TCP, so that the temporary server used while initialising does not count.
	cmd := []string{"pg_isready", "-h", "127.0.0.1", "-U", "postgres"}
	if DatabaseEngine(s) == Redis {
		cmd = []string{"sh", "-c", `REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli ping | grep -q PONG`}
	}
	_, err := c.Docker.Exec(ctx, DatabaseHost(s.Name), cmd...)
	return err == nil
}

// psql runs each statement on its own, stopping at the first failure.
func (c *Core) psql(ctx context.Context, server string, statements ...string) error {
	if !c.DatabaseReady(ctx, &model.DatabaseServer{Name: server}) {
		return Conflict("the database server is not ready yet")
	}
	cmd := []string{"psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"}
	for _, s := range statements {
		cmd = append(cmd, "-c", s)
	}
	_, err := c.Docker.Exec(ctx, DatabaseHost(server), cmd...)
	return err
}

// editDatabaseServer changes one server while no other change can run.
func (c *Core) editDatabaseServer(name string, change func(*model.DatabaseServer) error) error {
	c.dbMu.Lock()
	defer c.dbMu.Unlock()
	s, err := c.DatabaseServer(name)
	if err != nil {
		return err
	}
	if DatabaseEngine(s) != Postgres {
		return Invalid("only PostgreSQL has databases and users")
	}
	if err := change(s); err != nil {
		return err
	}
	return c.Store.PutDatabaseServer(s)
}

func hasUser(s *model.DatabaseServer, name string) bool {
	return slices.ContainsFunc(s.Users, func(u model.DatabaseUser) bool { return u.Name == name })
}

// CreateDatabaseUser adds a login with a generated password.
func (c *Core) CreateDatabaseUser(ctx context.Context, server, user string) error {
	if err := checkSQLName("user", user); err != nil {
		return err
	}
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		if hasUser(s, user) {
			return Conflict("user %s already exists", user)
		}
		password := secure.Token(16)
		if err := c.psql(ctx, server, `CREATE ROLE "`+user+`" LOGIN PASSWORD '`+password+`'`); err != nil {
			return err
		}
		s.Users = append(s.Users, model.DatabaseUser{Name: user, PasswordEnc: c.Box.Seal(password)})
		return nil
	})
}

// CreateDatabase adds a database that only its owner can connect to.
func (c *Core) CreateDatabase(ctx context.Context, server, database, owner string) error {
	if err := checkSQLName("database", database); err != nil {
		return err
	}
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		if !hasUser(s, owner) {
			return Invalid("choose an existing user as the owner")
		}
		if slices.ContainsFunc(s.Databases, func(d model.Database) bool { return d.Name == database }) {
			return Conflict("database %s already exists", database)
		}
		if err := c.psql(ctx, server,
			`CREATE DATABASE "`+database+`" OWNER "`+owner+`"`,
			`REVOKE CONNECT ON DATABASE "`+database+`" FROM PUBLIC`); err != nil {
			return err
		}
		s.Databases = append(s.Databases, model.Database{Name: database, Owner: owner})
		return nil
	})
}

// DropDatabase deletes a database and its data, closing open connections.
func (c *Core) DropDatabase(ctx context.Context, server, database string) error {
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		i := slices.IndexFunc(s.Databases, func(d model.Database) bool { return d.Name == database })
		if i < 0 {
			return NotFound("database %q does not exist", database)
		}
		if err := c.psql(ctx, server, `DROP DATABASE IF EXISTS "`+database+`" WITH (FORCE)`); err != nil {
			return err
		}
		s.Databases = slices.Delete(s.Databases, i, i+1)
		return nil
	})
}

// DropDatabaseUser removes a user that owns no database.
func (c *Core) DropDatabaseUser(ctx context.Context, server, user string) error {
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		i := slices.IndexFunc(s.Users, func(u model.DatabaseUser) bool { return u.Name == user })
		if i < 0 {
			return NotFound("user %q does not exist", user)
		}
		for _, d := range s.Databases {
			if d.Owner == user {
				return Conflict("delete database %s first; %s owns it", d.Name, user)
			}
		}
		if err := c.psql(ctx, server, `DROP ROLE IF EXISTS "`+user+`"`); err != nil {
			return err
		}
		s.Users = slices.Delete(s.Users, i, i+1)
		return nil
	})
}

// DatabasePasswords returns the password of every user of a server.
func (c *Core) DatabasePasswords(server string) (map[string]string, error) {
	s, err := c.DatabaseServer(server)
	if err != nil {
		return nil, err
	}
	passwords := map[string]string{}
	if DatabaseEngine(s) == Redis {
		if passwords["default"], err = c.Box.Open(s.PasswordEnc); err != nil {
			return nil, err
		}
	}
	for _, u := range s.Users {
		if passwords[u.Name], err = c.Box.Open(u.PasswordEnc); err != nil {
			return nil, err
		}
	}
	return passwords, nil
}

// DatabaseURL is the connection string an app uses for a database.
func (c *Core) DatabaseURL(server, database string) (string, error) {
	s, err := c.DatabaseServer(server)
	if err != nil {
		return "", err
	}
	for _, d := range s.Databases {
		if d.Name != database {
			continue
		}
		for _, u := range s.Users {
			if u.Name != d.Owner {
				continue
			}
			password, err := c.Box.Open(u.PasswordEnc)
			if err != nil {
				return "", err
			}
			return (&url.URL{Scheme: "postgresql", User: url.UserPassword(u.Name, password),
				Host: DatabaseHost(server) + ":5432", Path: "/" + database}).String(), nil
		}
	}
	return "", NotFound("database %q does not exist", database)
}

// DatabaseMetrics, DatabaseRuntime and DatabaseLogs report on a server's service.
func (c *Core) DatabaseMetrics(ctx context.Context, server string) (*AppMetrics, error) {
	if _, err := c.DatabaseServer(server); err != nil {
		return nil, err
	}
	return c.serviceMetrics(ctx, DatabaseHost(server))
}

func (c *Core) DatabaseRuntime(ctx context.Context, server string) (*Runtime, error) {
	if _, err := c.DatabaseServer(server); err != nil {
		return nil, err
	}
	return c.serviceRuntime(ctx, DatabaseHost(server), 1)
}

func (c *Core) DatabaseLogs(ctx context.Context, server string) (string, error) {
	if _, err := c.DatabaseServer(server); err != nil {
		return "", err
	}
	return c.serviceLogs(ctx, DatabaseHost(server))
}

// DeleteDatabaseServer removes a server together with all of its data.
func (c *Core) DeleteDatabaseServer(ctx context.Context, name string) error {
	c.dbMu.Lock()
	defer c.dbMu.Unlock()
	if _, err := c.DatabaseServer(name); err != nil {
		return err
	}
	if err := c.Docker.Remove(ctx, PoolerHost(name)); err != nil {
		return err
	}
	if err := c.Docker.Remove(ctx, DatabaseHost(name)); err != nil {
		return err
	}
	if err := c.Store.DeleteDatabaseServer(name); err != nil {
		return err
	}
	c.removeVolumes(databaseVolume(name))
	return nil
}
