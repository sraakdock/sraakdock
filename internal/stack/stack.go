// Package stack reads sd.yaml, which describes the services of an application,
// the databases they need and the values they share.
package stack

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// File is the name looked for at the root of a repository.
const File = "sd.yaml"

// Map is a mapping that remembers the order it was written in.
type Map[T any] struct {
	Keys   []string
	Values map[string]T
}

func (m *Map[T]) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a mapping", n.Line)
	}
	m.Values = map[string]T{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i].Value
		var v T
		if err := strict(n.Content[i+1], &v); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		if _, ok := m.Values[k]; ok {
			return fmt.Errorf("line %d: %q is written twice", n.Content[i].Line, k)
		}
		m.Keys, m.Values[k] = append(m.Keys, k), v
	}
	return nil
}

// strict decodes a node, rejecting fields that do not exist. Node.Decode would
// ignore them.
func strict(n *yaml.Node, v any) error {
	b, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	return dec.Decode(v)
}

type Stack struct {
	Version     int           `yaml:"version"`
	Name        string        `yaml:"name"`
	Description string        `yaml:"description"`
	Builds      Map[Build]    `yaml:"builds"`
	Databases   Map[Database] `yaml:"databases"`
	Secrets     Map[Secret]   `yaml:"secrets"`
	Inputs      Map[Input]    `yaml:"inputs"`
	Services    Map[*Service] `yaml:"services"`
}

type Build struct {
	Dockerfile string `yaml:"dockerfile"`
}

type Database struct {
	Type    string `yaml:"type"`
	Version string `yaml:"version"` // the oldest that will do
	// PostgreSQL only: the database, and logins that may create schemas in it.
	// Without roles there is one login, which owns the database.
	Database string    `yaml:"database"`
	Roles    Map[Role] `yaml:"roles"`
}

type Role struct {
	Superuser  bool     `yaml:"superuser"`
	CreateRole bool     `yaml:"createRole"`
	MemberOf   []string `yaml:"memberOf"`
}

type Secret struct {
	Type string `yaml:"type"` // empty for a random string, or ed25519
}

type Input struct {
	Required bool   `yaml:"required"`
	Default  string `yaml:"default"`
	Secret   bool   `yaml:"secret"`
}

type Service struct {
	Image     string      `yaml:"image"`
	Build     string      `yaml:"build"`
	Command   []string    `yaml:"command"`
	Port      uint32      `yaml:"port"`
	Public    Public      `yaml:"public"`
	Instances *uint64     `yaml:"instances"`
	Volumes   Map[string] `yaml:"volumes"` // name: path in the container
	Env       Map[string] `yaml:"env"`
}

// Public says whether a service gets a domain: true, false or optional.
type Public string

const (
	Private  Public = ""
	Exposed  Public = "true"
	Optional Public = "optional"
)

func (p *Public) UnmarshalYAML(n *yaml.Node) error {
	switch n.Value {
	case "true":
		*p = Exposed
	case "false":
		*p = Private
	case "optional":
		*p = Optional
	default:
		return fmt.Errorf("line %d: public is true, false or optional", n.Line)
	}
	return nil
}

var (
	nameRe = regexp.MustCompile(`^[a-z](-?[a-z0-9])*$`)
	dbRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	envRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	volRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	refRe  = regexp.MustCompile(`\$\$|\$\{([^}]*)\}`)
)

// Parse reads and checks a definition.
func Parse(data []byte) (*Stack, error) {
	if len(data) > 256<<10 {
		return nil, fmt.Errorf("%s is too large", File)
	}
	var s Stack
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	return &s, s.check()
}

