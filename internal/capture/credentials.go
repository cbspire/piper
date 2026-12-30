package capture

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"

	"github.com/cbspire/piper/internal/model"
)

// credentialHeaders are added to the requests for one origin. The browser asks
// again for each redirect, so they never follow one to another origin.
type credentialHeaders struct {
	origin string
	list   map[string]string
}

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// prepareCredentials binds credentials to the origin of the page. Cookies are
// always host-only, whatever domain they were given for.
func prepareCredentials(u *url.URL, c model.Credentials) (*credentialHeaders, []*network.CookieParam, error) {
	origin := originOf(u)
	list := c.Cookies
	h := &credentialHeaders{origin: origin, list: map[string]string{}}
	for name, value := range c.Headers {
		if !headerName.MatchString(name) || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
			return nil, nil, fmt.Errorf("the header %q is not valid", name)
		}
		switch strings.ToLower(name) {
		case "host", "content-length", "connection", "transfer-encoding", "upgrade", "proxy-authorization":
			return nil, nil, fmt.Errorf("the header %q cannot be set", name)
		case "cookie":
			parsed, err := http.ParseCookie(value)
			if err != nil {
				return nil, nil, errors.New("the Cookie header is not valid")
			}
			for _, p := range parsed {
				list = append(list, model.Cookie{Name: p.Name, Value: p.Value})
			}
		default:
			h.list[name] = value
		}
	}
	if len(h.list) == 0 {
		h = nil
	}
	host := strings.ToLower(u.Hostname())
	scheme, port := network.CookieSourceSchemeNonSecure, int64(80)
	if u.Scheme == "https" {
		scheme, port = network.CookieSourceSchemeSecure, 443
	}
	if n, err := strconv.ParseInt(u.Port(), 10, 32); err == nil {
		port = n
	}
	var cookies []*network.CookieParam
	for _, k := range list {
		if k.Name == "" {
			return nil, nil, errors.New("a cookie has no name")
		}
		if d := strings.ToLower(strings.TrimPrefix(k.Domain, ".")); d != "" && d != host && !strings.HasSuffix(host, "."+d) {
			return nil, nil, fmt.Errorf("the cookie %q is for %s, not for the page", k.Name, k.Domain)
		}
		path := k.Path
		if path == "" {
			path = "/"
		}
		cookies = append(cookies, &network.CookieParam{
			Name: k.Name, Value: k.Value, URL: origin + "/", Path: path, Secure: u.Scheme == "https",
			// With the port-bound cookies turned on at launch, these keep the
			// cookie away from other services on the same host.
			SourceScheme: scheme, SourcePort: port,
		})
	}
	return h, cookies, nil
}

// originOf returns the origin the way the browser writes it.
func originOf(u *url.URL) string {
	host, port := strings.ToLower(u.Host), u.Port()
	if port == "" || u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		host = strings.ToLower(u.Hostname())
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return u.Scheme + "://" + host
}

func (h *credentialHeaders) override(ev *fetch.EventRequestPaused) fetch.ContinueRequestParams {
	p := fetch.ContinueRequestParams{RequestID: ev.RequestID}
	// The pattern already selects the origin; a mistake here would leak.
	u, err := url.Parse(ev.Request.URL)
	if h == nil || err != nil || originOf(u) != h.origin {
		return p
	}
	for name, value := range ev.Request.Headers {
		if !h.sets(name) {
			p.Headers = append(p.Headers, &fetch.HeaderEntry{Name: name, Value: fmt.Sprint(value)})
		}
	}
	for name, value := range h.list {
		p.Headers = append(p.Headers, &fetch.HeaderEntry{Name: name, Value: value})
	}
	return p
}

func (h *credentialHeaders) sets(name string) bool {
	for n := range h.list {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}
