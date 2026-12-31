package core

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
	"github.com/sraakdock/sraakdock/internal/store"
)

func wildcardCore(t *testing.T) *Core {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := New(&config.Config{BaseDir: t.TempDir()}, st, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := st.PutApp(&model.App{Name: "shop", Domains: []model.Domain{{Domain: "*.example.com", SSL: true}}}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOnDemandOnlyForCoveredNamesAndWithLimits(t *testing.T) {
	c := wildcardCore(t)
	var asked []string
	c.issueOverride = func(_ context.Context, host string) error {
		asked = append(asked, host)
		return errors.New("refused")
	}
	for _, host := range []string{"example.com", "a.b.example.com", "evil.org", "aexample.com"} {
		if c.EnsureCert(context.Background(), host) == nil {
			t.Error(host, "is not covered")
		}
	}
	if len(asked) != 0 {
		t.Fatal("asked for", asked)
	}
	c.EnsureCert(context.Background(), "a.example.com")
	c.EnsureCert(context.Background(), "a.example.com")
	if len(asked) != 1 {
		t.Fatal("a failure must not be retried at once", asked)
	}
	for i := range 30 {
		c.EnsureCert(context.Background(), "n"+strings.Repeat("x", i)+".example.com")
	}
	if len(asked) != onDemandHourly {
		t.Fatal("attempts must be limited, got", len(asked))
	}
}

func TestOnDemandServerCertifiesAndRedirects(t *testing.T) {
	c := wildcardCore(t)
	dir := c.Cfg.Data("letsencrypt", "live", "a.example.com")
	c.issueOverride = func(context.Context, string) error {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a.example.com"},
			DNSNames: []string{"a.example.com"}, NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return err
		}
		k, _ := x509.MarshalECPrivateKey(key)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "fullchain.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
		os.WriteFile(filepath.Join(dir, "privkey.pem"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k}), 0o600)
		// Stop before the proxy reload, which needs Docker.
		return nil
	}
	// The hostname is already listed, so only the certificate is needed.
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("unexpected certificate")
	}
	if err := c.issueOverride(context.Background(), "a.example.com"); err != nil {
		t.Fatal(err)
	}
	a, _ := c.App("shop")
	a.Domains = append(a.Domains, model.Domain{Domain: "a.example.com", SSL: true, Wildcard: "*.example.com"})
	c.Store.PutApp(a)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.ServeOnDemand(ctx, ln)

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "PROXY TCP4 1.2.3.4 5.6.7.8 1000 443\r\n")
	client := tls.Client(conn, &tls.Config{ServerName: "a.example.com", InsecureSkipVerify: true})
	io.WriteString(client, "GET /x?y=1 HTTP/1.1\r\nHost: a.example.com\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 307 || res.Header.Get("Location") != "https://a.example.com/x?y=1" {
		t.Fatal(res.Status, res.Header.Get("Location"))
	}
}

func TestFrontTLSRoutesUncertifiedNames(t *testing.T) {
	files := map[string]string{"nginx.conf": "http {}", "conf.d/a.conf": "listen 443 ssl;"}
	proxy.FrontTLS(files, "sraakdock:3443", []string{"*.example.com"}, []string{"a.example.com"})
	if files["conf.d/a.conf"] != "listen 127.0.0.1:8443 ssl proxy_protocol;" {
		t.Fatal(files["conf.d/a.conf"])
	}
	for _, want := range []string{"*.example.com sraakdock:3443;", "a.example.com 127.0.0.1:8443;", "listen 443;"} {
		if !strings.Contains(files["nginx.conf"], want) {
			t.Error("missing", want)
		}
	}
}
