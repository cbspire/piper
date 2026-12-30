package netguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

func fixed(addrs ...string) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
}

func TestCheckURL(t *testing.T) {
	public := fixed("93.184.215.14")
	tests := []struct {
		name    string
		url     string
		allow   []string
		resolve func(context.Context, string) ([]netip.Addr, error)
		want    string // "", "blocked" or part of another error
	}{
		{"public", "https://example.com/a?b=c", nil, public, ""},
		{"public literal", "http://93.184.215.14/", nil, nil, ""},
		{"file", "file:///etc/passwd", nil, nil, "scheme"},
		{"javascript", "javascript:alert(1)", nil, nil, "scheme"},
		{"no scheme", "example.com", nil, nil, "scheme"},
		{"opaque", "http:example.com", nil, public, "user name"},
		{"userinfo", "http://user:secret@example.com/", nil, public, "user name"},
		{"userinfo disguise", "http://example.com@127.0.0.1/", nil, public, "user name"},
		{"backslash", `http://example.com\@127.0.0.1/`, nil, public, "backslash"},
		{"newline", "http://example.com/\r\nx", nil, public, "control"},
		{"no host", "http:///x", nil, nil, "no host"},
		{"port", "http://example.com:0/", nil, public, "port"},
		{"big port", "http://example.com:70000/", nil, public, "port"},
		{"unicode", "http://ex\u00e4mple.com/", nil, public, "xn--"},
		{"loopback", "http://127.0.0.1/", nil, nil, "blocked"},
		{"short", "http://127.1/", nil, nil, "blocked"},
		{"decimal", "http://2130706433/", nil, nil, "blocked"},
		{"octal", "http://0177.0.0.1/", nil, nil, "blocked"},
		{"hex", "http://0x7f000001/", nil, nil, "blocked"},
		{"mixed", "http://0xa.0.0.1/", nil, nil, "blocked"},
		{"numeric nonsense", "http://1.2.3.4.5/", nil, public, "IPv4"},
		{"numeric label", "http://example.08/", nil, public, "IPv4"},
		{"zero", "http://0/", nil, nil, "blocked"},
		{"mapped", "http://[::ffff:127.0.0.1]/", nil, nil, "blocked"},
		{"mapped hex", "http://[::ffff:a00:1]/", nil, nil, "blocked"},
		{"loopback6", "http://[::1]/", nil, nil, "blocked"},
		{"zone", "http://[fe80::1%25en0]/", nil, nil, "IPv6"},
		{"trailing dot", "http://127.0.0.1./", nil, nil, "blocked"},
		{"name to private", "http://example.com/", nil, fixed("10.1.2.3"), "blocked"},
		{"one bad answer", "http://example.com/", nil, fixed("93.184.215.14", "192.168.1.1"), "blocked"},
		{"allowed name", "http://app.example.test/", []string{"app.example.test"}, fixed("10.1.2.3"), ""},
		{"allowed case and dot", "http://APP.example.test./", []string{"app.example.test"}, fixed("10.1.2.3"), ""},
		{"allowed port", "http://app.example.test:8080/", []string{"app.example.test:8080"}, fixed("10.1.2.3"), ""},
		{"other port", "http://app.example.test:8081/", []string{"app.example.test:8080"}, fixed("10.1.2.3"), "blocked"},
		{"default port", "https://app.example.test/", []string{"app.example.test:443"}, fixed("10.1.2.3"), ""},
		{"subdomain", "http://x.app.example.test/", []string{"app.example.test"}, fixed("10.1.2.3"), "blocked"},
		{"suffix", "http://evilapp.example.test/", []string{"app.example.test"}, fixed("10.1.2.3"), "blocked"},
		{"allowed address, by name", "http://example.com/", []string{"10.1.2.3"}, fixed("10.1.2.3"), "blocked"},
		{"allowed address", "http://10.1.2.3:9/", []string{"10.1.2.3"}, nil, ""},
		{"allowed address, decimal", "http://2130706433/", []string{"127.0.0.1"}, nil, ""},
		{"allowed v6", "http://[::1]:8080/", []string{"[::1]:8080"}, nil, ""},
		{"allowed bare v6", "http://[::1]:8080/", []string{"::1"}, nil, ""},
		{"allowed bracket v6", "http://[0:0::1]/", []string{"[::1]"}, nil, ""},
		{"other v6 port", "http://[::1]:8081/", []string{"[::1]:8080"}, nil, "blocked"},
		{"allowed name to metadata", "http://app.example.test/", []string{"app.example.test"}, fixed("169.254.169.254"), "blocked"},
		{"empty allow entry", "http://127.0.0.1/", []string{"", " ", ":80", "*"}, nil, "blocked"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Policy{Allow: tt.allow, resolve: tt.resolve}.CheckURL(t.Context(), tt.url)
			switch {
			case tt.want == "":
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			case err == nil:
				t.Fatal("accepted")
			case tt.want == "blocked":
				if !errors.Is(err, ErrBlocked) {
					t.Fatalf("got %v, want ErrBlocked", err)
				}
			case !strings.Contains(err.Error(), tt.want):
				t.Fatalf("got %q, want something about %q", err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error leaks the password: %v", err)
			}
		})
	}
}

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "2606:2800:21f:cb07::1": true, "100.63.255.255": true, "100.128.0.1": true,
		"172.15.0.1": true, "172.32.0.1": true, "198.20.0.1": true,
		"64:ff9b::5db8:d70e": true, "2002:5db8:d70e::1": true,

		"0.0.0.0": false, "0.1.2.3": false, "10.0.0.1": false, "127.8.8.8": false, "100.64.0.1": false,
		"100.127.255.255": false, "169.254.169.254": false, "172.16.0.1": false, "172.31.255.255": false,
		"192.0.0.1": false, "192.0.2.1": false, "192.168.0.1": false, "198.18.0.1": false, "198.19.255.1": false,
		"198.51.100.1": false, "203.0.113.1": false, "224.0.0.1": false, "255.255.255.255": false,
		"168.63.129.16": false,
		"::":            false, "::1": false, "::7f00:1": false, "::ffff:10.0.0.1": false, "fe80::1": false, "fc00::1": false,
		"fd00:ec2::254": false, "ff02::1": false, "fec0::1": false, "2001:db8::1": false, "3fff::1": false,
		"2001::1": false, "2001:2::1": false, "100::1": false,
		"64:ff9b::7f00:1": false, "64:ff9b::a9fe:a9fe": false, "64:ff9b:1::1": false,
		"2002:7f00:1::": false, "2002:c0a8:101::1": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublic(%s) = %v", addr, got)
		}
	}
	if isPublic(netip.Addr{}) {
		t.Error("the zero address is public")
	}
}

