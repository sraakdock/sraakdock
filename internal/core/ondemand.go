package core

// Wildcard domains get one ordinary certificate per hostname, issued when the
// hostname is first visited. nginx sends TLS connections for hostnames that have
// no certificate yet here (see proxy.FrontTLS).

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraakdock/sraakdock/internal/model"
)

const (
	// Let's Encrypt allows 50 new certificates per registered domain a week.
	onDemandWeekly = 40
	// Anyone can ask for any hostname, so attempts are limited too.
	onDemandHourly   = 10
	onDemandCooldown = 10 * time.Minute
)

type onDemandState struct {
	mu       sync.Mutex
	running  map[string]chan struct{}
	failed   map[string]time.Time
	attempts []time.Time
}

// coveredBy reports whether host is exactly one label under the wildcard.
func coveredBy(host, wildcard string) bool {
	label, ok := strings.CutSuffix(host, wildcard[1:])
	return ok && label != "" && !strings.Contains(label, ".")
}

// wildcardApp finds the app whose wildcard domain covers host.
func (c *Core) wildcardApp(host string) (*model.App, string, error) {
	apps, err := c.Store.Apps()
	if err != nil {
		return nil, "", err
	}
	for _, a := range apps {
		for _, d := range a.Domains {
			if strings.HasPrefix(d.Domain, "*.") && coveredBy(host, d.Domain) {
				return a, d.Domain, nil
			}
		}
	}
	return nil, "", NotFound("no wildcard domain covers %s", host)
}

// plan decides whether host needs a certificate, and for which app.
func (c *Core) plan(host string) (app, wildcard string, needed bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, wildcard, err := c.wildcardApp(host)
	if err != nil {
		return "", "", false, err
	}
	if i := slices.IndexFunc(a.Domains, func(d model.Domain) bool { return d.Domain == host }); i >= 0 {
		return a.Name, wildcard, !a.Domains[i].SSL, nil
	}
	s, err := c.settings()
	if err != nil {
		return "", "", false, err
	}
	// A name used elsewhere, such as the dashboard, is not the wildcard's to take.
	if err := c.domainFree(s, host); err != nil {
		return "", "", false, err
	}
	week, recent := time.Now().Add(-7*24*time.Hour).Unix(), 0
	for _, d := range a.Domains {
		if d.Wildcard == wildcard && d.IssuedAt > week {
			recent++
		}
	}
	if recent >= onDemandWeekly {
		return "", "", false, Invalid("%s reached %d new certificates this week", wildcard, onDemandWeekly)
	}
	return a.Name, wildcard, true, nil
}

// EnsureCert makes sure a hostname under a wildcard domain has a certificate.
func (c *Core) EnsureCert(ctx context.Context, host string) error {
	host, err := cleanDomain(host)
	if err != nil {
		return err
	}
	st := &c.onDemand
	for {
		st.mu.Lock()
		wait, busy := st.running[host]
		if !busy {
			break
		}
		st.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// st.mu is held.
	app, wildcard, needed, err := c.plan(host)
	if err != nil || !needed {
		st.mu.Unlock()
		return err
	}
	hourAgo := time.Now().Add(-time.Hour)
	st.attempts = slices.DeleteFunc(st.attempts, func(t time.Time) bool { return t.Before(hourAgo) })
	switch {
	case time.Since(st.failed[host]) < onDemandCooldown:
		err = Invalid("the certificate for %s failed recently", host)
	case len(st.attempts) >= onDemandHourly:
		err = Invalid("too many certificate requests this hour")
	}
	if err != nil {
		st.mu.Unlock()
		return err
	}
	done := make(chan struct{})
	if st.running == nil {
		st.running, st.failed = map[string]chan struct{}{}, map[string]time.Time{}
	}
	st.running[host] = done
	st.attempts = append(st.attempts, time.Now())
	st.mu.Unlock()

	err = c.addCovered(ctx, app, wildcard, host)

	st.mu.Lock()
	delete(st.running, host)
	if err != nil {
		st.failed[host] = time.Now()
	}
	st.mu.Unlock()
	close(done)
	return err
}

// addCovered issues the certificate and adds the hostname to the app.
func (c *Core) addCovered(ctx context.Context, app, wildcard, host string) error {
	issue := c.issueCert
	if c.issueOverride != nil {
		issue = c.issueOverride
	}
	// Without c.mu: issuing takes seconds and must not block other changes.
	if err := issue(ctx, host); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return err
	}
	has := func(name string) int {
		return slices.IndexFunc(a.Domains, func(d model.Domain) bool { return d.Domain == name })
	}
	if has(wildcard) < 0 {
		return NotFound("the app no longer has %s", wildcard)
	}
	if i := has(host); i >= 0 {
		a.Domains[i].SSL = true
	} else {
		a.Domains = append(a.Domains, model.Domain{Domain: host, SSL: true, Wildcard: wildcard, IssuedAt: time.Now().Unix()})
	}
	if err := c.Store.PutApp(a); err != nil {
		return err
	}
	return c.ReloadProxy(ctx)
}

// ServeOnDemand answers the connections nginx forwards for hostnames without a
// certificate: it gets one during the TLS handshake, then redirects the browser
// to the same address, which nginx now serves itself.
func (c *Core) ServeOnDemand(ctx context.Context, ln net.Listener) error {
	config := &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			host := strings.ToLower(hello.ServerName)
			// Finish even if this visitor gives up, so the next one succeeds.
			issueCtx, cancel := context.WithTimeout(context.WithoutCancel(hello.Context()), 90*time.Second)
			defer cancel()
			if err := c.EnsureCert(issueCtx, host); err != nil {
				c.Log.Warn("on-demand certificate", "domain", host, "error", err)
				return nil, errors.New("no certificate")
			}
			dir := c.Cfg.Data("letsencrypt", "live", host)
			cert, err := tls.LoadX509KeyPair(dir+"/fullchain.pem", dir+"/privkey.pem")
			return &cert, err
		},
	}
	srv := &http.Server{
		ReadTimeout:  2 * time.Minute,
		WriteTimeout: 2 * time.Minute,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			http.Redirect(w, r, "https://"+r.TLS.ServerName+r.URL.RequestURI(), http.StatusTemporaryRedirect)
		}),
	}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	err := srv.Serve(tls.NewListener(proxyListener{ln}, config))
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// proxyListener drops the PROXY protocol line that nginx sends first.
type proxyListener struct{ net.Listener }

func (l proxyListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &proxyConn{Conn: conn, r: bufio.NewReader(conn)}, nil
}

type proxyConn struct {
	net.Conn
	r       *bufio.Reader
	skipped bool
}

func (c *proxyConn) Read(p []byte) (int, error) {
	if !c.skipped {
		line, err := c.r.ReadSlice('\n')
		if err != nil {
			return 0, err
		}
		if !strings.HasPrefix(string(line), "PROXY ") {
			return 0, errors.New("expected the PROXY protocol")
		}
		c.skipped = true
	}
	return c.r.Read(p)
}
