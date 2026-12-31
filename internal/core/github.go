package core

// GitHub is connected through a GitHub App that each installation registers for
// itself with the manifest flow. The app's private key mints short lived tokens
// to list and clone the repositories the user picked, and GitHub sends the
// app's push events to one webhook.

import (
	"bytes"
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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

const githubAPI = "https://api.github.com"

var (
	githubRepoRe = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9_.-]+)\.git$`)
	githubOrgRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
)

// githubRepo returns the owner/name of a GitHub clone URL.
func githubRepo(repo string) (string, bool) {
	m := githubRepoRe.FindStringSubmatch(repo)
	if m == nil || m[2] == "." || m[2] == ".." {
		return "", false
	}
	return m[1] + "/" + m[2], true
}

type GitHubStatus struct {
	Connected bool   `json:"connected"`
	Ready     bool   `json:"ready"` // the dashboard has HTTPS, which connecting needs
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	URL       string `json:"url"`
	// InstallURL is where repositories are chosen.
	InstallURL string `json:"installUrl"`
}

func (c *Core) GitHubStatus() (*GitHubStatus, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	st := &GitHubStatus{Ready: s.DashboardSSL}
	if g := s.GitHub; g != nil {
		st.Connected, st.Name, st.Owner, st.URL = true, g.Name, g.Owner, g.URL
		st.InstallURL = installURL(g.Slug)
	}
	return st, nil
}

func installURL(slug string) string {
	return "https://github.com/apps/" + url.PathEscape(slug) + "/installations/new"
}

// GitHubManifest is submitted by the browser to GitHub to register the app.
type GitHubManifest struct {
	URL      string `json:"url"`
	Manifest string `json:"manifest"`
}

// ConnectGitHub starts registering an app, for a user or an organization.
func (c *Core) ConnectGitHub(org string) (*GitHubManifest, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	if s.GitHub != nil {
		return nil, Conflict("GitHub is already connected")
	}
	if !s.DashboardSSL {
		return nil, Invalid("enable HTTPS on the dashboard first")
	}
	target := "https://github.com/settings/apps/new"
	if org = strings.TrimSpace(org); org != "" {
		if !githubOrgRe.MatchString(org) {
			return nil, Invalid("invalid organization name")
		}
		target = "https://github.com/organizations/" + org + "/settings/apps/new"
	}
	base := "https://" + s.DashboardDomain
	suffix := make([]byte, 3)
	rand.Read(suffix)
	manifest, err := json.Marshal(map[string]any{
		"name":                "sraakdock-" + hex.EncodeToString(suffix),
		"url":                 base,
		"hook_attributes":     map[string]any{"url": base + "/api/v1/github/webhook", "active": true},
		"redirect_url":        base + "/api/v1/github/callback",
		"setup_url":           base + "/system",
		"setup_on_update":     true,
		"public":              false,
		"default_permissions": map[string]string{"contents": "read", "metadata": "read"},
		"default_events":      []string{"push"},
	})
	if err != nil {
		return nil, err
	}
	// The state ties GitHub's answer to this request, once, for a short time.
	state := secure.Token(24)
	c.githubMu.Lock()
	c.githubState, c.githubStateUntil = state, time.Now().Add(15*time.Minute)
	c.githubMu.Unlock()
	return &GitHubManifest{URL: target + "?state=" + url.QueryEscape(state), Manifest: string(manifest)}, nil
}

// FinishGitHub exchanges the code GitHub sent back for the app's credentials
// and returns where to choose repositories.
func (c *Core) FinishGitHub(ctx context.Context, code, state string) (string, error) {
	c.githubMu.Lock()
	ok := c.githubState != "" && secure.Equal(c.githubState, state) && time.Now().Before(c.githubStateUntil)
	if ok {
		c.githubState = ""
	}
	c.githubMu.Unlock()
	if !ok || code == "" {
		return "", Invalid("this GitHub link has expired; connect again")
	}
	var app struct {
		ID            int64  `json:"id"`
		Slug          string `json:"slug"`
		Name          string `json:"name"`
		URL           string `json:"html_url"`
		PEM           string `json:"pem"`
		WebhookSecret string `json:"webhook_secret"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	if err := c.github(ctx, "POST", "/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &app); err != nil {
		return "", err
	}
	if app.ID == 0 || app.PEM == "" || app.WebhookSecret == "" {
		return "", errors.New("GitHub returned an incomplete app")
	}
	err := c.Store.UpdateSettings(func(m *model.Settings) error {
		m.GitHub = &model.GitHubApp{
			ID: app.ID, Slug: app.Slug, Name: app.Name, Owner: app.Owner.Login, URL: app.URL,
			PrivateKeyEnc: c.Box.Seal(app.PEM), WebhookSecretEnc: c.Box.Seal(app.WebhookSecret),
		}
		return nil
	})
	return installURL(app.Slug), err
}

// DisconnectGitHub forgets the app's credentials. The app itself stays on
// GitHub until it is deleted there.
func (c *Core) DisconnectGitHub() error {
	return c.Store.UpdateSettings(func(m *model.Settings) error {
		m.GitHub = nil
		return nil
	})
}

func (c *Core) githubApp() (*model.GitHubApp, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	if s.GitHub == nil {
		return nil, Invalid("GitHub is not connected")
	}
	return s.GitHub, nil
}

