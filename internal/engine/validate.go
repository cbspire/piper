package engine

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/model"
)

var (
	localeRE   = regexp.MustCompile(`^[A-Za-z]{2,8}([-_][A-Za-z0-9]{1,8}){0,4}$`)
	viewNameRE = regexp.MustCompile(`^[A-Za-z0-9 ._@x-]{1,40}$`)
	tokenRE    = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$") // RFC 9110 token
)

// ValidateURL accepts absolute http and https URLs. Whether the address can be
// reached is decided later by the network policy.
func ValidateURL(raw string) error {
	if len(raw) > 8192 {
		return errors.New("the URL is too long")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("not a valid URL") // the parser's message repeats the URL, secrets included
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("the URL must start with http:// or https://")
	}
	if u.Hostname() == "" {
		return errors.New("the URL has no host")
	}
	return nil
}

// ValidateOptions checks every bound. All the interfaces go through it, so a
// request from the network cannot ask for an unreasonable amount of work.
func ValidateOptions(o model.Options) error {
	v := o.Viewport
	switch {
	case v.Width < 200 || v.Width > 5120 || v.Height < 200 || v.Height > 5120:
		return errors.New("viewport: width and height must be between 200 and 5120")
	case !(v.DPR >= 0.5 && v.DPR <= 4):
		return errors.New("viewport: the device pixel ratio must be between 0.5 and 4")
	case v.Name != "" && !viewNameRE.MatchString(v.Name):
		return errors.New("viewport: invalid name")
	case o.ColorScheme != "light" && o.ColorScheme != "dark":
		return errors.New("colorScheme must be light or dark")
	case o.WaitUntil != "load" && o.WaitUntil != "networkidle":
		return errors.New("waitUntil must be load or networkidle")
	case o.WaitExtra < 0 || o.WaitExtra > time.Minute:
		return errors.New("waitExtra must be between 0 and 1m")
	case o.NavTimeout < time.Second || o.NavTimeout > 5*time.Minute:
		return errors.New("navTimeout must be between 1s and 5m")
	case o.Timeout < 5*time.Second || o.Timeout > 30*time.Minute:
		return errors.New("timeout must be between 5s and 30m")
	case !(o.Threshold >= 0 && o.Threshold <= 1):
		return errors.New("threshold must be between 0 and 1")
	case o.MinRegionArea < 0 || o.MinRegionArea > 1_000_000:
		return errors.New("minRegionArea must be between 0 and 1000000")
	case o.MaxVerify < 0 || o.MaxVerify > 1000:
		return errors.New("maxVerify must be between 0 and 1000")
	case o.VerifyBudget < time.Second || o.VerifyBudget > 25*time.Minute:
		return errors.New("verifyBudget must be between 1 second and 25 minutes")
	case len(o.UserAgent) > 512 || hasControl(o.UserAgent):
		return errors.New("userAgent is too long or has control characters")
	case o.Locale != "" && !localeRE.MatchString(o.Locale):
		return errors.New("locale must look like en-GB")
	case len(o.IgnoreRegions) > 100:
		return errors.New("at most 100 ignoreRegions")
	case len(o.AllowInternal) > 50:
		return errors.New("at most 50 allowInternal hosts")
	}
	for _, r := range o.IgnoreRegions {
		for _, n := range []float64{r.X, r.Y, r.W, r.H} {
			if math.IsNaN(n) || n < 0 || n > 1e6 {
				return errors.New("ignoreRegions: numbers must be between 0 and 1000000")
			}
		}
	}
	for name, list := range map[string][]string{
		"ignoreSelectors": o.IgnoreSelectors, "hideSelectors": o.HideSelectors, "waitSelector": {o.WaitSelector},
	} {
		if len(list) > 50 {
			return fmt.Errorf("at most 50 %s", name)
		}
		for _, s := range list {
			if len(s) > 1000 || hasControl(s) || (name != "waitSelector" && strings.TrimSpace(s) == "") {
				return fmt.Errorf("%s: empty, too long or with control characters", name)
			}
		}
	}
	if err := validateCredentials(o.Reference); err != nil {
		return fmt.Errorf("reference credentials: %w", err)
	}
	if err := validateCredentials(o.Target); err != nil {
		return fmt.Errorf("target credentials: %w", err)
	}
	return nil
}

func validateCredentials(c model.Credentials) error {
	if len(c.Headers) > 50 || len(c.Cookies) > 100 {
		return errors.New("too many headers or cookies")
	}
	for k, v := range c.Headers {
		if !tokenRE.MatchString(k) || len(k) > 200 {
			return errors.New("invalid header name")
		}
		if len(v) > 16<<10 || hasControl(v) {
			return fmt.Errorf("invalid value for header %s", k)
		}
		switch strings.ToLower(k) {
		case "host", "content-length", "connection", "transfer-encoding", "upgrade", "te", "trailer", "proxy-authorization":
			return fmt.Errorf("header %s cannot be set", k)
		}
	}
	for _, ck := range c.Cookies {
		if !tokenRE.MatchString(ck.Name) || len(ck.Name) > 200 {
			return errors.New("invalid cookie name")
		}
		if len(ck.Value) > 8<<10 || hasControl(ck.Value) || strings.Contains(ck.Value, ";") {
			return fmt.Errorf("invalid value for cookie %s", ck.Name)
		}
		if hasControl(ck.Domain+ck.Path) || len(ck.Domain) > 253 || len(ck.Path) > 1000 {
			return fmt.Errorf("invalid domain or path for cookie %s", ck.Name)
		}
	}
	return nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
