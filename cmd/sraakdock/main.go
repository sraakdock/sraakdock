// Command sraakdock is the server and its installer.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sraakdock/sraakdock/internal/api"
	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/core"
	"github.com/sraakdock/sraakdock/internal/docker"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
	"github.com/sraakdock/sraakdock/web"
)

const usage = `usage: sraakdock <command>

  install         set up this server (run inside the sraakdock image)
  serve           run the server
  reset-password  set a new admin password and end all sessions
  reset-otp       turn two-factor login off
  version`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve()
	case "install":
		err = install(os.Args[2:])
	case "reset-password":
		err = resetPassword()
	case "reset-otp":
		err = resetOTP()
	case "version":
		fmt.Println(config.Version)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func baseDir() string {
	if d := os.Getenv("SRAAKDOCK_BASE"); d != "" {
		return d
	}
	return "/sraakdock"
}

func open() (*config.Config, *store.Store, error) {
	cfg, err := config.Load(baseDir())
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(cfg.Data(), 0o755); err != nil {
		return nil, nil, err
	}
	st, err := store.Open(cfg.Data("sraakdock.db"))
	return cfg, st, err
}

// bootstrap is what the installer leaves for the first start.
type bootstrap struct {
	RootDomain      string `json:"rootDomain"`
	DashboardDomain string `json:"dashboardDomain"`
	Email           string `json:"email"`
	ACMEStaging     bool   `json:"acmeStaging"`
	SSL             bool   `json:"ssl"`
	PasswordHash    string `json:"passwordHash"`
}

func applyBootstrap(cfg *config.Config, st *store.Store) (*bootstrap, error) {
	raw, err := os.ReadFile(cfg.Data("bootstrap.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b bootstrap
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	err = st.UpdateSettings(func(s *model.Settings) error {
		s.PasswordHash = b.PasswordHash
		s.RootDomain, s.DashboardDomain = b.RootDomain, b.DashboardDomain
		s.Email, s.ACMEStaging = b.Email, b.ACMEStaging
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &b, os.Remove(cfg.Data("bootstrap.json"))
}

func serve() error {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, st, err := open()
	if err != nil {
		return err
	}
	defer st.Close()
	key, err := os.ReadFile(keyPath())
	if err != nil {
		return fmt.Errorf("reading the encryption key: %w", err)
	}
	box, err := secure.NewBox(key)
	if err != nil {
		return err
	}
	d, err := docker.New(cfg.Data("docker-config"))
	if err != nil {
		return err
	}
	boot, err := applyBootstrap(cfg, st)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := core.New(cfg, st, d, box, log)

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           api.New(c, dist),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      11 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	listen := fmt.Sprintf(":%d", config.ControlPort)
	if v := os.Getenv("SRAAKDOCK_LISTEN"); v != "" {
		listen = v
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	if err := c.Start(ctx); err != nil {
		return fmt.Errorf("starting: %w", err)
	}
	if tlsLn, err := net.Listen("tcp", fmt.Sprintf(":%d", config.OnDemandPort)); err != nil {
		// Only certificates for wildcard domains depend on it.
		log.Error("listening for on-demand certificates", "error", err)
	} else {
		go func() {
			if err := c.ServeOnDemand(ctx, tlsLn); err != nil {
				log.Error("serving on-demand certificates", "error", err)
			}
		}()
	}
	if boot != nil && boot.SSL && boot.DashboardDomain != "" {
		go func() {
			if err := c.EnableDashboardSSL(ctx, boot.Email); err != nil {
				log.Error("enabling HTTPS; retry from Settings", "error", err)
			}
		}()
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Info("sraakdock is ready", "version", config.Version, "listen", listen)
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func resetPassword() error {
	_, st, err := open()
	if err != nil {
		return err
	}
	defer st.Close()
	password := secure.Token(12)
	hash, err := secure.HashPassword(password)
	if err != nil {
		return err
	}
	if err := st.UpdateSettings(func(s *model.Settings) error { s.PasswordHash = hash; return nil }); err != nil {
		return err
	}
	if err := st.DeleteAllSessions(); err != nil {
		return err
	}
	fmt.Println("New admin password:", password)
	return nil
}

func resetOTP() error {
	_, st, err := open()
	if err != nil {
		return err
	}
	defer st.Close()
	err = st.UpdateSettings(func(s *model.Settings) error { s.OTPSecretEnc, s.OTPPendingEnc = "", ""; return nil })
	if err == nil {
		fmt.Println("Two-factor login is off.")
	}
	return err
}

func keyPath() string {
	if p := os.Getenv("SRAAKDOCK_KEY_FILE"); p != "" {
		return p
	}
	return "/run/secrets/" + config.KeySecretName
}

func flagSet(name string) *flag.FlagSet {
	return flag.NewFlagSet(name, flag.ContinueOnError)
}
