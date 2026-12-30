package netguard

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/netutil"
)

// Response headers the proxy adds to its own error pages, so that the browser
// side can tell them from an answer of the site.
const (
	HeaderBlocked = "X-Piper-Blocked"
	HeaderFailed  = "X-Piper-Failed"
)

const (
	maxConns      = 512
	idleTimeout   = 5 * time.Minute // without a byte in either direction
	headerWait    = 60 * time.Second
	maxRemembered = 1000
)

// Proxy is a forward proxy on a random loopback port. All the traffic of
// Chromium goes through it, redirects and subresources included.
type Proxy struct {
	policy    Policy
	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	forward   *httputil.ReverseProxy
	handlers  sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	conns    map[net.Conn]struct{}
	blocked  []string
	failures map[string]string // host to the last connection error
}

// StartProxy starts the proxy.
func StartProxy(p Policy) (*Proxy, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p.Allow = slices.Clone(p.Allow)
	p.selfPort = l.Addr().(*net.TCPAddr).AddrPort().Port()

	x := &Proxy{policy: p, listener: l, conns: map[net.Conn]struct{}{}, failures: map[string]string{}}
	x.transport = &http.Transport{
		DialContext:           x.dial,
		DisableCompression:    true,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: headerWait,
		ExpectContinueTimeout: time.Second,
	}
	quiet := log.New(io.Discard, "", 0)
	x.forward = &httputil.ReverseProxy{
		Transport:     x.transport,
		FlushInterval: -1,
		ErrorLog:      quiet,
		Rewrite: func(r *httputil.ProxyRequest) {
			// ReverseProxy drops the queries it cannot parse; a site may use them.
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Host = r.In.Host
			if _, ok := r.In.Header["User-Agent"]; !ok {
				r.Out.Header.Set("User-Agent", "")
			}
		},
		ModifyResponse: func(r *http.Response) error {
			r.Header.Del(HeaderBlocked)
			r.Header.Del(HeaderFailed)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { x.fail(w, r.URL.Hostname(), err) },
	}
	x.server = &http.Server{
		Handler:           http.HandlerFunc(x.serve),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          quiet,
	}
	go x.server.Serve(netutil.LimitListener(l, maxConns))
	return x, nil
}

func (x *Proxy) Addr() string { return x.listener.Addr().String() }

// Blocked returns the refused hosts, without duplicates.
func (x *Proxy) Blocked() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Clone(x.blocked)
}

// Failure returns why the last connection to a host failed, or "".
func (x *Proxy) Failure(host string) string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.failures[normalise(host)]
}

// Close stops the proxy and drops all its connections.
func (x *Proxy) Close() error {
	x.mu.Lock()
	if x.closed {
		x.mu.Unlock()
		return nil
	}
	x.closed = true
	for c := range x.conns {
		c.Close()
	}
	x.mu.Unlock()
	err := x.server.Close()
	x.transport.CloseIdleConnections()
	x.handlers.Wait()
	return err
}

func (x *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	if x.closed {
		x.mu.Unlock()
		return
	}
	x.handlers.Add(1)
	x.mu.Unlock()
	defer x.handlers.Done()

	switch {
	case r.Method == http.MethodConnect:
		x.connect(w, r)
	case r.URL.Scheme != "http" || r.URL.Host == "" || r.URL.User != nil:
		http.Error(w, "this is a forward proxy", http.StatusBadRequest)
	default:
		x.forward.ServeHTTP(w, r)
	}
}

func (x *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	up, err := x.dial(r.Context(), "tcp", r.Host)
	if err != nil {
		x.fail(w, host, err)
		return
	}
	defer up.Close()
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	down, err := x.track(conn)
	if err != nil {
		return
	}
	defer down.Close()
	down.SetDeadline(time.Time{})
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	tunnel(down, buf.Reader, up)
}

// tunnel copies both ways until both sides are done or nothing moves.
func tunnel(down net.Conn, downReader *bufio.Reader, up net.Conn) {
	idle := time.AfterFunc(idleTimeout, func() { down.Close(); up.Close() })
	defer idle.Stop()
	var wg sync.WaitGroup
	wg.Go(func() { pipe(up, downReader, idle) })
	wg.Go(func() { pipe(down, up, idle) })
	wg.Wait()
}

func pipe(dst net.Conn, src io.Reader, idle *time.Timer) {
	_, err := io.Copy(activity{dst, idle}, src)
	if t, ok := dst.(*trackedConn); ok && err == nil {
		if c, ok := t.Conn.(interface{ CloseWrite() error }); ok && c.CloseWrite() == nil {
			return
		}
	}
	dst.Close()
	if c, ok := src.(io.Closer); ok {
		c.Close()
	}
}

type activity struct {
	io.Writer
	idle *time.Timer
}

func (a activity) Write(b []byte) (int, error) {
	a.idle.Reset(idleTimeout)
	return a.Writer.Write(b)
}

func (x *Proxy) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := x.policy.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return x.track(c)
}

func (x *Proxy) fail(w http.ResponseWriter, host string, err error) {
	host = normalise(host)
	x.mu.Lock()
	if errors.Is(err, ErrBlocked) && !slices.Contains(x.blocked, host) && len(x.blocked) < maxRemembered {
		x.blocked = append(x.blocked, host)
	}
	if _, known := x.failures[host]; known || len(x.failures) < maxRemembered {
		x.failures[host] = err.Error()
	}
	x.mu.Unlock()
	msg := strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return ' '
		}
		return r
	}, err.Error())
	if errors.Is(err, ErrBlocked) {
		w.Header().Set(HeaderBlocked, msg)
		http.Error(w, msg, http.StatusForbidden)
		return
	}
	w.Header().Set(HeaderFailed, msg)
	http.Error(w, msg, http.StatusBadGateway)
}

func normalise(host string) string {
	if name, _, err := parseHost(host); err == nil {
		return name
	}
	return strings.ToLower(host)
}

// trackedConn is a connection that Close of the proxy also closes.
type trackedConn struct {
	net.Conn
	x    *Proxy
	once sync.Once
}

func (x *Proxy) track(c net.Conn) (*trackedConn, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed {
		c.Close()
		return nil, net.ErrClosed
	}
	x.conns[c] = struct{}{}
	return &trackedConn{Conn: c, x: x}, nil
}

func (t *trackedConn) Close() error {
	t.once.Do(func() {
		t.x.mu.Lock()
		delete(t.x.conns, t.Conn)
		t.x.mu.Unlock()
	})
	return t.Conn.Close()
}
