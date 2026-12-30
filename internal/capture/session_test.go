package capture

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/netguard"
)

func hasWarning(p *model.Page, part string) bool {
	return slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, part) })
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s
}

// recorder is a server that remembers the credentials it was sent.
type recorder struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string]string // path to "X-Secret|Cookie"
}

func record(t *testing.T, h http.HandlerFunc) *recorder {
	r := &recorder{seen: map[string]string{}}
	r.Server = serve(t, func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		cookies := strings.Split(q.Header.Get("Cookie"), "; ")
		slices.Sort(cookies)
		r.seen[q.URL.Path] = q.Header.Get("X-Secret") + "|" + strings.Join(cookies, "; ")
		r.mu.Unlock()
		h(w, q)
	})
	return r
}

func (r *recorder) got(path string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.seen[path]
	if !ok {
		return "no request"
	}
	return v
}

func TestCredentialsStayOnTheirOrigin(t *testing.T) {
	t.Parallel()
	b := testBrowser(t)
	third := record(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/css")
	})
	own := record(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><link rel=stylesheet href="%[1]s/direct.css"><link rel=stylesheet href="/own.css">
				<link rel=stylesheet href="/away.css"><iframe src="%[1]s/frame"></iframe>
				<script>fetch('/api', {method: 'POST', body: 'x'}); fetch('%[1]s/api')</script>`, third.URL)
		case "/away.css":
			http.Redirect(w, r, third.URL+"/redirected.css", http.StatusFound)
		case "/leave":
			http.Redirect(w, r, third.URL+"/landed", http.StatusFound)
		}
	})
	cred := model.Credentials{
		Headers: map[string]string{"X-Secret": "s3", "Cookie": "a=1"},
		Cookies: []model.Cookie{{Name: "b", Value: "2"}},
	}
	open(t, b, own.URL+"/", quick(), cred)
	open(t, b, own.URL+"/leave", quick(), cred)
	for _, path := range []string{"/", "/own.css", "/away.css", "/api", "/leave"} {
		if got := own.got(path); got != "s3|a=1; b=2" {
			t.Errorf("own %s received %q", path, got)
		}
	}
	for _, path := range []string{"/direct.css", "/redirected.css", "/frame", "/api", "/landed"} {
		if got := third.got(path); got != "|" {
			t.Errorf("third party %s received %q", path, got)
		}
	}
}

func TestGuard(t *testing.T) {
	t.Parallel()
	internal := record(t, func(w http.ResponseWriter, r *http.Request) {})
	page := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, internal.URL+"/redirect", http.StatusFound)
		case "/script":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<script>location = %q</script>`, internal.URL+"/script")
		case "/tls":
			http.Redirect(w, r, strings.Replace(internal.URL, "http:", "https:", 1), http.StatusFound)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<img src="%s/img"><p>text</p>`, internal.URL)
		}
	})
	b := ownBrowser(t, t.Context(), Config{AllowInternal: []string{strings.TrimPrefix(page.URL, "http://")}})

	for _, path := range []string{"/redirect", "/script", "/tls"} {
		if _, err := b.Open(t.Context(), page.URL+path, quick(), model.Credentials{}); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, err := b.Open(t.Context(), internal.URL, quick(), model.Credentials{}); !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("direct: %v", err)
	}
	p, _ := capturePage(t, open(t, b, page.URL+"/", quick(), model.Credentials{}))
	if !hasWarning(p, "blocked: 127.0.0.1") {
		t.Errorf("warnings: %v", p.Warnings)
	}
	if len(internal.seen) > 0 {
		t.Errorf("the internal server was reached: %v", internal.seen)
	}
}

func TestNavigationProblems(t *testing.T) {
	t.Parallel()
	b := testBrowser(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "http://" + l.Addr().String()
	l.Close()
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hang":
			<-r.Context().Done()
		case "/file":
			w.Header().Set("Content-Disposition", "attachment; filename=x.bin")
			w.Write([]byte("x"))
		case "/loop":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<script>location.reload()</script>")
		case "/slow":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<p id=x>ready</p><img src="/hang">`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "<h1>nothing here</h1>")
		}
	})
	var all sync.WaitGroup
	defer all.Wait()
	check := func(url string, o model.Options, want string) {
		x, err := b.Open(t.Context(), url, o, model.Credentials{})
		if err == nil {
			x.Close()
			t.Errorf("%s opened, want an error about %q", url, want)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want something about %q", url, err, want)
		}
	}
	fail := func(url string, o model.Options, want string) { all.Go(func() { check(url, o, want) }) }
	short := quick()
	short.NavTimeout = 1500 * time.Millisecond
	fail(closed, quick(), "refused")
	fail(strings.Replace(closed, "http:", "https:", 1), quick(), "refused")
	fail(s.URL+"/hang", short, "did not answer")
	fail(s.URL+"/file", quick(), "download")
	fail(s.URL+"/loop", short, "/loop")
	// The page has to arrive first, also on a busy machine.
	patient := quick()
	patient.NavTimeout = 8 * time.Second
	missing := patient
	missing.WaitSelector = "#never"
	fail(s.URL+"/404", missing, "did not appear")
	missing.WaitSelector = "a["
	fail(s.URL+"/404", missing, "cannot wait")

	p, _ := capturePage(t, open(t, b, s.URL+"/404", quick(), model.Credentials{}))
	if !hasWarning(p, "status 404") {
		t.Errorf("404: warnings %v", p.Warnings)
	}
	p, _ = capturePage(t, open(t, b, s.URL+"/slow", patient, model.Credentials{}))
	if !hasWarning(p, "still loading") {
		t.Errorf("slow: warnings %v", p.Warnings)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := b.Open(ctx, s.URL+"/hang", quick(), model.Credentials{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the cancellation took %s", d)
	}
}

func TestWaiting(t *testing.T) {
	t.Parallel()
	b := testBrowser(t)
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/poll":
			<-r.Context().Done()
		case "/late":
			time.Sleep(400 * time.Millisecond)
			fmt.Fprint(w, "late")
		case "/chain":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<p id=out></p><script>fetch('/late').then(r => r.text()).then(t => out.textContent = t)</script>`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<p id=out></p><script>
				fetch('/poll'); new EventSource('/poll'); alert('hello'); window.open('/chain');
				setTimeout(() => { out.innerHTML = '<b class=done>x</b>' }, 700)</script>`)
		}
	})
	o := quick()
	o.WaitUntil = "networkidle"
	p, _ := capturePage(t, open(t, b, s.URL+"/chain", o, model.Credentials{}))
	if byID(t, p, "out").Children == nil {
		t.Error("the late content is missing")
	}
	o.WaitSelector = ".done"
	start := time.Now()
	p, _ = capturePage(t, open(t, b, s.URL+"/", o, model.Credentials{}))
	if !hasWarning(p, "never became idle") {
		t.Errorf("long polling: warnings %v", p.Warnings)
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("long polling took %s", d)
	}
}

