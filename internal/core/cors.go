package core

import (
	"regexp"
	"slices"
	"strings"

	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
)

var (
	corsOriginRe = regexp.MustCompile(`^https?://(\*\.)?[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	corsHeaderRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	corsMethods  = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
)

// cleanCORS checks the settings, whose values end up in the nginx config.
func cleanCORS(in *model.CORS) (*model.CORS, error) {
	if in == nil {
		return nil, nil
	}
	list := func(values []string, change func(string) string, ok func(string) bool, what string) ([]string, error) {
		out := []string{}
		for _, v := range values {
			v = change(strings.TrimSpace(v))
			if v == "" || slices.Contains(out, v) {
				continue
			}
			if !ok(v) {
				return nil, Invalid("invalid CORS %s %q", what, v)
			}
			out = append(out, v)
		}
		return out, nil
	}
	c := *in
	var err error
	origin := func(v string) string { return strings.TrimSuffix(strings.ToLower(v), "/") }
	if c.Origins, err = list(c.Origins, origin, func(v string) bool { return v == "*" || corsOriginRe.MatchString(v) }, "origin"); err != nil {
		return nil, err
	}
	if c.Methods, err = list(c.Methods, strings.ToUpper, func(v string) bool { return slices.Contains(corsMethods, v) }, "method"); err != nil {
		return nil, err
	}
	same := func(v string) string { return v }
	if c.Headers, err = list(c.Headers, same, corsHeaderRe.MatchString, "header"); err != nil {
		return nil, err
	}
	if c.ExposedHeaders, err = list(c.ExposedHeaders, same, corsHeaderRe.MatchString, "header"); err != nil {
		return nil, err
	}
	switch {
	case c.MaxAge < 0 || c.MaxAge > 86400:
		return nil, Invalid("the preflight cache time is 0 to 86400 seconds")
	case c.Enabled && len(c.Origins) == 0:
		return nil, Invalid("add at least one allowed origin")
	}
	if len(c.Methods) == 0 {
		c.Methods = slices.Clone(corsMethods)
	}
	return &c, nil
}

// corsView is what the nginx template needs, or nil if CORS is off.
func corsView(c *model.CORS) *proxy.CORS {
	if c == nil || !c.Enabled {
		return nil
	}
	v := &proxy.CORS{
		AnyOrigin:   slices.Contains(c.Origins, "*"),
		Credentials: c.Credentials,
		Methods:     strings.Join(c.Methods, ", "),
		Headers:     strings.Join(c.Headers, ", "),
		Expose:      strings.Join(c.ExposedHeaders, ", "),
		MaxAge:      c.MaxAge,
	}
	patterns := make([]string, len(c.Origins))
	for i, o := range c.Origins {
		patterns[i] = strings.Replace(regexp.QuoteMeta(o), `\*\.`, `([a-z0-9-]+\.)+`, 1)
	}
	v.Pattern = "^(" + strings.Join(patterns, "|") + ")$"
	// Browsers refuse "*" with credentials, so each origin is named back instead.
	if v.AnyOrigin && c.Credentials {
		v.AnyOrigin, v.Pattern = false, "^https?://"
	}
	return v
}
