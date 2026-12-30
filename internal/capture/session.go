package capture

import (
	"cmp"
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/netguard"
)

//go:embed page.js
var pageScript string

const (
	defaultNavTimeout = 45 * time.Second
	idleQuiet         = 500 * time.Millisecond  // without traffic
	idleStuck         = 2500 * time.Millisecond // same requests pending: long polling
	idleLimit         = 15 * time.Second        // after the load event
	settleTimeout     = 90 * time.Second        // scrolling and stabilising
	closeTimeout      = 10 * time.Second

	maxScrollSteps = 150
	maxScrollTime  = 25 * time.Second

	// Between the first picture and the freeze, which makes clocks tick once
	// more: enough to see what moves by itself.
	watchTime = 800 * time.Millisecond

	// A selector that is still missing after this may need the slow timers.
	selectorPatience = 3 * time.Second
)

// Session is one page open in an isolated browser context.
type Session struct {
	browser *Browser
	ctx     context.Context // of the tab
	cancel  context.CancelFunc
	target  *chromedp.Target
	key     string // name of the page.js object

	url      string
	options  model.Options
	viewport model.Viewport
	headers  *credentialHeaders

	mu       sync.Mutex // one operation at a time
	captured *index     // what the last Capture knew
	early    *fingerprint
	injected int
	css      string          // of SetCSS
	asked    map[Point][]int // what HitTest found since the last Capture
	sheet    int             // calls of SetCSS
	states   []*sums         // the last ones that were taken
	like     *likeness

	state sync.Mutex // guards what the event listener writes
	events
	closeOnce sync.Once
	helpers   sync.WaitGroup
}

type events struct {
	mainFrame   cdp.FrameID
	navigations int
	requested   string // last URL asked for the main document, redirects included
	committed   *cdp.Frame
	loaders     map[cdp.LoaderID]bool
	domReady    bool
	loaded      bool
	status      int64
	files       map[network.RequestID]string // URLs of style sheets and scripts on their way
	lost        []string                     // the ones that failed in a way that can pass
	retryAfter  string                       // what a site that is busy asks for
	refused     string                       // the guard refused the document
	failed      string                       // the guard could not reach the document
	inflight    map[network.RequestID]bool
	lastTraffic time.Time
	hosts       map[string]bool
	sheets      map[cdp.StyleSheetID]*css.StyleSheetHeader
	children    []*chromedp.Target
	warnings    []string
	closing     bool
}

