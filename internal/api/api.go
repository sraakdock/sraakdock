// Package api serves the REST API and the dashboard.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sraakdock/sraakdock/internal/core"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

const (
	sessionTTL     = 30 * 24 * time.Hour
	maxJSON        = 2 << 20
	maxUpload      = 2 << 30
	appTokenHeader = "X-Sraakdock-App-Token"
)

type Server struct {
	core *core.Core
	// demoIP, when set, is the only address allowed to change anything.
	demoIP string

	mu       sync.Mutex
	failures []time.Time
}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

type written struct{}

// responded is returned by a handler that already wrote its response.
var responded = written{}

// New returns the handler for the API and the dashboard files.
func New(c *core.Core, dashboard fs.FS) http.Handler {
	s := &Server{core: c, demoIP: os.Getenv("SRAAKDOCK_DEMO_ADMIN_IP")}
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		h := s.wrap(rt.handler)
		switch rt.auth {
		case sessionAuth:
			h = s.requireSession(h)
		case deployAuth:
			h = s.requireDeploy(h)
		}
		mux.Handle(rt.pattern, h)
	}
	mux.Handle("/api/", s.wrap(func(http.ResponseWriter, *http.Request) (any, error) {
		return nil, core.NotFound("no such endpoint")
	}))
	mux.Handle("/", spa(dashboard))
	return secureHeaders(mux)
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		next.ServeHTTP(w, r)
	})
}

// spa serves the dashboard, falling back to index.html for client side routes.
func spa(files fs.FS) http.Handler {
	static := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if _, err := fs.Stat(files, path); err == nil {
				if strings.HasPrefix(path, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				static.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "the dashboard is not built", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

func (s *Server) wrap(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			if s.demoIP != "" && clientIP(r) != s.demoIP && !strings.HasPrefix(r.URL.Path, "/api/v1/auth/") {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "demo mode: changes are disabled"})
				return
			}
			// A dropped connection must not leave a change half applied.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
			defer cancel()
			r = r.WithContext(ctx)
		}
		data, err := h(w, r)
		if err != nil {
			var ce *core.Error
			if errors.As(err, &ce) {
				writeJSON(w, ce.Status, map[string]string{"error": ce.Message})
				return
			}
			s.core.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error; see the server log"})
			return
		}
		if data == responded {
			return
		}
		if data == nil {
			data = struct{}{}
		}
		writeJSON(w, http.StatusOK, data)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// clientIP trusts X-Real-IP, which nginx overwrites, falling back to the peer.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v T
	// Requiring JSON keeps other sites' forms from reaching these endpoints.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return v, core.Invalid("send a JSON body")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, core.Invalid("invalid request body: %v", err)
	}
	return v, nil
}

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return t
}

func (s *Server) loggedIn(r *http.Request) bool {
	t := bearer(r)
	return t != "" && s.core.Store.SessionValid(secure.Hash(t))
}

func unauthorized(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireDeploy also accepts the app's own deploy token.
func (s *Server) requireDeploy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get(appTokenHeader); token != "" {
			a, err := s.core.Store.App(r.PathValue("name"))
			if err != nil || a.DeployToken == "" || !secure.Equal(a.DeployToken, token) {
				unauthorized(w)
				return
			}
		} else if !s.loggedIn(r) {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) newSession() (string, error) {
	token := secure.Token(32)
	return token, s.core.Store.AddSession(secure.Hash(token), time.Now().Add(sessionTTL))
}

// throttle refuses logins after five failures within thirty seconds.
func (s *Server) throttle() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) >= 5 && time.Since(s.failures[len(s.failures)-5]) < 30*time.Second {
		return &core.Error{Status: http.StatusTooManyRequests, Message: "too many failed logins; wait 30 seconds"}
	}
	return nil
}

func (s *Server) failed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, time.Now())
	s.failures = s.failures[max(0, len(s.failures)-5):]
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	req, err := decode[struct {
		Password string `json:"password"`
		OTP      string `json:"otp"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	if err := s.throttle(); err != nil {
		return nil, err
	}
	set, err := s.core.Store.Settings()
	if err != nil {
		return nil, err
	}
	if !secure.CheckPassword(set.PasswordHash, req.Password) {
		s.failed()
		return nil, &core.Error{Status: http.StatusUnauthorized, Message: "wrong password"}
	}
	if set.OTPSecretEnc != "" {
		if req.OTP == "" {
			return map[string]bool{"otpRequired": true}, nil
		}
		if err := s.useOTP(req.OTP, func(m *model.Settings) string { return m.OTPSecretEnc }, nil); err != nil {
			s.failed()
			return nil, err
		}
	}
	token, err := s.newSession()
	if err != nil {
		return nil, err
	}
	s.core.Log.Info("login", "ip", clientIP(r))
	return map[string]string{"token": token}, nil
}

// useOTP verifies a code against a secret and marks its time step as used.
func (s *Server) useOTP(code string, secretOf func(*model.Settings) string, then func(*model.Settings)) error {
	return s.core.Store.UpdateSettings(func(m *model.Settings) error {
		secret, err := s.core.Box.Open(secretOf(m))
		if err != nil {
			return err
		}
		step, ok := secure.VerifyOTP(secret, strings.TrimSpace(code), m.OTPLastStep, time.Now())
		if !ok {
			return &core.Error{Status: http.StatusUnauthorized, Message: "wrong or already used one-time code"}
		}
		m.OTPLastStep = step
		if then != nil {
			then(m)
		}
		return nil
	})
}

// saveUpload stores an uploaded archive and returns its file name.
func (s *Server) saveUpload(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		return "", core.Invalid("invalid upload: %v", err)
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			return "", core.Invalid("the upload needs a file field named 'file'")
		}
		if part.FormName() != "file" {
			continue
		}
		name := secure.Token(16)
		f, err := os.OpenFile(s.core.Cfg.Data("uploads", name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(f, part)
		if err = errors.Join(err, f.Close()); err != nil {
			os.Remove(f.Name())
			return "", core.Invalid("upload failed: %v", err)
		}
		return name, nil
	}
}
