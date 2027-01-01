package stack

import (
	"slices"
	"strings"
	"testing"
)

const sample = `
version: 1
name: demo
builds: { app: { dockerfile: Dockerfile } }
databases:
  db: { type: postgres, version: "16", database: demo, roles: { api: {}, admin: { superuser: true, memberOf: [api] } } }
  cache: { type: redis, version: "8" }
secrets: { token: {}, keys: { type: ed25519 } }
inputs:
  B: { required: true }
  A: { secret: true }
services:
  web:
    build: app
    command: [web]
    port: 8080
    public: true
    env:
      Z: ${web.publicUrl}
      DB: ${db.url.api}
      R: ${cache.url}
      P: ${secrets.keys.public}
      S: ${secrets.keys.seed}
      M: ${inputs.B}-$$x
`

func TestParse(t *testing.T) {
	s, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	web := s.Services.Values["web"]
	if !slices.Equal(web.Env.Keys, []string{"Z", "DB", "R", "P", "S", "M"}) || !slices.Equal(s.Inputs.Keys, []string{"B", "A"}) {
		t.Fatal("order is lost", web.Env.Keys, s.Inputs.Keys)
	}
	for k, want := range map[string]bool{"Z": false, "DB": true, "R": true, "P": false, "S": true, "M": false} {
		if s.IsSecret(web.Env.Values[k]) != want {
			t.Error("secret", k)
		}
	}
	if got := Expand(web.Env.Values["M"], func(r string) string { return "<" + r + ">" }); got != "<inputs.B>-$x" {
		t.Error(got)
	}
	if m := s.Missing("web", nil); !slices.Equal(m, []string{"B"}) {
		t.Error(m)
	}
}

func TestRejects(t *testing.T) {
	for name, change := range map[string][2]string{
		"unknown service": {"${web.publicUrl}", "${nope.url}"},
		"unknown role":    {"${db.url.api}", "${db.url.nope}"},
		"url needs role":  {"${db.url.api}", "${db.url}"},
		"no source":       {"build: app\n", "\n"},
		"unknown field":   {"command: [web]", "comand: [web]"},
		"escaping file":   {"dockerfile: Dockerfile", "dockerfile: ../x"},
		"version":         {"version: 1\n", "version: 2\n"},
	} {
		changed := strings.Replace(sample, change[0], change[1], 1)
		if _, err := Parse([]byte(changed)); err == nil || changed == sample {
			t.Error("accepted:", name)
		}
	}
}