// Open navigates to a URL, waits, scrolls and stabilises the page.
func (b *Browser) Open(ctx context.Context, rawURL string, o model.Options, cred model.Credentials) (*Session, error) {
	if err := b.policy.CheckURL(ctx, rawURL); err != nil {
		return nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	headers, cookies, err := prepareCredentials(u, cred)
	if err != nil {
		return nil, err
	}
	v := o.Viewport
	if v.Width <= 0 || v.Height <= 0 {
		return nil, fmt.Errorf("invalid viewport %dx%d", v.Width, v.Height)
	}
	if v.DPR <= 0 {
		v.DPR = 1
	}
	if o.NavTimeout <= 0 {
		o.NavTimeout = defaultNavTimeout
	}

	s := &Session{browser: b, key: "__" + rand.Text(), url: rawURL, options: o, viewport: v, headers: headers}
	s.inflight = map[network.RequestID]bool{}
	s.loaders = map[cdp.LoaderID]bool{}
	s.files = map[network.RequestID]string{}
	s.hosts = map[string]bool{}
	s.sheets = map[cdp.StyleSheetID]*css.StyleSheetHeader{}
	s.ctx, s.cancel = chromedp.NewContext(b.ctx, chromedp.WithNewBrowserContext(),
		chromedp.WithListener(s.onEvent), chromedp.WithChildTargets(s.prepareChild))

	if err := s.open(ctx, cookies); err != nil {
		s.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return s, nil
}

func (s *Session) open(ctx context.Context, cookies []*network.CookieParam) error {
	stop := context.AfterFunc(ctx, func() { go s.cancel() })
	err := chromedp.Do(s.ctx)
	stop()
	if err != nil {
		return fmt.Errorf("cannot open a tab: %w", err)
	}
	s.target = chromedp.FromContext(s.ctx).Target
	s.state.Lock()
	s.mainFrame = cdp.FrameID(s.target.TargetID)
	s.state.Unlock()

	ctx, done := s.operation(ctx)
	defer done()
	if err := s.emulate(ctx, cookies); err != nil {
		return fmt.Errorf("cannot set the emulation up: %w", err)
	}

	navCtx, cancel := context.WithTimeout(ctx, s.options.NavTimeout)
	defer cancel()
	if err := s.navigate(navCtx); err != nil {
		if ctx.Err() == nil && navCtx.Err() != nil {
			return fmt.Errorf("%s did not answer within %s", s.url, s.options.NavTimeout)
		}
		return err
	}

	for range maxBusy {
		d, busy := s.busy()
		if !busy {
			break
		}
		if err := pause(navCtx, d); err != nil {
			break // it stays a page with an error status, and has a warning
		}
		if err := s.navigate(navCtx); err != nil {
			return err
		}
	}

	// A page can navigate by itself while it is being prepared: start again.
	reloaded := false
	for attempt := 1; ; attempt++ {
		before := s.navigationCount()
		err := s.prepare(ctx, navCtx)
		if gerr := s.documentError(); gerr != nil {
			return gerr
		}
		if s.navigationCount() == before {
			if err != nil || reloaded || !s.incomplete() {
				return err
			}
			// Without a style sheet or a script it is another page.
			reloaded = true
			if err := pause(ctx, lostTime); err != nil {
				return err
			}
			if err := s.navigate(ctx); err != nil {
				return err
			}
			attempt--
			continue
		}
		if attempt == 4 {
			return errors.New("the page keeps navigating to other pages")
		}
	}
}

const lostTime = time.Second

// incomplete tells whether files are missing that a reload could bring. After
// the reload the ones still missing are part of what the site is.
func (s *Session) incomplete() bool {
	s.state.Lock()
	lost := slices.Clone(s.lost)
	s.state.Unlock()
	again := false
	for _, f := range lost {
		if _, known := s.browser.hopeless.LoadOrStore(f, true); !known {
			again = true
		}
	}
	return again
}

const (
	maxBusy  = 2 // times that a page is asked for again
	busyTime = 5 * time.Second
	busyMax  = 30 * time.Second
)

// busy tells whether the site asked to come back later, and when.
func (s *Session) busy() (time.Duration, bool) {
	s.state.Lock()
	defer s.state.Unlock()
	n, err := strconv.Atoi(strings.TrimSpace(s.retryAfter))
	d := time.Duration(n) * time.Second
	switch {
	case s.status != 429 && s.status != 503, err == nil && (n < 0 || d > busyMax):
		return 0, false
	case err == nil:
		return d, true
	}
	return busyTime, s.status == 429
}

// operation ties a context to the life of the tab.
func (s *Session) operation(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(s.ctx, func() { cancel(errClosed) })
	return ctx, func() { stop(); cancel(nil) }
}

// Close disposes of the browser context.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.state.Lock()
		s.closing = true
		s.state.Unlock()
		s.cancel()
		s.helpers.Wait()
	})
	return nil
}

func call[P, R any](ctx context.Context, s *Session, c cdp.Command[P, R], p P) (R, error) {
	r, err := cdp.Call(ctx, s.target, c, p)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
	}
	return r, err
}

func ref[T any](v T) *T { return &v }

