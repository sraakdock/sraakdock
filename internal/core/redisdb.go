package core

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

// A Redis database is one of its numbered databases together with a user of the
// same name that can select no other. Database 0 belongs to the default user,
// and is where every connection starts, so it is visible to all of them.

const redisDatabases = 64

// redisACL are the rules of a database's user.
func redisACL(number int, password string) []string {
	return []string{"reset", "on", ">" + password, "~*", "&*", "+@all", "-@dangerous",
		// Nothing that reaches into another database.
		"-select", "+select|" + strconv.Itoa(number), "-move", "-copy", "-swapdb", "-function",
		"+info", "+keys", "+flushdb", "+sort", "+sort_ro"}
}

// enableRedisACL restarts a server made before it could keep users.
func (c *Core) enableRedisACL(ctx context.Context, s *model.DatabaseServer, password string) error {
	host := DatabaseHost(s.Name)
	configured := func() bool {
		out, err := redisAt(ctx, host, password, "config", "get", "aclfile")
		return err == nil && out == "aclfile\n/data/users.acl"
	}
	if configured() {
		return nil
	}
	spec, err := c.databaseSpec(s)
	if err != nil {
		return err
	}
	if err := c.Docker.Apply(ctx, spec, ""); err != nil {
		return err
	}
	for range 60 {
		time.Sleep(time.Second)
		if configured() {
			return nil
		}
	}
	return Conflict("Redis is still restarting; try again shortly")
}

// createRedisDatabase adds a numbered database and its user.
func (c *Core) createRedisDatabase(ctx context.Context, s *model.DatabaseServer, name string) error {
	if hasUser(s, name) {
		return Conflict("database %s already exists", name)
	}
	number := 1
	for slices.ContainsFunc(s.Databases, func(d model.Database) bool { return d.Number == number }) {
		number++
	}
	if number >= redisDatabases {
		return Conflict("a Redis server holds up to %d databases", redisDatabases-1)
	}
	admin, err := c.Box.Open(s.PasswordEnc)
	if err != nil {
		return err
	}
	if !c.DatabaseReady(ctx, s) {
		return Conflict("the database server is not ready yet")
	}
	if err := c.enableRedisACL(ctx, s, admin); err != nil {
		return err
	}
	host, password := DatabaseHost(s.Name), secure.Token(16)
	// A database may be left over from an earlier delete that did not finish.
	if _, err := redisAt(ctx, host, admin, "-n", strconv.Itoa(number), "flushdb"); err != nil {
		return err
	}
	if _, err := redisAt(ctx, host, admin, append([]string{"acl", "setuser", name}, redisACL(number, password)...)...); err != nil {
		return err
	}
	if _, err := redisAt(ctx, host, admin, "acl", "save"); err != nil {
		return err
	}
	s.Databases = append(s.Databases, model.Database{Name: name, Owner: name, Number: number})
	s.Users = append(s.Users, model.DatabaseUser{Name: name, PasswordEnc: c.Box.Seal(password)})
	return nil
}

// dropRedisDatabase removes the user, which disconnects it, and its keys.
func (c *Core) dropRedisDatabase(ctx context.Context, s *model.DatabaseServer, i int) error {
	admin, err := c.Box.Open(s.PasswordEnc)
	if err != nil {
		return err
	}
	host, d := DatabaseHost(s.Name), s.Databases[i]
	for _, args := range [][]string{{"acl", "deluser", d.Name}, {"acl", "save"}, {"-n", strconv.Itoa(d.Number), "flushdb"}} {
		if _, err := redisAt(ctx, host, admin, args...); err != nil {
			return err
		}
	}
	s.Databases = slices.Delete(s.Databases, i, i+1)
	s.Users = slices.DeleteFunc(s.Users, func(u model.DatabaseUser) bool { return u.Name == d.Name })
	return nil
}