func (s *Stack) check() error {
	if s.Version != 1 {
		return fmt.Errorf("version must be 1")
	}
	if !nameRe.MatchString(s.Name) || len(s.Name) > 30 {
		return fmt.Errorf("name must be lower case letters, digits and hyphens, up to 30")
	}
	if len(s.Services.Keys) == 0 || len(s.Services.Keys) > 40 {
		return fmt.Errorf("define between 1 and 40 services")
	}
	for _, n := range s.Builds.Keys {
		if f := s.Builds.Values[n].Dockerfile; f != "" && !filepath.IsLocal(f) {
			return fmt.Errorf("build %s: the Dockerfile must be inside the repository", n)
		}
	}
	for _, n := range s.Databases.Keys {
		d := s.Databases.Values[n]
		switch {
		case !nameRe.MatchString(n) || len(n) > 20:
			return fmt.Errorf("database %s: invalid name", n)
		case d.Type != "postgres" && d.Type != "redis":
			return fmt.Errorf("database %s: type must be postgres or redis", n)
		case d.Database != "" && !dbRe.MatchString(d.Database):
			return fmt.Errorf("database %s: invalid database name", n)
		case d.Type == "redis" && len(d.Roles.Keys) > 0:
			return fmt.Errorf("database %s: redis has no roles", n)
		}
		for _, r := range d.Roles.Keys {
			if !dbRe.MatchString(r) || r == "owner" {
				return fmt.Errorf("database %s: invalid role name %q", n, r)
			}
			for _, m := range d.Roles.Values[r].MemberOf {
				if _, ok := d.Roles.Values[m]; !ok {
					return fmt.Errorf("database %s: role %s is a member of the unknown role %q", n, r, m)
				}
			}
		}
	}
	for _, n := range s.Secrets.Keys {
		if t := s.Secrets.Values[n].Type; t != "" && t != "ed25519" {
			return fmt.Errorf("secret %s: type must be ed25519, or left out", n)
		}
	}
	for _, n := range s.Inputs.Keys {
		if !envRe.MatchString(n) {
			return fmt.Errorf("input %q: invalid name", n)
		}
	}
	for _, n := range s.Services.Keys {
		v := s.Services.Values[n]
		_, isDB := s.Databases.Values[n]
		switch {
		case v == nil:
			return fmt.Errorf("service %s is empty", n)
		case !nameRe.MatchString(n) || len(n) > 30 || n == "secrets" || n == "inputs" || isDB:
			return fmt.Errorf("service %s: invalid name, or also the name of a database", n)
		case (v.Image == "") == (v.Build == ""):
			return fmt.Errorf("service %s: give either image or build", n)
		case v.Build != "" && !slices.Contains(s.Builds.Keys, v.Build):
			return fmt.Errorf("service %s: unknown build %q", n, v.Build)
		case v.Public != Private && v.Port == 0:
			return fmt.Errorf("service %s: a public service needs a port", n)
		case v.Port > 65535:
			return fmt.Errorf("service %s: invalid port", n)
		case v.Instances != nil && (*v.Instances > 20 || (*v.Instances > 1 && len(v.Volumes.Keys) > 0)):
			return fmt.Errorf("service %s: too many instances (one, if it has volumes)", n)
		}
		for _, k := range v.Volumes.Keys {
			if !volRe.MatchString(k) || !strings.HasPrefix(v.Volumes.Values[k], "/") {
				return fmt.Errorf("service %s: volume %q needs a name and an absolute path", n, k)
			}
		}
		for _, k := range v.Env.Keys {
			if !envRe.MatchString(k) {
				return fmt.Errorf("service %s: invalid variable name %q", n, k)
			}
			for _, ref := range Refs(v.Env.Values[k]) {
				if err := s.checkRef(ref); err != nil {
					return fmt.Errorf("service %s, %s: %w", n, k, err)
				}
			}
		}
	}
	return nil
}

// Refs lists the references in a value, without ${ and }.
func Refs(value string) []string {
	var out []string
	for _, m := range refRe.FindAllStringSubmatch(value, -1) {
		if m[0] != "$$" {
			out = append(out, m[1])
		}
	}
	return out
}

func (s *Stack) checkRef(ref string) error {
	p := strings.Split(ref, ".")
	ok := false
	switch {
	case len(p) < 2:
	case p[0] == "inputs":
		_, ok = s.Inputs.Values[p[1]]
		ok = ok && len(p) == 2
	case p[0] == "secrets":
		v, found := s.Secrets.Values[p[1]]
		ok = found && (v.Type == "" && len(p) == 2 || v.Type == "ed25519" && len(p) == 3 && (p[2] == "seed" || p[2] == "public"))
	default:
		if v, found := s.Services.Values[p[0]]; found {
			ok = len(p) == 2 && (p[1] == "host" || (p[1] == "url" || p[1] == "publicUrl") && v.Port > 0) &&
				(p[1] != "publicUrl" || v.Public != Private)
		} else if d, found := s.Databases.Values[p[0]]; found {
			switch {
			case len(d.Roles.Keys) > 0:
				_, role := d.Roles.Values[p[len(p)-1]]
				ok = len(p) == 2 && p[1] == "host" || len(p) == 3 && p[1] == "url" && role
			default:
				ok = len(p) == 2 && (p[1] == "host" || p[1] == "url")
			}
		}
	}
	if !ok {
		return fmt.Errorf("unknown reference ${%s}", ref)
	}
	return nil
}

// Expand replaces every reference in value with what lookup returns.
func Expand(value string, lookup func(ref string) string) string {
	return refRe.ReplaceAllStringFunc(value, func(m string) string {
		if m == "$$" {
			return "$"
		}
		return lookup(m[2 : len(m)-1])
	})
}

// IsSecret reports whether a value carries a password or another secret.
func (s *Stack) IsSecret(value string) bool {
	return slices.ContainsFunc(Refs(value), func(ref string) bool {
		p := strings.Split(ref, ".")
		_, isDB := s.Databases.Values[p[0]]
		return p[0] == "secrets" && !(len(p) == 3 && p[2] == "public") ||
			p[0] == "inputs" && s.Inputs.Values[p[1]].Secret ||
			isDB && p[1] == "url"
	})
}

// Missing lists the required inputs a service uses that have no value.
func (s *Stack) Missing(service string, inputs map[string]string) []string {
	missing := map[string]bool{}
	for _, value := range s.Services.Values[service].Env.Values {
		for _, ref := range Refs(value) {
			if name, ok := strings.CutPrefix(ref, "inputs."); ok && s.Inputs.Values[name].Required && inputs[name] == "" {
				missing[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(missing))
}
