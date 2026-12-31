package core

// Dynamic domains: an app lists, at a path it serves, the domains it wants. The
// list is fetched at an interval, and each domain gets a certificate once it
// points to this server.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
)

const (
	maxDynamicDomains = 500
	// Let's Encrypt allows few failed attempts, so they are not repeated often.
	certRetry = time.Hour
)

var intervalRe = regexp.MustCompile(`^([1-9][0-9]{0,6})([smhd])$`)

// parseInterval reads 60s, 1m, 10m, 1h or 1d.
func parseInterval(s string) (time.Duration, error) {
	m := intervalRe.FindStringSubmatch(s)
	if m != nil {
		n, _ := strconv.Atoi(m[1])
		d := time.Duration(n) * map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		if d >= 10*time.Second && d <= 30*24*time.Hour {
			return d, nil
		}
	}
	return 0, Invalid("the interval must look like 60s, 10m, 1h or 1d, between 10s and 30d")
}

func validDomainPath(p string) error {
	u, err := url.ParseRequestURI(p)
	if err != nil || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || u.Host != "" || strings.ContainsAny(p, " #") {
		return Invalid("the path must start with /, such as /domains")
	}
	return nil
}

type DynamicDomain struct {
	Domain string `json:"domain"`
	SSL    bool   `json:"ssl"`
	Error  string `json:"error"` // why there is no certificate yet
}

type DynamicStatus struct {
	LastFetch string          `json:"lastFetch"` // RFC 3339, empty before the first
	Error     string          `json:"error"`
	Domains   []DynamicDomain `json:"domains"`
}

type dynamicApp struct {
	fetch      sync.Mutex // one fetch at a time
	key        string     // the settings last fetched
	last       time.Time
	err        string
	domainErr  map[string]string
	certFailed map[string]time.Time
	certifying bool
}

type dynamicState struct {
	mu   sync.Mutex
	apps map[string]*dynamicApp
}

// dynamicApp returns the app's state; its fields are guarded by c.dynamic.mu.
func (c *Core) dynamicApp(name string) *dynamicApp {
	c.dynamic.mu.Lock()
	defer c.dynamic.mu.Unlock()
	if c.dynamic.apps == nil {
		c.dynamic.apps = map[string]*dynamicApp{}
	}
	st := c.dynamic.apps[name]
	if st == nil {
		st = &dynamicApp{domainErr: map[string]string{}, certFailed: map[string]time.Time{}}
		c.dynamic.apps[name] = st
	}
	return st
}

