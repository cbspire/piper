// Package capture drives Chromium and turns a URL into pixels and a DOM
// snapshot.
package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"

	"github.com/cbspire/piper/internal/netguard"
)

// defaultMaxPixels is about 1440 x 83000 pixels: half a gigabyte decoded.
const defaultMaxPixels = 120_000_000

const startTimeout = 60 * time.Second

var errClosed = errors.New("the browser session is closed")

// Config of a Browser.
type Config struct {
	ExecPath      string   // empty: search the usual places
	AllowInternal []string // internal hosts the user authorised
	NoSandbox     bool     // only for containers that cannot sandbox; off by default
	MaxPixels     int      // largest screenshot, device pixels; 0 for the default

	// Clock is when the clock of every page starts, whatever the time is. Zero
	// is the time of Launch rounded up to ten minutes, common to all sessions.
	Clock time.Time
}

// Browser is one Chromium process with its own temporary profile and guarded
// network proxy.
type Browser struct {
	config  Config
	policy  netguard.Policy
	proxy   *netguard.Proxy
	version string
	agent   string // default user agent, without the headless marker
	watch   time.Duration
	shot    time.Duration // for one picture, see shotTime

	ctx       context.Context // of the process
	cancel    context.CancelFunc
	stopProxy func() bool

	closeOnce sync.Once
	timings   Timings
	hopeless  sync.Map // URLs of files that a reload did not bring
}

// Launch starts Chromium. Close must be called. Cancelling ctx also kills the
// process.
func Launch(ctx context.Context, c Config) (*Browser, error) {
	path, err := FindChromium(c.ExecPath)
	if err != nil {
		return nil, err
	}
	if c.MaxPixels <= 0 {
		c.MaxPixels = defaultMaxPixels
	}
	if c.Clock.IsZero() {
		// Not in the past, or the cookies a script sets could be born expired.
		c.Clock = time.Now().Truncate(10 * time.Minute).Add(10 * time.Minute)
	}
	policy := netguard.Policy{Allow: c.AllowInternal}
	proxy, err := netguard.StartProxy(policy)
	if err != nil {
		return nil, fmt.Errorf("cannot start the network guard: %w", err)
	}

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, flags(path, proxy.Addr(), c.NoSandbox)...)
	silent := func(string, ...any) {}
	bctx, cancelBrowser := chromedp.NewContext(allocCtx, chromedp.WithLogf(silent), chromedp.WithErrorf(silent))
	b := &Browser{
		config: c, policy: policy, proxy: proxy, ctx: bctx, watch: watchTime, shot: shotTime,
		cancel: func() { cancelBrowser(); cancelAlloc() },
	}
	b.stopProxy = context.AfterFunc(ctx, func() { proxy.Close() })

	// The first call binds the life of the process to its context, so the time
	// limit has to come from outside.
	timer := time.AfterFunc(startTimeout, cancelAlloc)
	err = chromedp.Do(bctx)
	timer.Stop()
	if err == nil {
		var v browser.GetVersionResult
		if v, err = chromedp.CallBrowser(bctx, browser.GetVersion, cdp.Empty{}); err == nil {
			b.version = strings.Replace(v.Product, "HeadlessChrome", "Chrome", 1)
			b.agent = strings.Replace(v.UserAgent, "HeadlessChrome", "Chrome", 1)
			return b, nil
		}
	}
	b.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, fmt.Errorf("cannot start %s: %w", path, err)
}

// Version returns the product and version, such as "Chrome/140.0.0.0".
func (b *Browser) Version() string { return b.version }

// Timings tells where the time of the browser went.
func (b *Browser) Timings() []Timing { return b.timings.List() }

// Close kills the process and removes the profile.
func (b *Browser) Close() error {
	b.closeOnce.Do(func() {
		b.cancel()
		b.stopProxy()
		b.proxy.Close()
	})
	return nil
}

func flags(path, proxy string, noSandbox bool) []chromedp.ExecAllocatorOption {
	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(path),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		// The environment can hold secrets that a web page has no use for.
		chromedp.NoInheritEnv,
		chromedp.Env(environment()...),
	}
	for _, f := range []struct {
		name  string
		value any
	}{
		{"headless", "new"},
		// Always explicit: chromedp turns the sandbox off by itself for root.
		{"no-sandbox", noSandbox},

		// Network: everything goes through the guard.
		{"proxy-server", "http://" + proxy},
		{"proxy-bypass-list", "<-loopback>"},
		{"disable-quic", true},
		{"force-webrtc-ip-handling-policy", "disable_non_proxied_udp"},
		{"webrtc-ip-handling-policy", "disable_non_proxied_udp"},
		{"disable-background-networking", true},
		{"disable-component-update", true},
		{"disable-domain-reliability", true},
		{"disable-client-side-phishing-detection", true},
		{"disable-sync", true},
		{"no-pings", true},
		{"metrics-recording-only", true},
		{"dns-prefetch-disable", true},

		// Rendering that does not depend on the machine or on timing.
		{"force-color-profile", "srgb"},
		{"font-render-hinting", "none"},
		{"disable-lcd-text", true},
		// Without these a picture can be taken before all its tiles are painted.
		{"run-all-compositor-stages-before-draw", true},
		{"disable-new-content-rendering-timeout", true},
		{"disable-gpu-rasterization", true}, // dithers gradients by tile
		// The result does not depend on the graphics card, as in a container, and
		// the tiles of all the pages do not stay in its memory.
		{"disable-gpu-compositing", true},
		{"hide-scrollbars", true},
		{"disable-partial-raster", true},
		{"disable-checker-imaging", true},
		{"disable-image-animation-resync", true},
		{"disable-background-timer-throttling", true},
		{"disable-backgrounding-occluded-windows", true},
		{"disable-renderer-backgrounding", true},
		{"blink-settings", "imageAnimationPolicy=2"},

		// A quiet process.
		{"mute-audio", true},
		{"disable-breakpad", true},
		{"disable-crash-reporter", true},
		{"disable-default-apps", true},
		{"disable-extensions", true},
		// Chrome has some of its own, and a web page for its address bar, each in
		// a process that nothing here needs.
		{"disable-component-extensions-with-background-pages", true},
		{"disable-hang-monitor", true},
		{"disable-prompt-on-repost", true},
		{"disable-dev-shm-usage", true},
		{"password-store", "basic"},
		{"use-mock-keychain", true},
		{"disable-features", "Translate,OptimizationHints,MediaRouter,DialMediaRouteProvider,AutofillServerCommunication,HttpsUpgrades,InterestFeedContentSuggestions,PaintHolding,WebUIOmniboxPopup,WebUIOmniboxAimPopup"},
		// Credentials belong to one origin, port and scheme included.
		{"enable-features", "EnablePortBoundCookies,EnableSchemeBoundCookies"},
	} {
		opts = append(opts, chromedp.Flag(f.name, f.value))
	}
	return opts
}

func environment() []string {
	var out []string
	for _, name := range []string{
		"HOME", "PATH", "USER", "LOGNAME", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "TZ",
		"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_DIRS",
		"FONTCONFIG_PATH", "FONTCONFIG_FILE", "LD_LIBRARY_PATH",
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
		"PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)",
	} {
		if v, ok := os.LookupEnv(name); ok {
			out = append(out, name+"="+v)
		}
	}
	return out
}
