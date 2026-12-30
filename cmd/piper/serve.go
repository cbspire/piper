package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/mcpserver"
	"github.com/cbspire/piper/internal/server"
	"github.com/cbspire/piper/internal/store"
	"github.com/cbspire/piper/web"
)

const serveHelp = `
Listens on this machine only. To listen on another address a token of at least
16 characters is required, in PIPER_TOKEN or in a file. Put a TLS proxy in front
of it: the token travels with every request.

The API refuses comparisons of internal hosts, unless they are listed with
--allow-internal: whoever can use the API could otherwise read what this machine
can reach.
`

const mcpHelp = `
Without flags the protocol runs on standard input and output, which is what
agents expect of a local command. With --http it listens on an address and
always requires a token, in PIPER_TOKEN or in a file, sent as a bearer token.

Agents cannot open internal hosts, unless they are listed with --allow-internal.
`

// storageFlags are the limits of the history. Only the long-running commands
// apply them, so that a single command never deletes anything.
type storageFlags struct {
	data                 string
	maxAge               time.Duration
	maxTotal, maxPicture int64
}

func (s *storageFlags) add(fs *flag.FlagSet) {
	fs.StringVar(&s.data, "data", "", "data `directory`, instead of PIPER_DATA")
	fs.DurationVar(&s.maxAge, "max-age", 0, "delete comparisons older than this `time`, such as 720h; 0 keeps them")
	fs.Int64Var(&s.maxTotal, "max-size", 5000, "delete the oldest comparisons over this total, in `MB`; 0 is no limit")
	fs.Int64Var(&s.maxPicture, "max-artifact-size", 100, "do not keep screenshots larger than this, in `MB`; 0 is no limit")
}

func (a *app) openLimited(ctx context.Context, f storageFlags) (*store.Store, error) {
	if f.maxAge < 0 || f.maxTotal < 0 || f.maxPicture < 0 {
		return nil, usagef("the limits cannot be negative")
	}
	st, err := a.openStore(ctx, f.data, store.Options{MaxAge: f.maxAge, MaxTotalBytes: f.maxTotal << 20, MaxArtifactBytes: f.maxPicture << 20})
	if err != nil {
		return nil, err
	}
	if err := st.Prune(ctx, ""); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

func (a *app) token(file string) (string, error) {
	if file == "" {
		return a.getenv("PIPER_TOKEN"), nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", fmt.Errorf("%s is empty", file) // not the same as asking for no token
	}
	return t, nil
}

func (a *app) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

func (a *app) serve(ctx context.Context, fs *flag.FlagSet, args []string) error {
	addr := fs.String("addr", server.DefaultAddr, "`address` to listen on")
	tokenFile := fs.String("token-file", "", "`file` with the token, instead of PIPER_TOKEN")
	queue := fs.Int("queue", 32, "`number` of comparisons that can wait or run")
	var br browserFlags
	var sf storageFlags
	br.add(fs)
	sf.add(fs)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *queue < 1 || *queue > 1000 {
		return usagef("--queue must be between 1 and 1000")
	}
	token, err := a.token(*tokenFile)
	if err != nil {
		return err
	}
	if err := server.CheckAddr(*addr, token); err != nil {
		return usageError{err.Error()}
	}
	eng, err := a.engine(br)
	if err != nil {
		return err
	}
	st, err := a.openLimited(ctx, sf)
	if err != nil {
		return err
	}
	defer st.Close()
	s, err := server.New(server.Config{
		Addr: *addr, Token: token, Version: a.versionText(), Engine: eng, Store: st, Assets: web.Assets(),
		Browser: func() string {
			p, err := capture.FindChromium(br.chrome)
			if err != nil {
				return ""
			}
			return p
		},
		Remediate: a.remediator(eng, a.versionText()), AllowInternal: br.allowInternal, QueueLimit: *queue, Log: a.logger(),
	})
	if err != nil {
		return err
	}
	return s.Run(ctx, func(at net.Addr) { fmt.Fprintf(a.stderr, "Piper is at http://%s\n", at) })
}

func (a *app) mcp(ctx context.Context, fs *flag.FlagSet, args []string) error {
	addr := fs.String("http", "", "`address` to listen on, such as 127.0.0.1:7374, instead of standard input and output")
	tokenFile := fs.String("token-file", "", "`file` with the token for --http, instead of PIPER_TOKEN")
	var br browserFlags
	var sf storageFlags
	br.add(fs)
	sf.add(fs)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	token := ""
	if *addr != "" {
		var err error
		if token, err = a.token(*tokenFile); err != nil {
			return err
		}
		if len(token) < server.MinToken {
			return usagef("--http needs a token of at least %d characters, in PIPER_TOKEN or --token-file", server.MinToken)
		}
	}
	eng, err := a.engine(br)
	if err != nil {
		return err
	}
	st, err := a.openLimited(ctx, sf)
	if err != nil {
		return err
	}
	defer st.Close()
	log := a.logger()
	s := mcpserver.New(mcpserver.Config{Engine: eng, Remediate: a.remediator(eng, a.versionText()), Store: st, Version: a.versionText(), AllowInternal: br.allowInternal, Log: log})
	if *addr == "" {
		return mcpserver.Serve(ctx, s)
	}
	h, err := server.RequireToken(token, mcpserver.Handler(s, log))
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	// No write timeout: the answers are streams that last as long as a
	// comparison. The base context ends them at shutdown.
	hs := &http.Server{
		Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	failed := make(chan error, 1)
	go func() { failed <- hs.Serve(l) }()
	fmt.Fprintf(a.stderr, "The MCP server is at http://%s\n", l.Addr())
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for ss := range s.Sessions() {
		ss.Close()
	}
	if err := hs.Shutdown(stop); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
