// Package proxy renders the nginx configuration and reloads nginx safely.
package proxy

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

var (
	//go:embed templates/base.conf.tmpl
	BaseTemplate string
	//go:embed templates/root.conf.tmpl
	RootTemplate string
	//go:embed templates/app.conf.tmpl
	AppTemplate string
	//go:embed templates/registry.conf.tmpl
	RegistryTemplate string
)

type Base struct{ ConfDir string }

type Root struct {
	Domain, Upstream, WebRoot, CertPath, KeyPath string
	SSL, ForceSSL                                bool
}

type Registry struct {
	Domain, Upstream, WebRoot, CertPath, KeyPath string
}

type Server struct {
	Domain, CertPath, KeyPath, RedirectTo string
	SSL, ForceSSL                         bool
}

type App struct {
	Name, Upstream, WebRoot, AuthFile string
	RedirectCode                      int
	Websocket                         bool
	Servers                           []Server
	CORS                              *CORS
}

// CORS holds checked values that are written into the config as they are.
type CORS struct {
	Pattern                  string // matches the allowed origins
	AnyOrigin, Credentials   bool
	Methods, Headers, Expose string
	MaxAge                   int
}

func Render(tmpl string, data any) (string, error) {
	t, err := template.New("nginx").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("nginx template: %w", err)
	}
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("nginx template: %w", err)
	}
	return b.String(), nil
}

// Runner tests and reloads the running nginx.
type Runner interface {
	Test(ctx context.Context) error
	Reload(ctx context.Context) error
}

// Unchanged reports whether dir already holds exactly these files.
func Unchanged(dir string, files map[string]string) (bool, error) {
	old, err := snapshot(dir)
	return err == nil && maps.Equal(old, files), err
}

// Apply makes dir/nginx.conf and dir/conf.d match files (paths relative to dir).
// If nginx rejects the result, the previous files are restored.
func Apply(ctx context.Context, dir string, files map[string]string, run Runner) error {
	old, err := snapshot(dir)
	if err != nil {
		return err
	}
	if err := write(dir, files, old); err != nil {
		return err
	}
	if err := run.Test(ctx); err != nil {
		if restoreErr := write(dir, old, files); restoreErr != nil {
			return fmt.Errorf("%w (restoring the previous config also failed: %v)", err, restoreErr)
		}
		return fmt.Errorf("nginx rejected the configuration: %w", err)
	}
	return run.Reload(ctx)
}

func snapshot(dir string) (map[string]string, error) {
	out := map[string]string{}
	paths, err := filepath.Glob(filepath.Join(dir, "conf.d", "*.conf"))
	if err != nil {
		return nil, err
	}
	for _, p := range append(paths, filepath.Join(dir, "nginx.conf")) {
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(b)
	}
	return out, nil
}

func write(dir string, files, previous map[string]string) error {
	for name := range previous {
		if _, keep := files[name]; !keep {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