// runDynamic fetches each app's list when it is due.
func (c *Core) runDynamic(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		apps, err := c.Store.Apps()
		if err != nil {
			c.Log.Error("dynamic domains", "error", err)
		}
		for _, a := range apps {
			every, err := parseInterval(a.DynamicDomains.Interval)
			if !a.DynamicDomains.Enabled || err != nil {
				continue
			}
			st := c.dynamicApp(a.Name)
			c.dynamic.mu.Lock()
			due := st.key != a.DynamicDomains.Path+" "+a.DynamicDomains.Interval || time.Since(st.last) >= every
			c.dynamic.mu.Unlock()
			if due {
				go func() {
					if !st.fetch.TryLock() {
						return
					}
					defer st.fetch.Unlock()
					c.refreshDynamic(ctx, a.Name)
				}()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// FetchDynamicDomains fetches the list now and retries failed certificates.
func (c *Core) FetchDynamicDomains(ctx context.Context, name string) (*DynamicStatus, error) {
	a, err := c.App(name)
	if err != nil {
		return nil, err
	}
	if !a.DynamicDomains.Enabled {
		return nil, Invalid("enable dynamic domains first")
	}
	st := c.dynamicApp(name)
	st.fetch.Lock()
	defer st.fetch.Unlock()
	c.dynamic.mu.Lock()
	clear(st.certFailed)
	c.dynamic.mu.Unlock()
	// Certificates continue after the request has been answered.
	c.refreshDynamic(context.WithoutCancel(ctx), name)
	return c.DynamicDomainStatus(name)
}

func (c *Core) DynamicDomainStatus(name string) (*DynamicStatus, error) {
	a, err := c.App(name)
	if err != nil {
		return nil, err
	}
	st := c.dynamicApp(name)
	c.dynamic.mu.Lock()
	defer c.dynamic.mu.Unlock()
	out := &DynamicStatus{Error: st.err, Domains: []DynamicDomain{}}
	if !st.last.IsZero() {
		out.LastFetch = st.last.UTC().Format(time.RFC3339)
	}
	for _, d := range a.Domains {
		if !d.Dynamic {
			continue
		}
		v := DynamicDomain{Domain: d.Domain, SSL: d.SSL}
		if !d.SSL {
			v.Error = st.domainErr[d.Domain]
		}
		out.Domains = append(out.Domains, v)
	}
	return out, nil
}

// refreshDynamic syncs the app's domains with its list. The caller holds st.fetch.
func (c *Core) refreshDynamic(ctx context.Context, name string) {
	a, err := c.App(name)
	if err != nil || !a.DynamicDomains.Enabled {
		return
	}
	st := c.dynamicApp(name)
	list, err := c.fetchDomains(ctx, a)
	note := ""
	if err == nil {
		note, err = c.syncDynamic(ctx, name, list)
	}
	if err != nil {
		// The last good list stays in place.
		note = err.Error()
		c.Log.Warn("dynamic domains", "app", name, "error", err)
	}
	c.dynamic.mu.Lock()
	st.key = a.DynamicDomains.Path + " " + a.DynamicDomains.Interval
	st.last, st.err = time.Now(), note
	start := !st.certifying
	st.certifying = true
	c.dynamic.mu.Unlock()
	if start {
		go c.certifyDynamic(ctx, name, st)
	}
}

// fetchDomains asks the app, inside the Docker network, for its domains.
func (c *Core) fetchDomains(ctx context.Context, a *model.App) ([]string, error) {
	base := fmt.Sprintf("http://%s%s:%d", config.AppPrefix, a.Name, a.ContainerHTTPPort)
	if c.appBase != nil {
		base = c.appBase(a)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", base+a.DynamicDomains.Path, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, Invalid("could not reach the app: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, Invalid("the app answered %s", res.Status)
	}
	var list []string
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&list); err != nil || list == nil {
		return nil, Invalid(`the app must answer with a JSON array of domains, such as ["shop.example.com"]`)
	}
	if len(list) > maxDynamicDomains {
		return nil, Invalid("the list has more than %d domains", maxDynamicDomains)
	}
	return list, nil
}

// syncDynamic makes the app's dynamic domains match the list. It returns a note
// about entries it had to skip.
func (c *Core) syncDynamic(ctx context.Context, name string, list []string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(name)
	if err != nil {
		return "", err
	}
	if !a.DynamicDomains.Enabled {
		return "", nil
	}
	s, err := c.settings()
	if err != nil {
		return "", err
	}
	had := map[string]model.Domain{}
	next := []model.Domain{}
	for _, d := range a.Domains {
		if d.Dynamic {
			had[d.Domain] = d
		} else {
			next = append(next, d)
		}
	}
	var skipped []string
	seen := map[string]bool{}
	for _, raw := range list {
		domain, err := cleanDomain(raw)
		if err != nil {
			skipped = append(skipped, err.Error())
			continue
		}
		if seen[domain] {
			continue
		}
		seen[domain] = true
		if d, ok := had[domain]; ok {
			next = append(next, d)
			continue
		}
		// Added by hand to this app already.
		if slices.ContainsFunc(next, func(d model.Domain) bool { return d.Domain == domain }) {
			continue
		}
		if err := c.domainFree(s, domain); err != nil {
			skipped = append(skipped, err.Error())
			continue
		}
		next = append(next, model.Domain{Domain: domain, Dynamic: true})
	}
	note := ""
	if len(skipped) > 0 {
		note = fmt.Sprintf("%d skipped: %s", len(skipped), strings.Join(skipped[:min(len(skipped), 3)], "; "))
	}
	if slices.Equal(a.Domains, next) {
		return note, nil
	}
	a.Domains = next
	dropRedirect(s, a)
	if err := c.Store.PutApp(a); err != nil {
		return note, err
	}
	return note, c.applyDynamic(ctx)
}

// dropRedirect clears a redirect to a domain the app no longer has.
func dropRedirect(s model.Settings, a *model.App) {
	if a.RedirectDomain != "" && a.RedirectDomain != DefaultDomain(s, a.Name) &&
		!slices.ContainsFunc(a.Domains, func(d model.Domain) bool { return d.Domain == a.RedirectDomain }) {
		a.RedirectDomain = ""
	}
}

func (c *Core) applyDynamic(ctx context.Context) error {
	if c.proxyOverride != nil {
		return c.proxyOverride()
	}
	return c.syncProxy(ctx)
}

// certifyDynamic gets certificates for the dynamic domains that lack one.
func (c *Core) certifyDynamic(ctx context.Context, name string, st *dynamicApp) {
	defer func() {
		c.dynamic.mu.Lock()
		st.certifying = false
		c.dynamic.mu.Unlock()
	}()
	a, err := c.App(name)
	if err != nil {
		return
	}
	verify, issue := c.verifyDomain, c.issueCert
	if c.verifyOverride != nil {
		verify, issue = c.verifyOverride, c.issueOverride
	}
	for _, d := range a.Domains {
		if !d.Dynamic || d.SSL || ctx.Err() != nil {
			continue
		}
		c.dynamic.mu.Lock()
		wait := time.Since(st.certFailed[d.Domain]) < certRetry
		c.dynamic.mu.Unlock()
		if wait {
			continue
		}
		// The DNS check costs nothing, so it runs every time.
		failed := false
		err := verify(ctx, d.Domain)
		if err == nil {
			if err = issue(ctx, d.Domain); err != nil {
				failed = true
			} else {
				err = c.markCertified(ctx, name, d.Domain)
			}
		}
		c.dynamic.mu.Lock()
		if err != nil {
			st.domainErr[d.Domain] = err.Error()
		} else {
			delete(st.domainErr, d.Domain)
		}
		if failed {
			st.certFailed[d.Domain] = time.Now()
		}
		c.dynamic.mu.Unlock()
	}
}

func (c *Core) markCertified(ctx context.Context, name, domain string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(a.Domains, func(d model.Domain) bool { return d.Domain == domain })
	if i < 0 {
		return nil // no longer wanted
	}
	a.Domains[i].SSL = true
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	return c.applyDynamic(ctx)
}
