package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	cookieName = "piper_session"
	sessionAge = 12 * time.Hour
)

// SameToken compares in constant time, whatever the lengths.
func SameToken(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// BearerToken returns the token of an Authorization header.
func BearerToken(r *http.Request) (string, bool) {
	kind, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.TrimSpace(tok), ok && strings.EqualFold(kind, "Bearer")
}

// sessions are random identifiers kept in memory: the cookie never holds the
// token, and a restart signs everybody out.
type sessions struct {
	mu  sync.Mutex
	ids map[string]time.Time
}

func newSessions() *sessions { return &sessions{ids: map[string]time.Time{}} }

func (s *sessions) create() string {
	id := rand.Text() + rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, exp := range s.ids {
		if now.After(exp) || len(s.ids) > 1000 {
			delete(s.ids, k)
		}
	}
	s.ids[id] = now.Add(sessionAge)
	return id
}

func (s *sessions) valid(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.ids[id]
	return ok && time.Now().Before(exp)
}

// limiter blocks an address for a while after too many wrong tokens.
type limiter struct {
	max    int
	window time.Duration
	mu     sync.Mutex
	fails  map[string]*failures
}

type failures struct {
	n     int
	until time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, fails: map[string]*failures{}}
}

func (l *limiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[key]
	return f != nil && f.n >= l.max && time.Now().Before(f.until)
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, f := range l.fails {
		if now.After(f.until) {
			delete(l.fails, k)
		}
	}
	f := l.fails[key]
	if f == nil {
		f = &failures{}
		l.fails[key] = f
	}
	f.n++
	f.until = now.Add(l.window)
}

func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() // one IPv6 customer
	}
	return host
}

// authenticated checks the token or the session cookie. It counts wrong tokens
// and answers by itself when the request cannot go on.
func (s *Server) authenticated(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.Token == "" {
		return true
	}
	if c, err := r.Cookie(cookieName); err == nil && s.sessions.valid(c.Value) {
		return true
	}
	key := clientKey(r)
	if tok, ok := BearerToken(r); ok {
		if s.limiter.blocked(key) {
			tooMany(w)
			return false
		}
		if SameToken(tok, s.cfg.Token) {
			return true
		}
		s.limiter.fail(key)
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="piper"`)
	fail(w, http.StatusUnauthorized, "a valid token is required")
	return false
}

// RequireToken protects another handler, such as the MCP one, with a bearer
// token and the same limits. It accepts no cookie, so other sites cannot use it.
func RequireToken(token string, next http.Handler) (http.Handler, error) {
	if len(token) < MinToken {
		return nil, fmt.Errorf("a token of at least %d characters is required", MinToken)
	}
	l := newLimiter(10, time.Minute)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		key := clientKey(r)
		if l.blocked(key) {
			tooMany(w)
			return
		}
		if tok, ok := BearerToken(r); !ok || !SameToken(tok, token) {
			if ok {
				l.fail(key)
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="piper"`)
			fail(w, http.StatusUnauthorized, "a valid token is required")
			return
		}
		if !sameOrigin(r) {
			fail(w, http.StatusForbidden, "requests from other sites are refused")
			return
		}
		next.ServeHTTP(w, r)
	}), nil
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	fail(w, http.StatusTooManyRequests, "too many wrong tokens, wait a minute")
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.cfg.Token == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	key := clientKey(r)
	if s.limiter.blocked(key) {
		tooMany(w)
		return
	}
	if !SameToken(body.Token, s.cfg.Token) {
		s.limiter.fail(key)
		fail(w, http.StatusUnauthorized, "wrong token")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.sessions.create(), Path: "/", MaxAge: int(sessionAge / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		// Behind a TLS proxy the browser must not send it in the clear.
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
	w.WriteHeader(http.StatusNoContent)
}

// LocalHost tells whether a Host header names this machine. Without a token it
// is what stops a site that rebinds its own name to 127.0.0.1.
func LocalHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return loopback(host)
}

// sameOrigin refuses requests that a page of another site started. Browsers
// always send at least one of the headers with them; other clients send none.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func mutation(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// guard is the outermost handler: headers, Host and origin.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; font-src 'self'; "+
			"connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.cfg.Token == "" && !LocalHost(r.Host) {
			fail(w, http.StatusForbidden, "this server only answers to localhost")
			return
		}
		if mutation(r.Method) && !sameOrigin(r) {
			fail(w, http.StatusForbidden, "requests from other sites are refused")
			return
		}
		next.ServeHTTP(w, r)
	})
}