// appJWT signs the token that authenticates as the app itself.
func (c *Core) appJWT(g *model.GitHubApp) (string, error) {
	plain, err := c.Box.Open(g.PrivateKeyEnc)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode([]byte(plain))
	if block == nil {
		return "", errors.New("the GitHub app key is not PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	enc := base64.RawURLEncoding.EncodeToString
	signed := enc([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." +
		enc(fmt.Appendf(nil, `{"iat":%d,"exp":%d,"iss":"%d"}`, now-60, now+540, g.ID))
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signed + "." + enc(sig), nil
}

// github calls the GitHub REST API.
func (c *Core) github(ctx context.Context, method, path, token string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, or(c.GitHubAPI, githubAPI)+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "sraakdock")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return Invalid("could not reach GitHub: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e)
		return Invalid("GitHub refused the request (%d): %s", res.StatusCode, e.Message)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

func (c *Core) installationToken(ctx context.Context, jwt string, id int64, scope any) (string, error) {
	var t struct {
		Token string `json:"token"`
	}
	err := c.github(ctx, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", id), jwt, scope, &t)
	return t.Token, err
}

type GitHubRepo struct {
	FullName      string `json:"fullName"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"defaultBranch"`
}

const githubPages = 20

// GitHubRepos lists the repositories the app was given access to.
func (c *Core) GitHubRepos(ctx context.Context) ([]GitHubRepo, error) {
	g, err := c.githubApp()
	if err != nil {
		return nil, err
	}
	jwt, err := c.appJWT(g)
	if err != nil {
		return nil, err
	}
	var installations []int64
	for page := 1; page <= githubPages; page++ {
		var list []struct {
			ID int64 `json:"id"`
		}
		if err := c.github(ctx, "GET", fmt.Sprintf("/app/installations?per_page=100&page=%d", page), jwt, nil, &list); err != nil {
			return nil, err
		}
		for _, i := range list {
			installations = append(installations, i.ID)
		}
		if len(list) < 100 {
			break
		}
	}
	repos := []GitHubRepo{}
	for _, id := range installations {
		token, err := c.installationToken(ctx, jwt, id, nil)
		if err != nil {
			return nil, err
		}
		for page := 1; page <= githubPages; page++ {
			var res struct {
				Repositories []struct {
					FullName      string `json:"full_name"`
					Private       bool   `json:"private"`
					DefaultBranch string `json:"default_branch"`
				} `json:"repositories"`
			}
			if err := c.github(ctx, "GET", fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), token, nil, &res); err != nil {
				return nil, err
			}
			for _, r := range res.Repositories {
				repos = append(repos, GitHubRepo{r.FullName, r.Private, r.DefaultBranch})
			}
			if len(res.Repositories) < 100 {
				break
			}
		}
	}
	slices.SortFunc(repos, func(a, b GitHubRepo) int {
		return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName))
	})
	return repos, nil
}

// githubCloneToken returns a token that can only read this one repository.
func (c *Core) githubCloneToken(ctx context.Context, repo string) (string, error) {
	full, ok := githubRepo(repo)
	if !ok {
		return "", Invalid("not a GitHub repository URL")
	}
	g, err := c.githubApp()
	if err != nil {
		return "", err
	}
	jwt, err := c.appJWT(g)
	if err != nil {
		return "", err
	}
	var i struct {
		ID int64 `json:"id"`
	}
	if err := c.github(ctx, "GET", "/repos/"+full+"/installation", jwt, nil, &i); err != nil {
		return "", fmt.Errorf("the GitHub app has no access to %s: %w", full, err)
	}
	_, name, _ := strings.Cut(full, "/")
	return c.installationToken(ctx, jwt, i.ID, map[string]any{"repositories": []string{name}, "permissions": map[string]string{"contents": "read"}})
}

// GitHubWebhook verifies an event from GitHub and builds every app that follows
// the pushed branch. It returns the names of the apps.
func (c *Core) GitHubWebhook(event, signature string, body []byte) ([]string, error) {
	g, err := c.githubApp()
	if err != nil {
		return nil, &Error{Status: http.StatusUnauthorized, Message: "invalid webhook"}
	}
	secret, err := c.Box.Open(g.WebhookSecretEnc)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal([]byte(signature), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
		return nil, &Error{Status: http.StatusUnauthorized, Message: "invalid webhook"}
	}
	if event != "push" {
		return nil, nil
	}
	var push struct {
		Ref        string `json:"ref"`
		Deleted    bool   `json:"deleted"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &push); err != nil {
		return nil, Invalid("invalid push event")
	}
	branch, ok := strings.CutPrefix(push.Ref, "refs/heads/")
	if !ok || push.Deleted {
		return nil, nil
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return nil, err
	}
	var started []string
	for _, a := range apps {
		if a.Git == nil || !a.Git.GitHub || a.Git.Branch != branch {
			continue
		}
		if full, ok := githubRepo(a.Git.Repo); !ok || !strings.EqualFold(full, push.Repository.FullName) {
			continue
		}
		builds, err := c.Store.Builds(a.Name)
		if err != nil {
			return started, err
		}
		// A build that has not started yet will already clone this commit.
		if slices.ContainsFunc(builds, func(b *model.Build) bool { return b.Status == model.BuildQueued && b.Source.Type == model.SourceGit }) {
			continue
		}
		if _, err := c.Deploy(a.Name, model.Source{Type: model.SourceGit}); err != nil {
			return started, err
		}
		started = append(started, a.Name)
	}
	return started, nil
}
