package engine

import (
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

const redactedMark = "REDACTED"

var (
	urlRE = regexp.MustCompile(`(?i)https?://[^\s"'<>\\)\x60]+`)
	// Names are compared in lower case with - and _ removed.
	secretNameRE = regexp.MustCompile(`token|secret|passw|passphrase|pwd|apikey|accesskey|privatekey|signature|credential|session|jwt`)
	secretNames  = map[string]bool{"key": true, "sig": true, "sid": true, "code": true, "pass": true, "hmac": true, "ticket": true, "auth": true, "oauth": true, "authorization": true, "otp": true}
)

func secretParam(name, value string) bool {
	if value == "" {
		return false
	}
	n := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(name))
	return secretNames[n] || secretNameRE.MatchString(n) || strings.HasPrefix(value, "eyJ")
}

// redactQuery replaces secret values and keeps everything else, order and
// encoding included, as it was.
func redactQuery(q string) (string, []string) {
	var secrets []string
	parts := strings.Split(q, "&")
	for i, p := range parts {
		k, v, ok := strings.Cut(p, "=")
		name, err := url.QueryUnescape(k)
		if err != nil {
			name = k
		}
		if ok && v != redactedMark && secretParam(name, v) {
			secrets = append(secrets, v)
			if d, err := url.QueryUnescape(v); err == nil && d != v {
				secrets = append(secrets, d)
			}
			parts[i] = k + "=" + redactedMark
		}
	}
	return strings.Join(parts, "&"), secrets
}

func redactURL(raw string) (string, []string) {
	u, err := url.Parse(raw)
	if err != nil {
		// Not parseable: drop everything that could hold a secret.
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		if s, rest, ok := strings.Cut(raw, "://"); ok {
			if at := strings.LastIndex(rest, "@"); at >= 0 {
				raw = s + "://" + rest[at+1:]
			}
		}
		return raw, nil
	}
	var secrets []string
	if u.User != nil {
		if p, ok := u.User.Password(); ok {
			secrets = append(secrets, p)
		}
		u.User = nil
	}
	q, s := redactQuery(u.RawQuery)
	u.RawQuery = q
	secrets = append(secrets, s...)
	if strings.Contains(u.Fragment, "=") {
		f, s := redactQuery(u.EscapedFragment())
		if len(s) > 0 {
			u.Fragment, u.RawFragment = f, ""
			secrets = append(secrets, s...)
		}
	}
	if len(secrets) == 0 && !strings.Contains(raw, "@") {
		return raw, nil // untouched, not even normalised
	}
	return u.String(), secrets
}

// RedactURL removes the user info and the values of the query parameters that
// look like secrets. Everything that is stored or shown uses it.
func RedactURL(raw string) string {
	s, _ := redactURL(raw)
	return s
}

// redactor hides the secrets of one request wherever they show up.
type redactor struct{ secrets *strings.Replacer }

func newRedactor(o model.Options, urls ...string) redactor {
	seen := map[string]bool{}
	add := func(s string) {
		// Shorter values would also hit ordinary words.
		if len(s) >= 6 && s != redactedMark {
			seen[s] = true
		}
	}
	for _, u := range urls {
		_, s := redactURL(u)
		for _, v := range s {
			add(v)
		}
	}
	for _, c := range []model.Credentials{o.Reference, o.Target} {
		for _, v := range c.Headers {
			add(v)
			if _, tok, ok := strings.Cut(v, " "); ok { // "Bearer x"
				add(tok)
			}
		}
		for _, ck := range c.Cookies {
			add(ck.Value)
		}
	}
	list := make([]string, 0, len(seen))
	for s := range seen {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	var pairs []string
	for _, s := range list {
		pairs = append(pairs, s, redactedMark)
	}
	return redactor{strings.NewReplacer(pairs...)}
}

func (r redactor) text(s string) string {
	if strings.Contains(s, "://") {
		s = urlRE.ReplaceAllStringFunc(s, RedactURL)
	}
	return r.secrets.Replace(s)
}

// redactedError keeps the chain for errors.Is with a clean message.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

func (r redactor) error(err error) error {
	if err == nil {
		return nil
	}
	msg := r.text(err.Error())
	if msg == err.Error() {
		return err
	}
	return &redactedError{msg, err}
}

// report cleans every string of a report in place.
func (r redactor) report(rep *model.Report) {
	rep.Options.Reference, rep.Options.Target = model.Credentials{}, model.Credentials{}
	r.walk(reflect.ValueOf(rep).Elem())
}

func (r redactor) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			if s := v.String(); s != "" {
				v.SetString(r.text(s))
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			r.walk(v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			r.walk(v.Index(i))
		}
	case reflect.Struct:
		if v.Type().PkgPath() == "time" {
			return
		}
		for i := range v.NumField() {
			r.walk(v.Field(i))
		}
	}
}
