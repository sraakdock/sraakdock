package core

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

// First-time setup has two steps. The domains are entered on the setup port,
// over plain HTTP. The password is set on the dashboard once it has HTTPS.
// Both need the code from the installer, so that nobody else can claim a new
// server. The setup is over once there is a password.

// SetupState is what a visitor without a session may know.
type SetupState struct {
	Needed bool `json:"needed"`
	// URL is the HTTPS dashboard, once it exists.
	URL string `json:"url"`
}

var setupRunning atomic.Bool

func (c *Core) dashboardURL(domain string) string {
	url := "https://" + domain
	if c.Cfg.HTTPSPort != 443 {
		url += ":" + strconv.Itoa(c.Cfg.HTTPSPort)
	}
	return url
}

func (c *Core) SetupState() (SetupState, error) {
	s, err := c.settings()
	if err != nil || s.PasswordHash != "" {
		return SetupState{}, err
	}
	st := SetupState{Needed: true}
	if s.DashboardSSL {
		st.URL = c.dashboardURL(s.DashboardDomain)
	}
	return st, nil
}

func checkSetupCode(s *model.Settings, code string) error {
	if s.PasswordHash != "" {
		return Conflict("setup is already complete")
	}
	if s.SetupCodeHash == "" || !secure.Equal(secure.Hash(strings.TrimSpace(code)), s.SetupCodeHash) {
		return Invalid("wrong setup code; use the link the installer printed")
	}
	return nil
}

// SetupDomains checks the DNS records, moves the dashboard to its domain with
// HTTPS and then closes the setup port. It returns the dashboard's address.
func (c *Core) SetupDomains(ctx context.Context, code, root, dashboard, email string) (string, error) {
	s, err := c.settings()
	if err != nil {
		return "", err
	}
	if err := checkSetupCode(&s, code); err != nil {
		return "", err
	}
	if s.DashboardSSL {
		return "", Conflict("the domains are already set up")
	}
	if root, err = cleanDomain(root); err != nil {
		return "", err
	}
	if strings.TrimSpace(dashboard) == "" {
		dashboard = "dock." + root
	}
	if dashboard, err = cleanDomain(dashboard); err != nil {
		return "", err
	}
	if !setupRunning.CompareAndSwap(false, true) {
		return "", Conflict("setup is already running")
	}
	defer setupRunning.Store(false)

	// A made-up name shows whether the wildcard record is in place.
	if err := c.verifyDomain(ctx, "check-"+secure.Token(4)+"."+root); err != nil {
		return "", Invalid("the *.%s record is not working: %v", root, err)
	}
	if err := c.verifyDomain(ctx, dashboard); err != nil {
		return "", err
	}
	if err := c.SetRootDomain(ctx, root, dashboard, false); err != nil {
		return "", err
	}
	if err := c.EnableDashboardSSL(ctx, email); err != nil {
		return "", err
	}
	// The restart would cut off this response, so it waits a moment.
	go func() {
		time.Sleep(2 * time.Second)
		if err := c.closeSetupPort(context.Background()); err != nil {
			c.Log.Error("closing the setup port", "error", err)
		}
	}()
	return c.dashboardURL(dashboard), nil
}

// SetupPassword sets the first password, which ends the setup.
func (c *Core) SetupPassword(code, password string) error {
	if len(password) < 8 || len(password) > secure.MaxPassword {
		return Invalid("the password must be 8 to %d characters", secure.MaxPassword)
	}
	hash, err := secure.HashPassword(password)
	if err != nil {
		return err
	}
	return c.Store.UpdateSettings(func(s *model.Settings) error {
		if err := checkSetupCode(s, code); err != nil {
			return err
		}
		if !s.DashboardSSL {
			return Conflict("set up the domains first")
		}
		s.PasswordHash, s.SetupCodeHash = hash, ""
		return nil
	})
}

// closeSetupPort redeploys sraakdock without its published port, leaving the
// proxy as the only way in.
func (c *Core) closeSetupPort(ctx context.Context) error {
	cur, err := c.Docker.Service(ctx, config.ControlService)
	if err != nil || cur == nil || cur.Spec.EndpointSpec == nil || len(cur.Spec.EndpointSpec.Ports) == 0 {
		return err
	}
	c.Log.Info("closing the setup port")
	spec := cur.Spec
	spec.EndpointSpec = nil
	return c.Docker.Apply(ctx, spec, "")
}
