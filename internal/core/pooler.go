package core

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/swarm"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
)

// PgBouncer runs from sraakdock's own image, which includes it. It passes every
// database name on to PostgreSQL and looks users up there (auth_query), so new
// databases and users work through it without any change.

// PoolerPort is where PgBouncer listens.
const PoolerPort = 6432

// PoolerHost is the name apps reach a server's PgBouncer by.
func PoolerHost(server string) string { return "pool-" + server }

// DefaultPooler is what PgBouncer starts with.
var DefaultPooler = model.Pooler{PoolMode: "transaction", MaxClientConn: 200, DefaultPoolSize: 20}

// Settings that sraakdock relies on, or that would change who may connect.
var reservedPoolerKeys = []string{
	"admin_users", "auth_dbname", "auth_file", "auth_hba_file", "auth_ident_file", "auth_query",
	"auth_type", "auth_user", "listen_addr", "listen_port", "logfile", "pidfile",
	"stats_users", "unix_socket_dir", "user",
	// Handled by their own fields.
	"pool_mode", "max_client_conn", "default_pool_size", "min_pool_size", "reserve_pool_size", "max_db_connections",
}

var poolerLine = regexp.MustCompile(`^([a-z0-9_]+)\s*=\s*([^\r\n\[\]%]*)$`)

func validatePooler(p model.Pooler) error {
	if !slices.Contains([]string{"session", "transaction", "statement"}, p.PoolMode) {
		return Invalid("the pool mode is session, transaction or statement")
	}
	for name, v := range map[string]int{
		"max client connections": p.MaxClientConn, "default pool size": p.DefaultPoolSize,
	} {
		if v < 1 || v > 100000 {
			return Invalid("%s must be between 1 and 100000", name)
		}
	}
	for name, v := range map[string]int{
		"min pool size": p.MinPoolSize, "reserve pool size": p.ReservePoolSize, "max database connections": p.MaxDBConnections,
	} {
		if v < 0 || v > 100000 {
			return Invalid("%s must be between 0 and 100000", name)
		}
	}
	for _, line := range strings.Split(p.Extra, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		m := poolerLine.FindStringSubmatch(line)
		if m == nil {
			return Invalid("write each extra setting as name = value: %q", line)
		}
		if slices.Contains(reservedPoolerKeys, m[1]) {
			return Invalid("%s cannot be set as an extra setting", m[1])
		}
	}
	return nil
}

func poolerConfig(server string, p model.Pooler) string {
	return fmt.Sprintf(`[databases]
* = host=%s port=5432

[pgbouncer]
listen_addr = 0.0.0.0
listen_port = %d
unix_socket_dir =
auth_type = scram-sha-256
auth_file = /tmp/userlist.txt
auth_user = postgres
auth_dbname = postgres
auth_query = SELECT usename, passwd FROM pg_shadow WHERE usename=$1
ignore_startup_parameters = extra_float_digits
max_prepared_statements = 200
pool_mode = %s
max_client_conn = %d
default_pool_size = %d
min_pool_size = %d
reserve_pool_size = %d
max_db_connections = %d
%s
`, DatabaseHost(server), PoolerPort, p.PoolMode, p.MaxClientConn, p.DefaultPoolSize,
		p.MinPoolSize, p.ReservePoolSize, p.MaxDBConnections, strings.ReplaceAll(p.Extra, "\r", ""))
}

// SetPooler turns PgBouncer on for a server, or changes its settings.
func (c *Core) SetPooler(ctx context.Context, server string, p model.Pooler) error {
	if err := validatePooler(p); err != nil {
		return err
	}
	// The image sraakdock itself runs from, which is on this server.
	self, err := c.Docker.Service(ctx, config.ControlService)
	if err != nil {
		return err
	}
	if self == nil {
		return Conflict("cannot find the sraakdock service")
	}
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		password, err := c.Box.Open(s.PasswordEnc)
		if err != nil {
			return err
		}
		spec := c.infraSpec(PoolerHost(server), &swarm.ContainerSpec{
			Image:   self.Spec.TaskTemplate.ContainerSpec.Image,
			User:    "nobody",
			Command: []string{"/bin/sh", "-c", `printf '%s' "$PGBOUNCER_INI" > /tmp/pgbouncer.ini && printf '%s' "$PGBOUNCER_USERS" > /tmp/userlist.txt && exec pgbouncer /tmp/pgbouncer.ini`},
			Env: []string{
				"PGBOUNCER_INI=" + poolerConfig(server, p),
				`PGBOUNCER_USERS="postgres" "` + password + `"` + "\n",
			},
		})
		// Nothing is published on the host, so the new one can start first.
		spec.UpdateConfig = &swarm.UpdateConfig{Order: swarm.UpdateOrderStartFirst}
		if err := c.Docker.Apply(ctx, spec, ""); err != nil {
			return err
		}
		s.Pooler = &p
		return nil
	})
}

// RemovePooler turns PgBouncer off.
func (c *Core) RemovePooler(ctx context.Context, server string) error {
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		if err := c.Docker.Remove(ctx, PoolerHost(server)); err != nil {
			return err
		}
		s.Pooler = nil
		return nil
	})
}

// PoolerReady reports whether PgBouncer is listening.
func (c *Core) PoolerReady(ctx context.Context, server string) bool {
	_, err := c.Docker.Exec(ctx, PoolerHost(server), "sh", "-c", fmt.Sprintf("netstat -ltn | grep -q ':%d '", PoolerPort))
	return err == nil
}

func (c *Core) PoolerLogs(ctx context.Context, server, instance string) (*docker.ServiceOutput, error) {
	s, err := c.DatabaseServer(server)
	if err != nil {
		return nil, err
	}
	if s.Pooler == nil {
		return nil, NotFound("PgBouncer is not enabled")
	}
	return c.serviceLogs(ctx, PoolerHost(server), instance)
}
