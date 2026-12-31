package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/store"
)

func TestParseInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{"60s": time.Minute, "1m": time.Minute, "10m": 10 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour} {
		if got, err := parseInterval(in); err != nil || got != want {
			t.Error(in, got, err)
		}
	}
	for _, in := range []string{"", "5s", "60", "1w", "1h30m", "-1m", "31d", "0m"} {
		if _, err := parseInterval(in); err == nil {
			t.Error(in, "must be refused")
		}
	}
}

func TestDynamicDomainsSyncAndCertify(t *testing.T) {
	answer, status := `["a.example.com", "B.example.com", "a.example.com", "taken.example.com", "bad_name", "nodns.example.com"]`, 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/domains" {
			t.Error("path", r.URL.Path)
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := New(&config.Config{BaseDir: t.TempDir()}, st, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.appBase = func(*model.App) string { return srv.URL }
	c.proxyOverride = func() error { return nil }
	c.verifyOverride = func(_ context.Context, d string) error {
		if d == "nodns.example.com" {
			return errors.New("no DNS record")
		}
		return nil
	}
	issued := make(chan string, 20)
	c.issueOverride = func(_ context.Context, d string) error { issued <- d; return nil }
	st.PutApp(&model.App{Name: "other", Domains: []model.Domain{{Domain: "taken.example.com"}}})
	st.PutApp(&model.App{Name: "shop", Domains: []model.Domain{{Domain: "hand.example.com"}},
		DynamicDomains: model.DynamicDomains{Enabled: true, Path: "/domains", Interval: "1m"}})

	wait := func() *DynamicStatus {
		t.Helper()
		if _, err := c.FetchDynamicDomains(context.Background(), "shop"); err != nil {
			t.Fatal(err)
		}
		for range 200 {
			c.dynamic.mu.Lock()
			busy := c.dynamic.apps["shop"].certifying
			c.dynamic.mu.Unlock()
			if !busy {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		s, _ := c.DynamicDomainStatus("shop")
		return s
	}
	s := wait()
	if len(s.Domains) != 3 || !s.Domains[0].SSL || !s.Domains[1].SSL || s.Domains[1].Domain != "b.example.com" {
		t.Fatalf("%+v", s)
	}
	if d := s.Domains[2]; d.SSL || d.Error != "no DNS record" {
		t.Fatalf("a domain without DNS must wait: %+v", d)
	}
	if s.Error == "" || len(issued) != 2 {
		t.Fatal("skipped entries are reported and only verified names certified", s.Error, len(issued))
	}

	// A broken answer keeps the list; a shorter one removes what is gone.
	status = 500
	if s = wait(); len(s.Domains) != 3 || s.Error == "" {
		t.Fatalf("%+v", s)
	}
	status, answer = 200, `{"nope":1}`
	if s = wait(); len(s.Domains) != 3 || s.Error == "" {
		t.Fatalf("%+v", s)
	}
	answer = `["a.example.com"]`
	if s = wait(); len(s.Domains) != 1 || s.Error != "" || len(issued) != 2 {
		t.Fatalf("%+v", s)
	}
	a, _ := c.App("shop")
	if len(a.Domains) != 2 || a.Domains[0].Domain != "hand.example.com" {
		t.Fatal("domains added by hand must stay", a.Domains)
	}
}
