package capture

import (
	"fmt"
	"hash/crc32"
	"image"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/fixtures"
	"github.com/cbspire/piper/internal/model"
)

// differing counts the pixels that are not exactly equal.
func differing(a, b *image.NRGBA) int {
	if a.Rect != b.Rect {
		return -1
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if [4]byte(a.Pix[i:i+4]) != [4]byte(b.Pix[i:i+4]) {
			n++
		}
	}
	return n
}

// Every pair must look the way expect.json says, and its fix must work.
func TestFixtures(t *testing.T) {
	t.Parallel()
	b := testBrowser(t)
	base, stop := fixtures.Serve()
	t.Cleanup(stop)
	slots := make(chan struct{}, 6)
	for _, c := range fixtures.Cases() {
		for _, mobile := range []bool{false, true} {
			name := c.Name + "/desktop"
			o := quick()
			o.Viewport = model.Viewport{Name: "desktop", Width: 1200, Height: 800, DPR: 1}
			if mobile {
				if !c.Expect.MobileOnly && c.Name != "vertical-shift" {
					continue
				}
				name = c.Name + "/mobile"
				o.Viewport = model.Mobile
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				defer func() { <-slots }()
				var tgt *Session
				var page *model.Page
				var refImg, tgtImg *image.NRGBA
				var refErr, tgtErr error
				var both sync.WaitGroup
				both.Go(func() {
					var ref *Session
					if ref, refErr = b.Open(t.Context(), base+c.Reference, o, model.Credentials{}); refErr == nil {
						defer ref.Close()
						_, refImg, refErr = ref.Capture(t.Context())
					}
				})
				both.Go(func() {
					if tgt, tgtErr = b.Open(t.Context(), base+c.Target, o, model.Credentials{}); tgtErr == nil {
						page, tgtImg, tgtErr = tgt.Capture(t.Context())
					}
				})
				both.Wait()
				if tgt != nil {
					defer tgt.Close()
				}
				if refErr != nil || tgtErr != nil {
					t.Fatal(refErr, tgtErr)
				}
				if len(page.Warnings) > 0 {
					t.Errorf("warnings: %v", page.Warnings)
				}
				n := differing(refImg, tgtImg)
				if same := c.Expect.Same || c.Expect.MobileOnly && !mobile; same != (n == 0) {
					t.Fatalf("%d pixels differ", n)
				}
				if c.Expect.Unstable != "" {
					boxes, err := tgt.Rects(t.Context(), c.Expect.Unstable)
					if err != nil || len(boxes) != 1 {
						t.Fatal(boxes, err)
					}
					if len(page.Unstable) != 1 || empty(intersect(page.Unstable[0], boxes[0])) {
						t.Errorf("Unstable = %v, want only something in %v", page.Unstable, boxes)
					}
				} else if len(page.Unstable) > 0 {
					t.Errorf("Unstable = %v", page.Unstable)
				}
				if e := c.Expect; e.Property != "" && (!e.MobileOnly || mobile) {
					boxes, err := tgt.Rects(t.Context(), e.Selector)
					if err != nil || len(boxes) != max(1, e.Repeated) {
						t.Errorf("%s matches %d elements (%v)", e.Selector, len(boxes), err)
					}
				}
				if c.Expect.Fix == "" || c.Expect.MobileOnly && !mobile {
					return
				}
				restore, err := tgt.InjectCSS(t.Context(), c.Expect.Fix)
				if err != nil {
					t.Fatal(err)
				}
				fixed, err := tgt.Screenshot(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if n := differing(refImg, fixed); n != 0 {
					t.Errorf("%d pixels differ after the fix", n)
				}
				if err := restore(t.Context()); err != nil {
					t.Fatal(err)
				}
				after, img, err := tgt.Capture(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if n := differing(tgtImg, img); n != 0 {
					t.Errorf("%d pixels differ after restore", n)
				}
				if !slices.EqualFunc(page.Nodes, after.Nodes, func(a, b model.Node) bool {
					return a.BackendID == b.BackendID && a.Rect == b.Rect && len(a.Style) == len(b.Style)
				}) {
					t.Error("the document changed after restore")
				}
			})
		}
	}
}

// busy is a page with what usually makes two visits differ: images, tiles and
// data that arrive in any order, sliders, counters, a clock and shuffling.
const busy = `<!doctype html><meta name=viewport content="width=device-width"><style>
	body{margin:0;font:15px/20px sans-serif} .slider{overflow:hidden} .track{display:flex;transition:transform .5s} .slide{flex:0 0 100%;height:220px}
	.slide img,.card img{width:100%;height:160px;object-fit:cover} .cards{display:grid;grid-template-columns:repeat(auto-fill,minmax(170px,1fr));gap:12px;padding:12px}
	.card{will-change:transform;box-shadow:0 2px 6px #0003;opacity:0;transform:translateY(30px);transition:all .6s} .card.on{opacity:1;transform:none}
	.map{position:relative;height:300px;overflow:hidden} .map img{position:absolute;width:128px;height:128px;opacity:0;transition:opacity .3s} .map img.in{opacity:1}
	header{position:sticky;top:0;height:50px;background:#fff;transition:transform .3s} header.up{transform:translateY(-50px)}</style>
	<header id=head><span id=clock></span> <b id=count>0</b> <i id=pick></i></header>
	<div class=slider><div class=track id=a></div></div><div class=slider id=native style="overflow-x:auto;scroll-snap-type:x mandatory"><div class=track id=b></div></div>
	<div class=map id=map></div><div class=cards id=cards></div><ul id=news></ul><script>
	const slides = (el, n) => { for (let i = 0; i < 5; i++) el.innerHTML += '<div class=slide><img ' + (i ? 'loading=lazy ' : '') + 'src="/img/' + n + i + '"><p>Slide ' + i + '</p></div>' };
	slides(a, 'a'); slides(b, 'b');
	let at = 0; const go = () => { at = (at + 1) % 5; a.style.transform = 'translateX(' + -100 * at + '%)'; setTimeout(go, 3000) }; setTimeout(go, 3000);
	setInterval(() => { native.scrollLeft += innerWidth }, 4000);
	for (let i = 0; i < 16; i++) cards.innerHTML += '<div class=card><img loading=lazy src="/img/c' + i + '"><h3>Card ' + i + '</h3><p>Some text about it</p></div>';
	const seen = new IntersectionObserver((es) => es.forEach((e) => { if (e.isIntersecting) { e.target.classList.add('on'); seen.unobserve(e.target) } }));
	document.querySelectorAll('.card').forEach((c) => seen.observe(c));
	new IntersectionObserver((es, o) => { if (!es[0].isIntersecting) return; o.disconnect();
		for (let y = 0; y < 3; y++) for (let x = 0; x < 12; x++) { const t = new Image(); t.style.cssText = 'left:' + x * 128 + 'px;top:' + y * 128 + 'px'; t.onload = () => t.classList.add('in'); t.src = '/img/t' + x + '-' + y; map.append(t) } }).observe(map);
	let last = 0; addEventListener('scroll', () => { head.classList.toggle('up', scrollY > last); last = scrollY });
	const show = () => { clock.textContent = new Date().toLocaleTimeString() }; show(); setInterval(show, 1000);
	const t0 = performance.now(); const up = (t) => { const p = Math.min(1, (performance.now() - t0) / 900); count.textContent = Math.round(p * 1234); if (p < 1) requestAnimationFrame(up) }; requestAnimationFrame(up);
	pick.textContent = ['one', 'two', 'three', 'four'].sort(() => Math.random() - .5).join(' ');
	fetch('/data').then((r) => r.text()).then((t) => { news.innerHTML = t + '<li>' + Math.random() })</script>`

// Visits to a page that never stops must give the same capture.
func TestReproducible(t *testing.T) {
	t.Parallel()
	b := variant(t, defaultMaxPixels, watchTime)
	base, stop := fixtures.Serve()
	t.Cleanup(stop)
	slow := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/img/"); ok {
			time.Sleep(time.Duration(rand.IntN(250)) * time.Millisecond)
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" width="300" height="200"><rect width="300" height="200" fill="#%06x"/><circle cx="90" cy="90" r="60" fill="#fff8"/></svg>`,
				crc32.ChecksumIEEE([]byte(name))&0xffffff)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/data" {
			time.Sleep(time.Duration(rand.IntN(400)) * time.Millisecond)
			fmt.Fprint(w, "<li>first<li>second")
			return
		}
		fmt.Fprint(w, busy)
	})
	for name, url := range map[string]string{"dynamic": base + fixtures.Get("dynamic").Target, "busy": slow.URL + "/"} {
		for _, v := range []model.Viewport{model.Desktop, model.Mobile} {
			t.Run(name+"/"+v.Name, func(t *testing.T) {
				t.Parallel()
				o := model.DefaultOptions()
				o.Viewport = v
				var first *model.Page
				var firstImg *image.NRGBA
				for i := range 3 {
					s := open(t, b, url, o, model.Credentials{})
					p, img := capturePage(t, s)
					s.Close()
					if len(p.Warnings) > 0 {
						t.Errorf("warnings: %v", p.Warnings)
					}
					if i == 0 {
						first, firstImg = p, img
						continue
					}
					if n := differing(firstImg, img); n != 0 {
						t.Errorf("visit %d: %d pixels differ", i+1, n)
					}
					if !slices.EqualFunc(first.Nodes, p.Nodes, func(a, b model.Node) bool {
						a.BackendID, b.BackendID = 0, 0
						return reflect.DeepEqual(a, b)
					}) {
						t.Errorf("visit %d: the nodes differ", i+1)
					}
				}
			})
		}
	}
}
