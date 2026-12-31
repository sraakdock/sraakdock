package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/core"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
	"gopkg.in/yaml.v3"
)

func testServer(t *testing.T) (http.Handler, *core.Core) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := secure.HashPassword("correct horse")
	st.UpdateSettings(func(m *model.Settings) error { m.PasswordHash = hash; return nil })
	box, _ := secure.NewBox([]byte("key"))
	c := core.New(&config.Config{BaseDir: t.TempDir()}, st, nil, box, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return New(c, fstest.MapFS{"index.html": {Data: []byte("<app>")}}), c
}

func call(h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func login(t *testing.T, h http.Handler) string {
	t.Helper()
	w := call(h, "POST", "/api/v1/auth/login", `{"password":"correct horse"}`, "")
	token, ok := strings.CutPrefix(strings.TrimSpace(w.Body.String()), `{"token":"`)
	if w.Code != 200 || !ok {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return strings.TrimSuffix(token, `"}`)
}

func TestSessions(t *testing.T) {
	h, _ := testServer(t)
	if w := call(h, "GET", "/api/v1/apps", "", ""); w.Code != 401 {
		t.Fatalf("anonymous list: %d", w.Code)
	}
	token := login(t, h)
	if w := call(h, "GET", "/api/v1/apps", "", token); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	call(h, "POST", "/api/v1/auth/logout", "", token)
	if w := call(h, "GET", "/api/v1/apps", "", token); w.Code != 401 {
		t.Fatalf("after logout: %d", w.Code)
	}
}

func TestLoginThrottle(t *testing.T) {
	h, _ := testServer(t)
	for range 5 {
		if w := call(h, "POST", "/api/v1/auth/login", `{"password":"nope"}`, ""); w.Code != 401 {
			t.Fatalf("wrong password: %d", w.Code)
		}
	}
	if w := call(h, "POST", "/api/v1/auth/login", `{"password":"correct horse"}`, ""); w.Code != 429 {
		t.Fatalf("sixth attempt: %d", w.Code)
	}
}

func TestDeployTokenIsPerApp(t *testing.T) {
	h, c := testServer(t)
	c.Store.PutApp(&model.App{Name: "one", DeployToken: "secret-one"})
	c.Store.PutApp(&model.App{Name: "two"})
	for path, want := range map[string]int{"/api/v1/apps/one/builds": 200, "/api/v1/apps/two/builds": 401, "/api/v1/apps/one/logs": 401} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set(appTokenHeader, "secret-one")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
	}
}

func TestDashboardFallback(t *testing.T) {
	h, _ := testServer(t)
	if w := call(h, "GET", "/apps/demo", "", ""); w.Body.String() != "<app>" {
		t.Fatalf("got %q", w.Body)
	}
	if w := call(h, "GET", "/api/v1/nope", "", ""); w.Code != 404 {
		t.Fatalf("unknown endpoint: %d", w.Code)
	}
}

func TestPushedTo(t *testing.T) {
	for body, want := range map[string]bool{
		`{"ref":"refs/heads/main"}`:                      true,
		`{"ref":"refs/heads/dev"}`:                       false,
		`{"push":{"changes":[{"new":{"name":"main"}}]}}`: true,
		`{"push":{"changes":[{"new":null}]}}`:            false,
		``:                                               true,
	} {
		if got := pushedTo([]byte(body), "main"); got != want {
			t.Errorf("%s: got %v", body, got)
		}
	}
}

// Every route must be described in openapi.yaml, and nothing else.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var documented, served []string
	for path, methods := range spec.Paths {
		for m := range methods {
			documented = append(documented, strings.ToUpper(m)+" "+path)
		}
	}
	_, c := testServer(t)
	for _, r := range (&Server{core: c}).routes() {
		served = append(served, r.pattern)
	}
	slices.Sort(documented)
	slices.Sort(served)
	if !slices.Equal(documented, served) {
		t.Errorf("openapi.yaml and routes differ:\ndocumented %v\nserved     %v", documented, served)
	}
}
