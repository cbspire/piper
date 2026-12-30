package netguard

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func start(t *testing.T, p Policy) (*Proxy, *http.Client) {
	t.Helper()
	x, err := StartProxy(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{
		Proxy:           http.ProxyURL(&url.URL{Scheme: "http", Host: x.Addr()}),
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	t.Cleanup(func() { tr.CloseIdleConnections(); x.Close() })
	return x, &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func hostOf(s *httptest.Server) string { return strings.SplitN(s.URL, "//", 2)[1] }

func TestProxyForwards(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "X-Private")
		w.Header().Set("X-Private", "1")
		w.Header().Set(HeaderBlocked, "spoofed")
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s|%s|%s|%v%v%v|%s", r.URL.RawQuery, r.Host, body,
			r.Header["Proxy-Authorization"], r.Header["X-Hop"], r.Header["X-Forwarded-For"], r.Header.Get("X-Keep"))
	})
	plain, secure := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer plain.Close()
	defer secure.Close()
	x, c := start(t, Policy{Allow: []string{"127.0.0.1"}})

	for _, s := range []*httptest.Server{plain, secure} {
		req, _ := http.NewRequest("POST", s.URL+"/p?a=1;b=%zz", strings.NewReader("hello"))
		req.Header.Set("X-Keep", "yes")
		if s == plain {
			req.Header.Set("Connection", "X-Hop")
			req.Header.Set("X-Hop", "1")
			req.Header.Set("Proxy-Authorization", "Basic x")
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if want := "a=1;b=%zz|" + hostOf(s) + "|hello|[][][]|yes"; string(body) != want {
			t.Errorf("got %q, want %q", body, want)
		}
		if s == plain && (res.Header.Get("X-Private") != "" || res.Header.Get(HeaderBlocked) != "") {
			t.Errorf("headers not removed: %v", res.Header)
		}
	}
	if b := x.Blocked(); len(b) != 0 {
		t.Errorf("blocked %v", b)
	}
}

func TestProxyBlocks(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("%s reached the internal server", r.URL)
	}))
	defer internal.Close()
	_, port, _ := net.SplitHostPort(hostOf(internal))
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localtest.example.com:"+port+"/secret", http.StatusFound)
	}))
	defer public.Close()

	x, c := start(t, Policy{Allow: []string{hostOf(public)}, resolve: fixed("127.0.0.1")})
	for range 2 {
		res, err := c.Get(public.URL)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || res.Header.Get(HeaderBlocked) == "" {
			t.Errorf("status %d, header %q", res.StatusCode, res.Header.Get(HeaderBlocked))
		}
	}
	if _, err := c.Get("https://127.0.0.1:" + port); err == nil {
		t.Error("CONNECT accepted")
	}
	if got, want := x.Blocked(), []string{"localtest.example.com", "127.0.0.1"}; !slices.Equal(got, want) {
		t.Errorf("Blocked() = %v, want %v", got, want)
	}
}

func TestProxyRefusesItself(t *testing.T) {
	x, c := start(t, Policy{Allow: []string{"127.0.0.1", "localhost", "0.0.0.0", "me.example.test"}, resolve: fixed("127.0.0.1")})
	_, port, _ := net.SplitHostPort(x.Addr())
	for _, h := range []string{"127.0.0.1", "0.0.0.0", "me.example.test", "[::ffff:127.0.0.1]"} {
		res, err := c.Get("http://" + h + ":" + port + "/")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Header.Get(HeaderBlocked) == "" {
			t.Errorf("%s: status %d", h, res.StatusCode)
		}
	}
	res, err := http.Get("http://" + x.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("direct request: status %d", res.StatusCode)
	}
}

func TestProxyFailure(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	x, c := start(t, Policy{Allow: []string{"127.0.0.1"}})
	res, err := c.Get("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadGateway || res.Header.Get(HeaderFailed) == "" || x.Failure("127.0.0.1") == "" {
		t.Errorf("status %d, headers %v", res.StatusCode, res.Header)
	}
	if len(x.Blocked()) != 0 {
		t.Error("a refused connection counts as blocked")
	}
}

func echoUpgrade(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "websocket" {
		http.Error(w, "no upgrade", 400)
		return
	}
	c, buf, _ := w.(http.Hijacker).Hijack()
	defer c.Close()
	io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	line, _ := buf.ReadString('\n')
	io.WriteString(c, "echo "+line)
}

func TestProxyUpgrade(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(echoUpgrade))
	defer s.Close()
	x, _ := start(t, Policy{Allow: []string{"127.0.0.1"}})
	const headers = "Host: 127.0.0.1\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"

	for _, connect := range []bool{false, true} {
		c, err := net.Dial("tcp", x.Addr())
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(c)
		if connect {
			fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: x\r\n\r\n", hostOf(s))
			if res, err := http.ReadResponse(r, &http.Request{Method: "CONNECT"}); err != nil || res.StatusCode != 200 {
				t.Fatal(res, err)
			}
			fmt.Fprint(c, "GET / HTTP/1.1\r\n"+headers)
		} else {
			fmt.Fprint(c, "GET "+s.URL+"/ HTTP/1.1\r\n"+headers)
		}
		res, err := http.ReadResponse(r, nil)
		if err != nil || res.StatusCode != 101 {
			t.Fatal(res, err)
		}
		fmt.Fprint(c, "ping\n")
		if line, err := r.ReadString('\n'); line != "echo ping\n" {
			t.Errorf("connect=%v: %q %v", connect, line, err)
		}
		c.Close()
	}
}

// Close must end the tunnels and leave no goroutine.
func TestProxyClose(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer s.Close()
	before := runtime.NumGoroutine()
	x, err := StartProxy(Policy{Allow: []string{"127.0.0.1"}, resolve: func(context.Context, string) ([]netip.Addr, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	for i := range 6 {
		c, err := net.Dial("tcp", x.Addr())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if i%2 == 0 {
			fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: x\r\n\r\n", hostOf(s))
			http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "CONNECT"})
		} else {
			fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\n\r\n", s.URL)
		}
		conns = append(conns, c)
	}
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() { x.Close(); x.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs")
	}
	for _, c := range conns {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.Copy(io.Discard, c); err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				t.Error("a connection is still open")
			}
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines, %d before", n, before)
	}
}