func (s *Session) emulate(ctx context.Context, cookies []*network.CookieParam) error {
	var errs []error
	try := func(_ cdp.Empty, err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	bctx := chromedp.FromContext(s.ctx)
	v := s.viewport
	_, err := cdp.Call(ctx, bctx.Browser, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
		Behavior: browser.SetDownloadBehaviorBehaviorDeny, BrowserContextID: bctx.BrowserContextID,
	})
	try(cdp.Empty{}, err)
	try(call(ctx, s, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width: int64(v.Width), Height: int64(v.Height), DeviceScaleFactor: v.DPR, Mobile: v.Mobile,
		ScreenWidth: int64(v.Width), ScreenHeight: int64(v.Height),
		// Hidden bars still get the room of scrollbar-gutter; overlay ones do not.
		ScrollbarType: emulation.SetDeviceMetricsOverrideScrollbarTypeOverlay,
	}))
	if v.Mobile {
		try(call(ctx, s, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: true, MaxTouchPoints: 5}))
	}
	try(call(ctx, s, emulation.SetUserAgentOverride, s.agent()))
	try(call(ctx, s, emulation.SetLocaleOverride, emulation.SetLocaleOverrideParams{Locale: strings.ReplaceAll(s.locale(), "-", "_")}))
	try(call(ctx, s, emulation.SetEmulatedMedia, s.media()))
	try(call(ctx, s, emulation.SetFocusEmulationEnabled, emulation.SetFocusEmulationEnabledParams{Enabled: true}))
	if _, err := call(ctx, s, page.AddScriptToEvaluateOnNewDocument, s.script()); err != nil {
		errs = append(errs, err)
	}
	if len(cookies) > 0 {
		try(call(ctx, s, network.SetCookies, network.SetCookiesParams{Cookies: cookies}))
	}
	if s.headers != nil {
		try(call(ctx, s, fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: s.headers.origin + "/*"}}}))
	}
	return errors.Join(errs...)
}

func (s *Session) script() page.AddScriptToEvaluateOnNewDocumentParams {
	return page.AddScriptToEvaluateOnNewDocumentParams{
		Source: strings.NewReplacer("KEY", strconv.Quote(s.key), "START", strconv.FormatInt(s.browser.config.Clock.UnixMilli(), 10)).Replace(pageScript),
	}
}

func (s *Session) locale() string {
	if s.options.Locale == "" {
		return "en-US"
	}
	return strings.ReplaceAll(s.options.Locale, "_", "-")
}

func (s *Session) media() emulation.SetEmulatedMediaParams {
	scheme := s.options.ColorScheme
	if scheme != "dark" {
		scheme = "light"
	}
	return emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
		{Name: "prefers-color-scheme", Value: scheme},
		{Name: "prefers-reduced-motion", Value: "reduce"},
	}}
}

func (s *Session) agent() emulation.SetUserAgentOverrideParams {
	locale := s.locale()
	p := emulation.SetUserAgentOverrideParams{UserAgent: s.options.UserAgent, AcceptLanguage: locale}
	if base, _, ok := strings.Cut(locale, "-"); ok {
		p.AcceptLanguage += "," + base
	}
	if p.UserAgent != "" {
		return p
	}
	p.UserAgent = s.browser.agent
	major, _, _ := strings.Cut(strings.TrimPrefix(s.browser.version, "Chrome/"), ".")
	meta := &emulation.UserAgentMetadata{
		Brands:   []*emulation.UserAgentBrandVersion{{Brand: "Chromium", Version: major}, {Brand: "Not=A?Brand", Version: "24"}},
		Platform: hintPlatform(s.browser.agent),
	}
	if s.viewport.Mobile {
		p.UserAgent = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + major + ".0.0.0 Mobile Safari/537.36"
		p.Platform = "Linux armv81"
		meta.Platform, meta.PlatformVersion, meta.Mobile = "Android", "10", true
	}
	p.UserAgentMetadata = meta
	return p
}

func hintPlatform(agent string) string {
	switch {
	case strings.Contains(agent, "Mac OS X"):
		return "macOS"
	case strings.Contains(agent, "Windows"):
		return "Windows"
	}
	return "Linux"
}