func TestScrolling(t *testing.T) {
	t.Parallel()
	pages := map[string]string{
		"/lazy": `<!doctype html><style>body{margin:0}section{height:900px}.x{opacity:0;transition:opacity 5s}.x.on{opacity:1}</style>
			<section>1</section><section>2</section><section>3</section><section id=s class=x>4</section>
			<div id=strip style="width:200px;overflow-x:auto"><div style="width:900px">wide</div></div>
			<script>strip.scrollLeft = 50;
			new IntersectionObserver((es) => es.forEach((e) => s.classList.toggle('on', e.isIntersecting || s.classList.contains('on')))).observe(s);
			let n = 0; addEventListener('scroll', () => n++);</script>`,
		"/infinite": `<!doctype html><style>div{height:700px}</style><div>0</div><div>0</div><script>
			addEventListener('scroll', () => { if (scrollY + innerHeight > document.body.scrollHeight - 700) for (let i = 0; i < 3; i++) document.body.append(document.createElement('div')) })</script>`,
	}
	b, base := testBrowser(t), site(t, pages)
	o := quick()
	o.Scroll = true
	s := open(t, b, base+"/lazy", o, model.Credentials{})
	p, _ := capturePage(t, s)
	if n := byID(t, p, "s"); n.Style["opacity"] != "1" || !n.Visible {
		t.Errorf("the revealed section has opacity %s", n.Style["opacity"])
	}
	raw, err := evaluate(t.Context(), s.target, "[scrollY, strip.scrollLeft].join()")
	if string(raw) != `"0,0"` || err != nil {
		t.Errorf("scroll positions %s %v", raw, err)
	}
	start := time.Now()
	p, _ = capturePage(t, open(t, b, base+"/infinite", o, model.Credentials{}))
	if !hasWarning(p, "keeps growing") {
		t.Errorf("infinite: warnings %v", p.Warnings)
	}
	if d := time.Since(start); d > 100*time.Second {
		t.Errorf("infinite page took %s", d)
	}
}

