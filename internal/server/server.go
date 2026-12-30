// Package server is the HTTP API and the embedded web interface.
//
// Piper opens any URL it is told to, so whoever can call this API can make the
// machine it runs on fetch pages. That is why it listens on the loopback
// interface unless a token is configured, checks the Host header against DNS
// rebinding, and refuses requests started by other sites.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

// DefaultAddr is where the server listens when nothing else is asked.
const DefaultAddr = "127.0.0.1:7373"

// MinToken is the shortest token accepted.
const MinToken = 16

// Config of a Server.
type Config struct {
	Addr    string // DefaultAddr when empty
	Token   string // required when Addr is not a loopback address
	Version string
	Engine  service.Engine
	// Remediate runs the iterative remediation; nil when there is none.
	Remediate remediate.Runner
	Store     *store.Store
	Assets    fs.FS         // nil: the frontend was not built
	Browser   func() string // path of Chromium, empty when there is none

	// AllowInternal are the internal hosts the operator accepts comparisons
	// of. See service.AllowInternal.
	AllowInternal []string

	QueueLimit int // unfinished comparisons and verifications, default 32
	Log        *slog.Logger
}

// Server serves the API. Create it with New.
type Server struct {
	remediations remediations
	cfg          Config
	jobs         *jobs
	sessions     *sessions
	limiter      *limiter
	handler      http.Handler
}

// New validates the configuration.
func New(c Config) (*Server, error) {
	if c.Addr == "" {
		c.Addr = DefaultAddr
	}
	if err := CheckAddr(c.Addr, c.Token); err != nil {
		return nil, err
	}
	if c.Engine == nil || c.Store == nil {
		return nil, errors.New("server: no engine or store")
	}
	if c.QueueLimit <= 0 {
		c.QueueLimit = 32
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Browser == nil {
		c.Browser = func() string { return "" }
	}
	s := &Server{cfg: c, sessions: newSessions(), limiter: newLimiter(10, time.Minute)}
	s.jobs = newJobs(c.Engine, c.Store, c.QueueLimit, c.Log)
	s.handler = s.routes()
	return s, nil
}

// CheckAddr refuses an address that other machines can reach when there is no
// token, and tokens that are easy to guess.
func CheckAddr(addr, token string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", addr, err)
	}
	if token != "" && len(token) < MinToken {
		return fmt.Errorf("the token must have at least %d characters", MinToken)
	}
	if token == "" && !loopback(host) {
		return fmt.Errorf("%s can be reached by other machines: set PIPER_TOKEN or --token-file", addr)
	}
	return nil
}

// loopback accepts literal loopback addresses and localhost. An empty host
// means every interface.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// Handler returns the whole server as a handler.
func (s *Server) Handler() http.Handler { return s.handler }

// Run listens until ctx is cancelled, then stops the browsers and waits for
// the comparisons to be recorded. ready is called with the address in use.
func (s *Server) Run(ctx context.Context, ready func(net.Addr)) error {
	l, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	// "localhost" could resolve to something else than what was checked.
	if a, ok := l.Addr().(*net.TCPAddr); s.cfg.Token == "" && (!ok || !a.IP.IsLoopback()) {
		l.Close()
		return fmt.Errorf("%s is not a loopback address", l.Addr())
	}
	hs := &http.Server{
		Handler: s.handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
		ErrorLog: slog.NewLogLogger(s.cfg.Log.Handler(), slog.LevelWarn),
	}
	failed := make(chan error, 1)
	go func() { failed <- hs.Serve(l) }()
	if ready != nil {
		ready(l.Addr())
	}
	select {
	case err := <-failed:
		s.Close()
		return err
	case <-ctx.Done():
	}
	// Cancelling the jobs first also ends the verification requests in flight.
	s.jobs.stop()
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(stop); err != nil {
		hs.Close()
	}
	s.jobs.wait(stop)
	return nil
}

// Close cancels every job and waits for them.
func (s *Server) Close() {
	s.jobs.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.jobs.wait(ctx)
}