// prepareChild runs before the first script of a frame of another site or of
// a worker, which live outside the tab.
func (s *Session) prepareChild(ctx context.Context, t *chromedp.Target, info *target.Info) error {
	if info.Type != "iframe" {
		return nil
	}
	s.state.Lock()
	s.children = append(s.children, t)
	s.state.Unlock()
	if _, err := cdp.Call(ctx, t, page.Enable, page.EnableParams{}); err != nil {
		return err
	}
	if _, err := cdp.Call(ctx, t, page.AddScriptToEvaluateOnNewDocument, s.script()); err != nil {
		return err
	}
	if _, err := cdp.Call(ctx, t, emulation.SetUserAgentOverride, s.agent()); err != nil {
		return err
	}
	_, err := cdp.Call(ctx, t, emulation.SetEmulatedMedia, s.media())
	return err
}

// onEvent runs on the goroutine that reads the messages of the tab: it must
// not block or call the browser.
func (s *Session) onEvent(ev any) {
	s.state.Lock()
	defer s.state.Unlock()
	switch ev := ev.(type) {
	case *page.EventFrameNavigated:
		if ev.Frame.ParentID == "" {
			s.navigations++
			s.loaders[ev.Frame.LoaderID] = true
			s.committed, s.domReady, s.loaded = ev.Frame, false, false
			clear(s.inflight)
			s.lost = nil
			s.lastTraffic = time.Now()
		}
	case *page.EventDomContentEventFired:
		s.domReady = true
	case *page.EventLoadEventFired:
		s.domReady, s.loaded = true, true
	case *page.EventJavascriptDialogOpening:
		accept := ev.Type == page.DialogTypeBeforeunload
		s.help(func(ctx context.Context) {
			call(ctx, s, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept})
		})
	case *target.EventTargetCreated:
		if info := ev.TargetInfo; s.mainFrame != "" && string(info.OpenerID) == string(s.mainFrame) {
			s.help(func(ctx context.Context) {
				cdp.Call(ctx, s.browserHandle(), target.CloseTarget, target.CloseTargetParams{TargetID: info.TargetID})
			})
		}
	case *css.EventStyleSheetAdded:
		s.sheets[ev.Header.StyleSheetID] = ev.Header
	case *css.EventStyleSheetRemoved:
		delete(s.sheets, ev.StyleSheetID)

	case *network.EventRequestWillBeSent:
		if u, err := url.Parse(ev.Request.URL); err == nil && u.Hostname() != "" {
			s.hosts[strings.ToLower(u.Hostname())] = true
		}
		if ev.Type == network.ResourceTypeDocument && ev.FrameID == s.mainFrame {
			s.requested = ev.Request.URL
		}
		switch ev.Type {
		case network.ResourceTypeEventSource, network.ResourceTypeWebSocket, network.ResourceTypeMedia, network.ResourceTypePing:
			return
		}
		if !strings.HasPrefix(ev.Request.URL, "http") {
			return
		}
		s.inflight[ev.RequestID] = true
		if ev.Type == network.ResourceTypeStylesheet || ev.Type == network.ResourceTypeScript {
			s.files[ev.RequestID] = ev.Request.URL
		}
		s.lastTraffic = time.Now()
	case *network.EventResponseReceived:
		if ev.Type == network.ResourceTypeDocument && ev.FrameID == s.mainFrame {
			s.status = ev.Response.Status
			s.retryAfter = header(ev.Response.Headers, "Retry-After")
			s.refused = header(ev.Response.Headers, netguard.HeaderBlocked)
			s.failed = header(ev.Response.Headers, netguard.HeaderFailed)
		}
		if f, ok := s.files[ev.RequestID]; ok && slices.Contains([]int64{429, 500, 502, 503, 504}, ev.Response.Status) {
			s.lost = append(s.lost, f)
		}
	case *network.EventLoadingFinished:
		s.finished(ev.RequestID)
	case *network.EventLoadingFailed:
		if f, ok := s.files[ev.RequestID]; ok && !ev.Canceled && ev.BlockedReason == "" && ev.ErrorText != "" {
			s.lost = append(s.lost, f)
		}
		s.finished(ev.RequestID)
	case *fetch.EventRequestPaused:
		p := s.headers.override(ev)
		s.help(func(ctx context.Context) { call(ctx, s, fetch.ContinueRequest, p) })
	}
}