// What moves stops, and styles are not touched.
func TestStabilise(t *testing.T) {
	t.Parallel()
	s := openHTML(t, `<!doctype html><style>
		@keyframes in { from { opacity: 0 } to { opacity: 1 } }
		@keyframes spin { to { transform: rotate(1turn) } }
		#in { animation: in 60s forwards } #spin { animation: spin 1s infinite; width: 50px; height: 50px; background: red }
		#move { transition: margin-left 60s; margin-left: 0 } #move.on { margin-left: 90px }
		</style><div id=in>in</div><div id=spin></div><div id=move>m</div><div id=banner>cookies <b style="visibility:visible">!</b></div>
		<input id=caret autofocus value=abc><div id=n>0</div><div id=r></div>
		<img id=gif width=60 height=60 src="data:image/gif;base64,R0lGODlhAQABAPAAAP8AAAAA/yH/C05FVFNDQVBFMi4wAwEAAAAh+QQACgAAACwAAAAAAQABAAACAkQBACH5BAAKAAAALAAAAAABAAEAAAICTAEAOw==">
		<script>move.offsetWidth; move.className = 'on'; r.textContent = Math.random();
		const step = () => { n.style.paddingLeft = Math.random() * 300 + 'px'; requestAnimationFrame(step) }; step()</script>`,
		func() model.Options { o := quick(); o.HideSelectors = []string{"#banner", "b["}; return o }())
	p, img := capturePage(t, s)
	time.Sleep(300 * time.Millisecond)
	again, err := s.Screenshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := differing(img, again); n != 0 {
		t.Errorf("%d pixels still move", n)
	}
	for id, want := range map[string][2]string{
		"in": {"opacity", "1"}, "spin": {"transform", "none"}, "move": {"margin-left", "90px"}, "banner": {"visibility", "hidden"},
	} {
		if got := byID(t, p, id).Style[want[0]]; got != want[1] {
			t.Errorf("#%s: %s = %q, want %q", id, want[0], got, want[1])
		}
	}
	if find(t, p, func(n *model.Node) bool { return n.Tag == "b" }).Visible {
		t.Error("the content of a hidden element is visible")
	}
	if !hasWarning(p, `"b["`) {
		t.Errorf("warnings %v", p.Warnings)
	}
	moving := byID(t, p, "n").Rect
	if len(p.Unstable) == 0 || empty(intersect(p.Unstable[0], moving)) {
		t.Errorf("Unstable = %v, want something in %v", p.Unstable, moving)
	}
}

