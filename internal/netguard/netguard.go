// Package netguard keeps captured pages away from internal networks.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrBlocked is returned for destinations the policy refuses.
var ErrBlocked = errors.New("destination is not a public address")

const (
	resolveTimeout = 10 * time.Second
	dialTimeout    = 15 * time.Second
)

// Policy decides which hosts can be reached. Allow holds "host" or "host:port".
type Policy struct {
	Allow []string

	resolve  func(ctx context.Context, host string) ([]netip.Addr, error) // nil: the system resolver
	selfPort uint16                                                       // loopback port that is never reachable: the proxy itself
}

// CheckURL validates scheme, host and resolved addresses before navigation.
func (p Policy) CheckURL(ctx context.Context, raw string) error {
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r == '\\' {
			return errors.New("the URL contains a space, a backslash or a control character")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", errors.Unwrap(err))
	}
	port := u.Port()
	switch u.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	default:
		return fmt.Errorf("unsupported URL scheme %q: only http and https can be captured", u.Scheme)
	}
	if u.User != nil || u.Opaque != "" {
		return errors.New("the URL must not contain a user name or password: use the credentials options")
	}
	if u.Hostname() == "" {
		return errors.New("the URL has no host")
	}
	_, err = p.addresses(ctx, u.Hostname(), port)
	return err
}

// DialContext resolves once, validates every address and dials the validated
// one, so that a second DNS answer cannot change the destination.
func (p Policy) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("network %q is not supported", network)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	dests, err := p.addresses(ctx, host, port)
	if err != nil {
		return nil, err
	}
	var firstErr error
	for i, dest := range dests {
		// Leave time for the other addresses when the first ones do not answer.
		d := net.Dialer{Timeout: dialTimeout}
		if deadline, ok := ctx.Deadline(); ok {
			d.Timeout = time.Until(deadline) / time.Duration(len(dests)-i)
		}
		c, err := d.DialContext(ctx, network, dest.String())
		if err == nil {
			return c, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

// addresses returns the validated destinations of a host.
func (p Policy) addresses(ctx context.Context, host, port string) ([]netip.AddrPort, error) {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, fmt.Errorf("invalid port %q", port)
	}
	name, ip, err := parseHost(host)
	if err != nil {
		return nil, err
	}
	allowed := p.allowed(name, uint16(n))

	addrs := []netip.Addr{ip}
	if !ip.IsValid() {
		rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		defer cancel()
		if addrs, err = p.lookup(rctx, name); err != nil {
			return nil, fmt.Errorf("cannot resolve %s: %w", name, err)
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("cannot resolve %s: no address", name)
		}
	}
	dests := make([]netip.AddrPort, 0, len(addrs))
	for _, a := range addrs {
		a = a.Unmap()
		switch {
		case p.selfPort != 0 && uint16(n) == p.selfPort && (a.IsLoopback() || a.IsUnspecified()):
			return nil, blocked(name, a)
		case !allowed && !isPublic(a):
			return nil, blocked(name, a)
		case allowed && !ip.IsValid() && isMetadata(a):
			// An authorised name does not authorise the credentials endpoint of
			// a cloud: that takes the literal address.
			return nil, blocked(name, a)
		}
		dests = append(dests, netip.AddrPortFrom(a, uint16(n)))
	}
	return dests, nil
}

func (p Policy) lookup(ctx context.Context, name string) ([]netip.Addr, error) {
	if p.resolve != nil {
		return p.resolve(ctx, name)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
}

func blocked(name string, a netip.Addr) error {
	if name == a.String() {
		return fmt.Errorf("%w: %s", ErrBlocked, name)
	}
	return fmt.Errorf("%w: %s resolves to %s", ErrBlocked, name, a)
}

// allowed reports whether the user authorised this exact host.
func (p Policy) allowed(name string, port uint16) bool {
	for _, entry := range p.Allow {
		host, want := splitEntry(strings.TrimSpace(entry))
		n, _, err := parseHost(host)
		if err != nil || n != name {
			continue
		}
		if want == "" || want == strconv.Itoa(int(port)) {
			return true
		}
	}
	return false
}

// splitEntry splits "host", "host:port", "[v6]", "[v6]:port" and bare "v6".
func splitEntry(s string) (host, port string) {
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, p
	}
	return strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"), ""
}

// parseHost normalises a host the way browsers do. For an address, in any of
// the notations inet_aton accepts, name is its canonical form.
func parseHost(host string) (name string, ip netip.Addr, err error) {
	if host == "" {
		return "", ip, errors.New("empty host")
	}
	if strings.Contains(host, ":") {
		a, err := netip.ParseAddr(host)
		if err != nil || a.Zone() != "" {
			return "", ip, fmt.Errorf("invalid IPv6 address %q", host)
		}
		a = a.Unmap()
		return a.String(), a, nil
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c >= 0x80 {
			return "", ip, fmt.Errorf("host %q is not ASCII: write it in its xn-- form", host)
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return "", ip, fmt.Errorf("invalid character %q in host", c)
		}
	}
	name = strings.TrimSuffix(strings.ToLower(host), ".")
	if name == "" || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return "", ip, fmt.Errorf("invalid host %q", host)
	}
	last := name[strings.LastIndexByte(name, '.')+1:]
	if _, err := parseNumber(last); err != nil && !allDigits(last) {
		return name, ip, nil
	}
	a, err := parseIPv4(name)
	if err != nil {
		return "", ip, fmt.Errorf("invalid IPv4 address %q", host)
	}
	return a.String(), a, nil
}

// parseIPv4 follows the WHATWG URL parser: one to four decimal, octal or
// hexadecimal parts, the last one filling the remaining bytes.
func parseIPv4(s string) (netip.Addr, error) {
	bad := errors.New("invalid IPv4 address")
	parts := strings.Split(s, ".")
	if len(parts) > 4 {
		return netip.Addr{}, bad
	}
	var v uint64
	for i, part := range parts {
		n, err := parseNumber(part)
		if err != nil {
			return netip.Addr{}, bad
		}
		if i < len(parts)-1 {
			if n > 255 {
				return netip.Addr{}, bad
			}
			v |= n << (8 * (3 - i))
			continue
		}
		if n >= 1<<(8*(5-len(parts))) {
			return netip.Addr{}, bad
		}
		v |= n
	}
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), nil
}

func parseNumber(s string) (uint64, error) {
	base := 10
	switch {
	case s == "":
		return 0, strconv.ErrSyntax
	case strings.HasPrefix(s, "0x"):
		if s = s[2:]; s == "" {
			return 0, nil
		}
		base = 16
	case len(s) > 1 && s[0] == '0':
		base = 8
	}
	return strconv.ParseUint(s, base, 64)
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