func (s *Session) finished(id network.RequestID) {
	if s.inflight[id] {
		delete(s.inflight, id)
		s.lastTraffic = time.Now()
	}
}

// help runs a reaction to an event outside the listener. The caller holds
// s.state.
func (s *Session) help(fn func(context.Context)) {
	if s.closing || s.target == nil && s.mainFrame == "" {
		return
	}
	s.helpers.Go(func() {
		ctx, cancel := context.WithTimeout(s.ctx, closeTimeout)
		defer cancel()
		fn(ctx)
	})
}

func (s *Session) browserHandle() *chromedp.Browser { return chromedp.FromContext(s.ctx).Browser }

func header(h network.Headers, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return fmt.Sprint(v)
		}
	}
	return ""
}

func (s *Session) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.state.Lock()
	defer s.state.Unlock()
	if !slices.Contains(s.warnings, msg) {
		s.warnings = append(s.warnings, msg)
	}
}

func (s *Session) navigationCount() int {
	s.state.Lock()
	defer s.state.Unlock()
	return s.navigations
}

func (s *Session) navigate(ctx context.Context) error {
	defer s.browser.timings.Start("navigate")()
	r, err := call(ctx, s, page.Navigate, page.NavigateParams{URL: s.url})
	if err != nil {
		return fmt.Errorf("cannot open %s: %w", s.url, err)
	}
	if r.IsDownload {
		return fmt.Errorf("%s is a download, not a page", s.url)
	}
	if err := s.documentError(); err != nil {
		return err
	}
	if r.ErrorText != "" {
		s.state.Lock()
		at := cmp.Or(s.requested, s.url)
		s.state.Unlock()
		return s.failure(at, r.ErrorText)
	}
	// The answer can arrive before the event.
	return s.poll(ctx, func() bool { return s.loaders[r.LoaderID] })
}

// documentError tells whether the guard, and not the site, answered for the
// main document, or whether the browser shows its own error page.
func (s *Session) documentError() error {
	s.state.Lock()
	defer s.state.Unlock()
	at := s.url
	if s.committed != nil && strings.HasPrefix(s.committed.URL, "http") {
		at = s.committed.URL
	}
	switch {
	case s.refused != "":
		return fmt.Errorf("cannot open %s: %w (%s)", at, netguard.ErrBlocked, s.refused)
	case s.failed != "":
		return fmt.Errorf("cannot open %s: %s", at, s.failed)
	case s.committed != nil && s.committed.UnreachableURL != "":
		return s.failure(s.committed.UnreachableURL, "the page did not load")
	}
	return nil
}

func (s *Session) failure(at, text string) error {
	if u, err := url.Parse(at); err == nil && u.Scheme == "https" {
		if slices.Contains(s.browser.proxy.Blocked(), strings.ToLower(u.Hostname())) {
			return fmt.Errorf("cannot open %s: %w", at, netguard.ErrBlocked)
		}
		if why := s.browser.proxy.Failure(u.Hostname()); why != "" {
			return fmt.Errorf("cannot open %s: %s", at, why)
		}
	}
	return fmt.Errorf("cannot open %s: %s", at, text)
}

// poll waits for a condition on the event state.
func (s *Session) poll(ctx context.Context, done func() bool) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		s.state.Lock()
		ok := done()
		s.state.Unlock()
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-tick.C:
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-t.C:
		return nil
	}
}

