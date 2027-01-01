package core

import (
	"context"

	"github.com/sraakdock/sraakdock/internal/config"
)

// Restarting replaces a service's containers. Nothing is rebuilt and no setting
// changes.

// RestartApp replaces every instance of an app.
func (c *Core) RestartApp(ctx context.Context, name string) error {
	a, err := c.App(name)
	if err != nil {
		return err
	}
	if a.InstanceCount == 0 {
		return Invalid("the app has no instances to restart")
	}
	return c.Docker.Restart(ctx, config.AppPrefix+name)
}

// RestartDatabase restarts a database server. Its replica and PgBouncer keep
// running and reconnect.
func (c *Core) RestartDatabase(ctx context.Context, server string) error {
	if _, err := c.DatabaseServer(server); err != nil {
		return err
	}
	return c.Docker.Restart(ctx, DatabaseHost(server))
}
