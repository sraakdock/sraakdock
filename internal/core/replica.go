package core

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/swarm"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

// A read replica is a second PostgreSQL that follows the first one by
// streaming replication, on another server of the swarm.

const replicaUser, replicaSlot = "replicator", "replica"

// ReplicaHost is the name apps reach a server's read replica by.
func ReplicaHost(server string) string { return "replica-" + server }

// The first start copies the primary; the marker is written once that is done.
const replicaScript = `set -e
if [ ! -f "$PGDATA/.cloned" ]; then
  mkdir -p "$PGDATA"
  until find "$PGDATA" -mindepth 1 -delete && pg_basebackup -h "$PRIMARY" -U replicator -D "$PGDATA" -R -X stream -S replica; do sleep 3; done
  touch "$PGDATA/.cloned"
  chown -R postgres:postgres "$PGDATA"
  chmod 700 "$PGDATA"
fi
exec docker-entrypoint.sh postgres`

// AddReplica starts a read replica of a PostgreSQL server on another node.
func (c *Core) AddReplica(ctx context.Context, server, node string) error {
	node, err := c.databaseNode(ctx, node)
	if err != nil {
		return err
	}
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		if s.Replica != nil {
			return Conflict("%s already has a read replica", server)
		}
		if node == s.NodeID {
			return Invalid("the replica runs on a different server than the primary")
		}
		password := secure.Token(16)
		err := c.psql(ctx, s,
			`DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '`+replicaUser+`') THEN CREATE ROLE `+replicaUser+`; END IF; END $$`,
			`ALTER ROLE `+replicaUser+` WITH REPLICATION LOGIN PASSWORD '`+password+`'`,
			// The slot keeps what the replica has not read yet, up to a limit.
			`SELECT pg_create_physical_replication_slot('`+replicaSlot+`') WHERE NOT EXISTS (SELECT FROM pg_replication_slots WHERE slot_name = '`+replicaSlot+`')`,
			`ALTER SYSTEM SET max_slot_wal_keep_size = '2GB'`,
			`COPY (SELECT 1) TO PROGRAM 'grep -q "^host replication replicator " "$PGDATA/pg_hba.conf" || echo "host replication replicator all scram-sha-256" >> "$PGDATA/pg_hba.conf"'`,
			`SELECT pg_reload_conf()`)
		if err != nil {
			return err
		}
		r := &model.Replica{NodeID: node, Volume: databaseVolume(server) + "-replica-" + secure.Token(4)}
		spec := c.onNode(node, ReplicaHost(server), &swarm.ContainerSpec{
			Image:   "postgres:" + s.Version + "-alpine",
			Command: []string{"sh", "-c", replicaScript},
			Env:     []string{"PRIMARY=" + DatabaseHost(server), "PGPASSWORD=" + password},
			Mounts:  []mount.Mount{{Type: mount.TypeVolume, Source: r.Volume, Target: postgresData(s.Version)}},
		})
		if err := c.Docker.Apply(ctx, spec, ""); err != nil {
			return err
		}
		s.Replica = r
		return nil
	})
}

// RemoveReplica stops a server's read replica and deletes its copy of the data.
func (c *Core) RemoveReplica(ctx context.Context, server string) error {
	return c.editDatabaseServer(server, func(s *model.DatabaseServer) error {
		if s.Replica == nil {
			return NotFound("there is no read replica")
		}
		if err := c.Docker.Remove(ctx, ReplicaHost(server)); err != nil {
			return err
		}
		// A slot nobody reads would keep piling up changes on the primary.
		var err error
		for range 10 {
			if err = c.psql(ctx, s, `SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name = '`+replicaSlot+`'`); err == nil {
				break
			}
			time.Sleep(2 * time.Second)
		}
		if err != nil {
			return err
		}
		c.removeVolumeOn(s.Replica.NodeID, s.Replica.Volume)
		s.Replica = nil
		return nil
	})
}

// ReplicaState reports whether the replica is following, and how many bytes
// it is behind.
func (c *Core) ReplicaState(ctx context.Context, s *model.DatabaseServer) (bool, int64) {
	password, err := c.Box.Open(s.PasswordEnc)
	if err != nil {
		return false, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := psqlAt(ctx, DatabaseHost(s.Name), password,
		`SELECT state, coalesce(pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn), 0)::bigint FROM pg_stat_replication WHERE usename = '`+replicaUser+`' AND state = 'streaming' LIMIT 1`)
	_, lag, found := strings.Cut(out, "|")
	if err != nil || !found {
		return false, 0
	}
	n, _ := strconv.ParseInt(lag, 10, 64)
	return true, max(n, 0)
}

func (c *Core) ReplicaLogs(ctx context.Context, server, instance string) (*docker.ServiceOutput, error) {
	s, err := c.DatabaseServer(server)
	if err != nil {
		return nil, err
	}
	if s.Replica == nil {
		return nil, NotFound("there is no read replica")
	}
	return c.serviceLogs(ctx, ReplicaHost(server), instance)
}
