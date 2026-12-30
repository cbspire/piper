package capture

import (
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

func pictures(b *Browser) int {
	for _, t := range b.Timings() {
		if t.Name == "picture" {
			return t.Count
		}
	}
	return 0
}

const twoBoxes = `<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0}
	div{height:6000px;background:linear-gradient(#00f,#0ff)}#b{background:linear-gradient(#f00,#ff0)}</style><div id=a></div><div id=b></div>`

// SetCSS replaces its own sheet, and a rejected one leaves nothing.
func TestSetCSS(t *testing.T) {
	t.Parallel()
	s := openHTML(t, twoBoxes, quick())
	height := func(want float64) {
		t.Helper()
		r, err := s.Rects(t.Context(), "#a")
		if err != nil || len(r) != 1 || r[0].H != want {
			t.Errorf("%v %v, want the height %v", r, err, want)
		}
	}
	for _, c := range []struct {
		css  string
		want float64
		bad  bool
	}{{"#a { height: 50px }", 50, false}, {"#a { width: 60px }", 6000, false}, {"nonsense", 6000, true}, {"#a { height: 70px }", 70, false}, {"", 6000, false}} {
		if err := s.SetCSS(t.Context(), c.css); (err != nil) != c.bad {
			t.Errorf("%q: %v", c.css, err)
		}
		height(c.want)
	}
}

// A place that looks as it did is not looked at twice, and one that does not is.
func TestKnownPictures(t *testing.T) {
	t.Parallel()
	b := variant(t, defaultMaxPixels, 0)
	o := quick()
	o.Viewport = model.Viewport{Width: 400, Height: 500, DPR: 1}
	s := open(t, b, site(t, map[string]string{"/": twoBoxes})+"/", o, model.Credentials{})
	took := func() int { // since the last call
		n := pictures(b)
		was := count.Swap(int64(n))
		return n - int(was)
	}
	took()
	shot := func(css, like string, touched ...model.Rect) ([]uint8, int) {
		t.Helper()
		if err := s.SetCSS(t.Context(), css); err != nil {
			t.Fatal(err)
		}
		img, err := s.ScreenshotLike(t.Context(), like, touched)
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix, took()
	}
	low := model.Rect{Y: 9000, W: 400, H: 3000}
	plain, n := shot("", "") // three tiles, seen while the page was prepared
	if n != 3 {
		t.Errorf("%d pictures of a page that is known", n)
	}
	const red = "#b { box-shadow: inset 0 -40px #0f0 }"
	first, n := shot(red, "", low)
	if n != 4 {
		t.Errorf("%d pictures, want 1, 1 and 2", n)
	}
	if slices.Equal(first, plain) {
		t.Error("the change is not in the picture")
	}
	if again, n := shot("", ""); n != 3 || !slices.Equal(again, plain) {
		t.Errorf("%d pictures after going back, same: %v", n, slices.Equal(again, plain))
	}
	// What is wrongly said to be the same is found all the same.
	if other, _ := shot("#a { box-shadow: inset 0 40px #0f0 }", "", low); slices.Equal(other[:400*4*50], plain[:400*4*50]) {
		t.Error("a change outside of the announced place is not in the picture")
	}
	// A sheet that this package does not follow makes everything unknown.
	restore, err := s.InjectCSS(t.Context(), "#a { opacity: .5 }")
	if err != nil {
		t.Fatal(err)
	}
	if _, n := shot("", ""); n < 6 {
		t.Errorf("only %d pictures of an unknown page", n)
	}
	if err := restore(t.Context()); err != nil {
		t.Fatal(err)
	}
}

var count atomic.Int64

// A site that asks to come back later gets the time.
func TestBusySite(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		status int
		after  string
		asked  int32
		ok     bool
	}{{429, "0", 2, true}, {503, "1", 2, true}, {503, "", 1, false}, {429, "3600", 1, false}} {
		t.Run(fmt.Sprint(c.status, c.after), func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			web := serve(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				if r.URL.Path == "/" && asked.Add(1) == 1 {
					if c.after != "" {
						w.Header().Set("Retry-After", c.after)
					}
					w.WriteHeader(c.status)
				}
				fmt.Fprint(w, "<p>Hello")
			})
			p, _ := capturePage(t, open(t, testBrowser(t), web.URL+"/", quick(), model.Credentials{}))
			if asked.Load() != c.asked || hasWarning(p, "HTTP status") == c.ok {
				t.Errorf("asked %d times, warnings %v", asked.Load(), p.Warnings)
			}
		})
	}
}

// A page that lost a style sheet is another page: it is loaded once more, and
// only once for a file that stays missing.
func TestLostFile(t *testing.T) {
	t.Parallel()
	for _, always := range []bool{false, true} {
		t.Run(fmt.Sprint("always ", always), func(t *testing.T) {
			t.Parallel()
			var sheets, pages atomic.Int32
			web := serve(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/a.css":
					w.Header().Set("Content-Type", "text/css")
					if n := sheets.Add(1); n == 1 || always {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					fmt.Fprint(w, "p{width:123px}")
				case "/":
					pages.Add(1)
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, "<link rel=stylesheet href=a.css><p>Hello")
				}
			})
			b := variant(t, defaultMaxPixels, 0)
			s := open(t, b, web.URL+"/", quick(), model.Credentials{})
			if pages.Load() != 2 {
				t.Errorf("loaded %d times", pages.Load())
			}
			if r, err := s.Rects(t.Context(), "p"); err != nil || len(r) != 1 || (r[0].W == 123) == always {
				t.Errorf("%v %v", r, err)
			}
			open(t, b, web.URL+"/", quick(), model.Credentials{})
			if pages.Load() != 3 {
				t.Errorf("loaded %d times after the second visit", pages.Load())
			}
		})
	}
}

// Icons of the same file are one request and one document, not one for each.
func TestIconsOfOneFile(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	web := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/icons.svg" {
			asked.Add(1)
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg"><symbol id="a"><path d="M0 0h9v9z"/></symbol><symbol id="b"><path d="M0 0h9v9z"/></symbol></svg>`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		for i := range 30 {
			fmt.Fprintf(w, `<svg width=20 height=20><use href="/icons.svg#%c"></use></svg>`, 'a'+i%2)
		}
	})
	open(t, testBrowser(t), web.URL+"/", quick(), model.Credentials{})
	if n := asked.Load(); n != 1 {
		t.Errorf("the icons were asked for %d times", n)
	}
}

// Nothing answers in place of the site, and the page can go on without it.
func TestServiceWorker(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	web := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sw.js" {
			asked.Add(1)
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `oninstall = () => skipWaiting(); onactivate = (e) => e.waitUntil(clients.claim())`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<p id=p>waiting</p><script>navigator.serviceWorker.register('/sw.js').catch((e) => { p.textContent = e.name })</script>`)
	})
	p, _ := capturePage(t, open(t, testBrowser(t), web.URL+"/", quick(), model.Credentials{}))
	if n := asked.Load(); n != 0 {
		t.Errorf("the worker was loaded %d times", n)
	}
	if !slices.ContainsFunc(p.Nodes, func(n model.Node) bool { return n.Text == "SecurityError" }) {
		t.Error("the page was not told")
	}
}