// The clock and the random numbers do not depend on when or how fast a page
// loads, and slow timers wait.
func TestClock(t *testing.T) {
	t.Parallel()
	const page = `<!doctype html><p id=a></p><p id=late></p><img id=l loading=lazy src="/pic" width=30 height=30>
		<div style="width:100px;height:40px;overflow:hidden;position:relative"><img loading=lazy src="/hang" style="position:absolute;left:3000px" width=90 height=40></div>
		<script>const t0 = Date.now(), r = [Math.random(), Math.random()];
		window.fired = 0; setTimeout(() => fired++, 1600); const id = setInterval(() => fired++, 1700); setInterval(() => fired++, 1800); clearInterval(id);
		window.all = () => [t0 % 600000 < 30000, new Date().getTime() - t0 > 40000, Date.now() === +new Date(), new Date(0).getTime(), new Date(2020, 1) instanceof Date,
			typeof Date(), Date.UTC(1970, 0, 1), new (class extends Date {})().getTime() === Date.now(), fired, r[0] !== r[1]].join() + '|' + r</script>`
	s0 := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hang":
			<-r.Context().Done()
		case "/pic":
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, page)
		}
	})
	var last string
	for i := range 2 {
		o := quick()
		o.WaitExtra = time.Duration(i) * 2 * time.Second
		s := open(t, testBrowser(t), s0.URL+"/", o, model.Credentials{})
		raw, err := evaluate(t.Context(), s.target, "all() + ' ' + Date.now()")
		if err != nil || !strings.HasPrefix(string(raw), `"true,true,true,0,true,string,0,true,0,true|`) {
			t.Errorf("got %s %v", raw, err)
		}
		if i > 0 && string(raw) != last {
			t.Errorf("another visit gives %s, not %s", raw, last)
		}
		last = string(raw)
		p, _ := capturePage(t, s)
		if hasWarning(p, "images") {
			t.Errorf("an image nobody sees counts: %v", p.Warnings)
		}
	}
	// Asking for something that comes late is the exception.
	o := quick()
	o.WaitSelector = ".late"
	openHTML(t, `<!doctype html><script>setTimeout(() => { document.body.className = 'late' }, 2000)</script><p>x`, o)
}