func listen(t *testing.T) (net.Listener, *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var n atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			c.Close()
		}
	}()
	return l, &n
}

// The name is public when the URL is checked and internal when it is dialled.
func TestRebinding(t *testing.T) {
	l, hits := listen(t)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	var calls atomic.Int32
	p := Policy{resolve: func(ctx context.Context, h string) ([]netip.Addr, error) {
		if calls.Add(1) == 1 {
			return fixed("93.184.215.14")(ctx, h)
		}
		return fixed("127.0.0.1")(ctx, h)
	}}
	if err := p.CheckURL(t.Context(), "http://rebind.example.com:"+port); err != nil {
		t.Fatal(err)
	}
	if c, err := p.DialContext(t.Context(), "tcp", "rebind.example.com:"+port); !errors.Is(err, ErrBlocked) {
		t.Fatalf("got %v, %v", c, err)
	}
	if hits.Load() != 0 {
		t.Error("the internal service was reached")
	}
}

func TestDialResolvesOnce(t *testing.T) {
	l, _ := listen(t)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	var calls atomic.Int32
	p := Policy{Allow: []string{"app.example.test"}, resolve: func(ctx context.Context, h string) ([]netip.Addr, error) {
		calls.Add(1)
		return fixed("127.0.0.1")(ctx, h)
	}}
	c, err := p.DialContext(t.Context(), "tcp", "app.example.test:"+port)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if calls.Load() != 1 {
		t.Errorf("%d resolutions", calls.Load())
	}
	if _, err := p.DialContext(t.Context(), "udp", "app.example.test:"+port); err == nil {
		t.Error("udp accepted")
	}
}