// prepare brings a loaded document to the state that is captured.
func (s *Session) prepare(ctx, navCtx context.Context) error {
	defer s.browser.timings.Start("prepare page")()
	if err := s.waitLoad(ctx, navCtx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, settleTimeout+s.options.WaitExtra)
	defer cancel()
	o := s.options

	if ok, err := eval[bool](ctx, s, "fonts(5000)"); err != nil {
		return err
	} else if !ok {
		s.warn("some web fonts did not load in time")
	}
	if o.WaitSelector != "" {
		if err := s.waitSelector(ctx, navCtx); err != nil {
			return err
		}
	}
	if o.WaitExtra > 0 {
		if err := pause(ctx, o.WaitExtra); err != nil {
			return err
		}
	}

	bad, err := eval[[]string](ctx, s, "hide(%s)", nonNil(o.HideSelectors))
	if err != nil {
		return err
	}
	for _, sel := range bad {
		s.warn("the selector to hide %q is not valid", sel)
	}
	if err := s.everywhere(ctx, "hold()"); err != nil {
		return err
	}
	if o.Scroll {
		done := s.browser.timings.Start("scroll page")
		gaveUp, err := eval[bool](ctx, s, "scroll(%s, %s)", maxScrollSteps, maxScrollTime.Milliseconds())
		done()
		if err != nil {
			return err
		}
		if gaveUp {
			s.warn("the page keeps growing while it is scrolled: only its first part was loaded")
		}
		if err := s.waitIdle(ctx, 5*time.Second, false); err != nil {
			return err
		}
	}
	wait := 8000
	s.state.Lock()
	if !s.loaded {
		wait = 1000 // they had the whole navigation time already
	}
	s.state.Unlock()
	done := s.browser.timings.Start("wait for images")
	left, err := eval[int](ctx, s, "images(%s)", wait)
	done()
	if err != nil {
		return err
	}
	if left > 0 {
		s.warn("%d images did not load in time", left)
	}
	if err := s.everywhere(ctx, "resetCarousels()"); err != nil {
		return err
	}
	if err := s.everywhere(ctx, "settle()"); err != nil {
		return err
	}

	// Content that still moves by itself shows between this picture and the
	// one Capture takes after the freeze.
	img, err := s.shoot(ctx, nil)
	if err != nil {
		return err
	}
	s.early = newFingerprint(img)
	if err := pause(ctx, s.browser.watch); err != nil {
		return err
	}
	if err := s.everywhere(ctx, "freeze()"); err != nil {
		return err
	}
	if err := s.everywhere(ctx, "resetCarousels()"); err != nil {
		return err
	}
	return s.everywhere(ctx, "settle()")
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func (s *Session) waitLoad(ctx, navCtx context.Context) error {
	done := s.browser.timings.Start("wait for load")
	err := s.poll(navCtx, func() bool { return s.loaded })
	done()
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case err != nil:
		s.state.Lock()
		ready := s.domReady
		s.state.Unlock()
		if !ready {
			return fmt.Errorf("%s did not load within %s", s.url, s.options.NavTimeout)
		}
		s.warn("the page was still loading after %s", s.options.NavTimeout)
		return nil
	}
	if err := s.documentError(); err != nil {
		return err
	}
	if s.options.WaitUntil == "load" {
		return nil
	}
	return s.waitIdle(ctx, idleLimit, true)
}

func (s *Session) waitIdle(ctx context.Context, limit time.Duration, report bool) error {
	defer s.browser.timings.Start("wait for quiet network")()
	deadline := time.Now().Add(limit)
	pending := 0
	err := s.poll(ctx, func() bool {
		quiet := time.Since(s.lastTraffic)
		pending = len(s.inflight)
		return pending == 0 && quiet >= idleQuiet || quiet >= idleStuck || time.Now().After(deadline)
	})
	if err == nil && pending > 0 && report {
		s.warn("the network never became idle: %d requests were still pending", pending)
	}
	return err
}

func (s *Session) waitSelector(ctx, navCtx context.Context) error {
	start, patient := time.Now(), false
	for {
		ok, err := eval[bool](ctx, s, "present(%s)", s.options.WaitSelector)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			return fmt.Errorf("cannot wait for the selector %q: %w", s.options.WaitSelector, err)
		}
		if ok {
			return nil
		}
		if !patient && time.Since(start) > selectorPatience {
			patient = true
			if err := s.everywhere(ctx, "patience(true)"); err != nil {
				return err
			}
		}
		if navCtx.Err() != nil && ctx.Err() == nil {
			return fmt.Errorf("the selector %q did not appear within %s", s.options.WaitSelector, s.options.NavTimeout)
		}
		if err := pause(ctx, 50*time.Millisecond); err != nil {
			return err
		}
	}
}

