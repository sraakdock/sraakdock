package core

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

func TestGitHubRepoURL(t *testing.T) {
	if got, ok := githubRepo("https://github.com/acme/web.site.git"); !ok || got != "acme/web.site" {
		t.Fatal(got, ok)
	}
	for _, bad := range []string{
		"https://github.com.evil.example/a/b.git", "http://github.com/a/b.git", "https://user@github.com/a/b.git",
		"https://github.com/a/...git", "https://github.com/a/b", "git@github.com:a/b.git",
	} {
		if _, ok := githubRepo(bad); ok {
			t.Error("accepted", bad)
		}
	}
}

func TestGitHubConnectListAndPush(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))

	signedByApp := func(r *http.Request) bool {
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(parts) != 3 {
			return false
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		return rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) == nil
	}
	var scope string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/app-manifests/the-code/conversions":
			reply(map[string]any{"id": 7, "slug": "sraakdock-abc", "name": "sraakdock-abc", "pem": keyPEM, "webhook_secret": "hook", "owner": map[string]string{"login": "acme"}})
		case "/app/installations":
			if !signedByApp(r) {
				w.WriteHeader(401)
				return
			}
			reply([]map[string]int{{"id": 1}})
		case "/repos/acme/web/installation":
			reply(map[string]int{"id": 1})
		case "/app/installations/1/access_tokens":
			b, _ := io.ReadAll(r.Body)
			scope = string(b)
			reply(map[string]string{"token": "installation-token"})
		case "/installation/repositories":
			reply(map[string]any{"repositories": []map[string]any{{"full_name": "acme/web", "private": true, "default_branch": "main"}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.UpdateSettings(func(m *model.Settings) error {
		m.DashboardDomain, m.DashboardSSL = "dock.example.com", true
		return nil
	})
	box, _ := secure.NewBox([]byte("key"))
	c := New(&config.Config{BaseDir: t.TempDir()}, st, nil, box, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.GitHubAPI = fake.URL
	ctx := context.Background()

	m, err := c.ConnectGitHub("acme")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(m.URL)
	if u.Path != "/organizations/acme/settings/apps/new" || !strings.Contains(m.Manifest, "https://dock.example.com/api/v1/github/webhook") {
		t.Fatal(m.URL, m.Manifest)
	}
	if _, err := c.FinishGitHub(ctx, "the-code", "guessed"); err == nil {
		t.Fatal("a wrong state must be refused")
	}
	next, err := c.FinishGitHub(ctx, "the-code", u.Query().Get("state"))
	if err != nil || next != "https://github.com/apps/sraakdock-abc/installations/new" {
		t.Fatal(next, err)
	}
	if _, err := c.FinishGitHub(ctx, "the-code", u.Query().Get("state")); err == nil {
		t.Fatal("a state works only once")
	}
	if s, _ := st.Settings(); strings.Contains(s.GitHub.PrivateKeyEnc, "PRIVATE") || s.GitHub.WebhookSecretEnc == "hook" {
		t.Fatal("credentials must be encrypted")
	}

	repos, err := c.GitHubRepos(ctx)
	if err != nil || !slices.Equal(repos, []GitHubRepo{{"acme/web", true, "main"}}) {
		t.Fatal(repos, err)
	}
	token, err := c.githubCloneToken(ctx, "https://github.com/acme/web.git")
	if err != nil || token != "installation-token" || !strings.Contains(scope, `"repositories":["web"]`) {
		t.Fatal(token, scope, err)
	}

	st.PutApp(&model.App{Name: "web", Git: &model.GitRepo{Repo: "https://github.com/acme/web.git", Branch: "main", GitHub: true}})
	st.PutApp(&model.App{Name: "other", Git: &model.GitRepo{Repo: "https://github.com/acme/web.git", Branch: "dev", GitHub: true}})
	body := []byte(`{"ref":"refs/heads/main","repository":{"full_name":"Acme/Web"}}`)
	mac := hmac.New(sha256.New, []byte("hook"))
	mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if _, err := c.GitHubWebhook("push", "sha256=00", body); err == nil {
		t.Fatal("a bad signature must be refused")
	}
	started, err := c.GitHubWebhook("push", good, body)
	if err != nil || !slices.Equal(started, []string{"web"}) {
		t.Fatal(started, err)
	}
	if again, err := c.GitHubWebhook("push", good, body); err != nil || len(again) != 0 {
		t.Fatal("a waiting build must not be queued twice", again, err)
	}
}
