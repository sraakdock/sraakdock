// Package proxy renders the nginx configuration and reloads nginx safely.
package proxy

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	SSL, ForceSSL, Wildcard               bool
}

type App struct {
	Name, Upstream, WebRoot, AuthFile string
	RedirectCode                      int
	Websocket                         bool
	Servers                           []Server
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

// FrontTLS puts a TLS router on port 443, for certificates issued on demand:
// hostnames under a wildcard that have no certificate yet (all but local) go to
// issuer, everything else to nginx itself.
func FrontTLS(files map[string]string, issuer string, wildcards, local []string) {
	for name, content := range files {
		files[name] = strings.ReplaceAll(content, "listen 443 ssl", "listen 127.0.0.1:8443 ssl proxy_protocol")
	}
	files["conf.d/00-front.conf"] = "set_real_ip_from 127.0.0.1;\nreal_ip_header proxy_protocol;\n"

	var b strings.Builder
	b.WriteString("\nstream {\n    resolver 127.0.0.11 valid=10s;\n    map_hash_bucket_size 128;\n" +
		"    map $ssl_preread_server_name $sraakdock_tls {\n        hostnames;\n        default 127.0.0.1:8443;\n")
	slices.Sort(wildcards)
	slices.Sort(local)
	for _, w := range wildcards {
		fmt.Fprintf(&b, "        %s %s;\n", w, issuer)
	}
	// An exact name wins over a wildcard.
	for _, d := range local {
		fmt.Fprintf(&b, "        %s 127.0.0.1:8443;\n", d)
	}
	b.WriteString("    }\n    server {\n        listen 443;\n        ssl_preread on;\n        proxy_protocol on;\n" +
		"        proxy_timeout 20m;\n        proxy_pass $sraakdock_tls;\n    }\n}\n")
	files["nginx.conf"] += b.String()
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