// Rects returns the boxes of the elements that match a selector.
func (s *Session) Rects(ctx context.Context, selector string) ([]model.Rect, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	rects, err := eval[[]model.Rect](ctx, s, "rects(%s)", selector)
	if err != nil {
		return nil, fmt.Errorf("cannot find the selector %q: %w", selector, err)
	}
	m, err := s.metrics(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rects {
		rects[i] = scaled(rects[i], m.scale)
	}
	return rects, nil
}

// InjectCSS adds a temporary stylesheet after all the others and returns a
// function that removes it.
func (s *Session) InjectCSS(ctx context.Context, css string) (restore func(context.Context) error, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.browser.timings.Start("apply CSS")()
	ctx, done := s.operation(ctx)
	defer done()
	s.injected++
	s.states = nil // it is another page now
	id := "fix" + strconv.Itoa(s.injected)
	remove := func(ctx context.Context) error {
		_, err := eval[runtimeNothing](ctx, s, "restore(%s)", id)
		return err
	}
	rules, err := eval[int](ctx, s, "inject(%s, %s)", id, css)
	if err == nil && rules == 0 {
		err = errors.New("the CSS holds no valid rule")
	}
	if err != nil {
		// The sheet may be in place even when the wait after it failed.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		rctx, rdone := s.operation(rctx)
		defer rdone()
		remove(rctx)
		return nil, err
	}
	return func(ctx context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		defer s.browser.timings.Start("remove CSS")()
		s.states = nil
		ctx, done := s.operation(ctx)
		defer done()
		return remove(ctx)
	}, nil
}

// collectEvery is after how many stylesheets the garbage of a page is collected:
// each leaves the styles of the whole page behind.
const collectEvery = 4

// SetCSS replaces the stylesheet of an earlier SetCSS, which comes after all the
// others; an empty one removes it. The page settles once, and not after the
// removal and again after the addition. After an error no such sheet is left.
func (s *Session) SetCSS(ctx context.Context, css string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.browser.timings.Start("replace CSS")()
	ctx, done := s.operation(ctx)
	defer done()
	if s.sheet++; s.sheet%collectEvery == 0 {
		defer s.collect(ctx)
	}
	const id = "sheet"
	s.css = strings.TrimSpace(css)
	if s.css == "" {
		_, err := eval[runtimeNothing](ctx, s, "restore(%s)", id)
		return err
	}
	rules, err := eval[int](ctx, s, "inject(%s, %s)", id, css)
	if err == nil && rules == 0 {
		err = errors.New("the CSS holds no valid rule")
	}
	if err != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		rctx, rdone := s.operation(rctx)
		defer rdone()
		eval[runtimeNothing](rctx, s, "restore(%s)", id)
		s.css, s.states = "", nil
	}
	return err
}

type metrics struct {
	width, height float64 // of the document, in its own CSS pixels
	view          float64 // width of the visual viewport, same unit
	scale         float64 // CSS pixels of the device per CSS pixel of the document
}

// metrics measures the document. The scale is not 1 for a page without a
// viewport meta tag on a mobile device, which lays out at 980 px and is shown
// reduced; coordinates leave this package in the pixels of the device.
func (s *Session) metrics(ctx context.Context) (metrics, error) {
	r, err := call(ctx, s, page.GetLayoutMetrics, cdp.Empty{})
	if err != nil {
		return metrics{}, err
	}
	m := metrics{width: r.CSSContentSize.Width, height: r.CSSContentSize.Height, view: float64(s.viewport.Width), scale: 1}
	if vv := r.CSSVisualViewport; s.viewport.Mobile && vv.Scale > 0 && math.Abs(vv.Scale-1) > 1e-3 {
		m.scale = vv.Scale
		m.view = float64(s.viewport.Width) / vv.Scale
	}
	return m, nil
}

func scaled(r model.Rect, k float64) model.Rect {
	if k == 1 {
		return r
	}
	return model.Rect{X: r.X * k, Y: r.Y * k, W: r.W * k, H: r.H * k}
}

// runtimeNothing decodes the undefined result of a call.
type runtimeNothing = struct{}