func TestInjectCSS(t *testing.T) {
	t.Parallel()
	s := openHTML(t, `<!doctype html><style>#a{width:100px;height:40px;background:red;transition:all 9s} #a{height:50px !important}</style><div id=a></div>`, quick())
	_, before := capturePage(t, s)
	html := func() string {
		raw, _ := evaluate(t.Context(), s.target, "document.documentElement.outerHTML + document.adoptedStyleSheets.length")
		return string(raw)
	}
	was := html()
	width := func() float64 {
		r, err := s.Rects(t.Context(), "#a")
		if err != nil || len(r) != 1 {
			t.Fatal(r, err)
		}
		return r[0].W
	}
	first, err := s.InjectCSS(t.Context(), "#a { width: 200px }")
	if err != nil {
		t.Fatal(err)
	}
	if w := width(); w != 200 {
		t.Errorf("width %v right after the injection", w)
	}
	second, err := s.InjectCSS(t.Context(), "#a { width: 300px }")
	if err != nil || width() != 300 {
		t.Errorf("width %v, %v", width(), err)
	}
	if err := first(t.Context()); err != nil || width() != 300 {
		t.Errorf("width %v after the first restore, %v", width(), err)
	}
	for range 2 {
		if err := second(t.Context()); err != nil || width() != 100 {
			t.Errorf("width %v after the second restore, %v", width(), err)
		}
	}
	for _, bad := range []string{"", "#a { width", "nonsense"} {
		if _, err := s.InjectCSS(t.Context(), bad); err == nil && bad != "#a { width" {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := s.Rects(t.Context(), "#a["); err == nil {
		t.Error("invalid selector accepted")
	}
	after, err := s.Screenshot(t.Context())
	if err != nil || differing(before, after) != 0 {
		t.Error("the page is not as before", err)
	}
	if now := strings.Replace(html(), "</html>2", "</html>1", 1); now != was {
		t.Errorf("document changed:\n%s\n%s", was, now)
	}
}

func TestEmulation(t *testing.T) {
	t.Parallel()
	o := quick()
	o.Viewport, o.ColorScheme, o.Locale = model.Mobile, "dark", "it-IT"
	s := openHTML(t, `<!doctype html><meta name=viewport content="width=device-width"><p>x`, o)
	raw, err := evaluate(t.Context(), s.target, `[innerWidth, innerHeight, devicePixelRatio, navigator.maxTouchPoints, navigator.language,
		(1.5).toLocaleString(), matchMedia('(prefers-color-scheme: dark)').matches, matchMedia('(prefers-reduced-motion: reduce)').matches,
		/Mobile/.test(navigator.userAgent), /Headless/.test(navigator.userAgent), navigator.userAgentData?.mobile].join()`)
	if want := `"390,844,2,5,it-IT,1,5,true,true,true,false,true"`; string(raw) != want || err != nil {
		t.Errorf("got %s, want %s (%v)", raw, want, err)
	}
}

func chromiumProcesses(t *testing.T, profile string) int {
	t.Helper()
	out, err := exec.Command("ps", "-axo", "command=").Output()
	if err != nil {
		t.Skip("ps is not available")
	}
	return strings.Count(string(out), "--user-data-dir="+profile)
}

// profileOf returns the profile directory of a running browser.
func profileOf(t *testing.T, b *Browser) string {
	t.Helper()
	pid := chromedp.FromContext(b.ctx).Browser.Process().Pid
	out, err := exec.Command("ps", "-o", "command=", "-p", fmt.Sprint(pid)).Output()
	if err != nil {
		t.Skip("ps is not available")
	}
	_, rest, _ := strings.Cut(string(out), "--user-data-dir=")
	dir, _, _ := strings.Cut(rest, " --")
	if dir = strings.TrimSuffix(strings.TrimSpace(dir), " about:blank"); dir == "" {
		t.Fatalf("no profile in %q", out)
	}
	return dir
}

// Neither Close nor a cancelled context leaves processes, files or goroutines.
// It runs before the parallel tests start the shared browser, whose own
// connections come and go.
func TestNoLeftovers(t *testing.T) {
	needChromium(t)
	base := site(t, map[string]string{"/": `<p>x</p><iframe src="/f"></iframe>`, "/f": "y"})
	for name, stop := range map[string]func(*Browser, context.CancelFunc){
		"close":  func(b *Browser, _ context.CancelFunc) { b.Close(); b.Close() },
		"cancel": func(_ *Browser, cancel context.CancelFunc) { cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			http.DefaultClient.CloseIdleConnections()
			goroutines := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			b := ownBrowser(t, ctx, Config{AllowInternal: []string{"127.0.0.1"}})
			profile := profileOf(t, b)
			if chromiumProcesses(t, profile) == 0 {
				t.Fatal("no process uses the profile")
			}
			s, err := b.Open(t.Context(), base+"/", quick(), model.Credentials{})
			if err != nil {
				t.Fatal(err)
			}
			if name == "close" {
				s.Close()
				s.Close()
			}
			stop(b, cancel)
			deadline := time.Now().Add(10 * time.Second)
			var left string
			for time.Now().Before(deadline) {
				left = ""
				if n := chromiumProcesses(t, profile); n > 0 {
					left = fmt.Sprintf("%d processes", n)
				} else if _, err := os.Stat(profile); err == nil {
					left = "the profile"
				} else if n := runtime.NumGoroutine(); n > goroutines+2 { // idle connections of the test server
					left = fmt.Sprintf("%d goroutines instead of %d", n, goroutines)
				}
				if left == "" {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if left != "" {
				buf := make([]byte, 1<<16)
				t.Errorf("left behind: %s\n%s", left, buf[:runtime.Stack(buf, true)])
			}
			if _, _, err := s.Capture(t.Context()); err == nil {
				t.Error("a closed session still answers")
			}
		})
	}
}

func TestFindChromium(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := func(v string) func(string) string {
		return func(name string) string {
			if name == "PIPER_CHROME" {
				return v
			}
			return ""
		}
	}
	if got, err := findChromium(exe, env("/nowhere"), "linux"); got != exe || err != nil {
		t.Error(got, err)
	}
	if got, err := findChromium("", env(exe), "linux"); got != exe || err != nil {
		t.Error(got, err)
	}
	if _, err := findChromium("", env("/nowhere"), "linux"); err == nil || !strings.Contains(err.Error(), "PIPER_CHROME") {
		t.Error(err)
	}
	t.Setenv("PATH", "")
	if _, err := findChromium("", env(""), "windows"); err == nil || !strings.Contains(err.Error(), "install") {
		t.Error(err)
	}
}

func near(a, b model.Rect, d float64) bool {
	return math.Abs(a.X-b.X) <= d && math.Abs(a.Y-b.Y) <= d && math.Abs(a.W-b.W) <= d && math.Abs(a.H-b.H) <= d
}
