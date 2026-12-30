package capture

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"

	"github.com/cbspire/piper/internal/model"
)

func rgb(img *image.NRGBA, x, y int) [3]uint8 {
	c := img.NRGBAAt(x, y)
	return [3]uint8{c.R, c.G, c.B}
}

// stripes is a page of rows of 50 px, each with its own colour.
func stripes(rows int) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0}i{display:block;height:50px}</style>`)
	for i := range rows {
		c := stripe(i)
		fmt.Fprintf(&b, `<i style="background:rgb(%d,%d,%d)"></i>`, c[0], c[1], c[2])
	}
	return b.String()
}

func stripe(i int) [3]uint8 { return [3]uint8{uint8(i * 7), uint8(i / 256 * 40), uint8(200 - i%100)} }

func TestTallPage(t *testing.T) {
	t.Parallel()
	const rows = 420 // more than 16384 pixels at any DPR here
	for _, dpr := range []float64{2, 1.5} {
		t.Run(fmt.Sprint(dpr), func(t *testing.T) {
			t.Parallel()
			o := quick()
			o.Viewport = model.Viewport{Width: 320, Height: 500, DPR: dpr}
			s := openHTML(t, stripes(rows), o)
			img, err := s.Screenshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if want := image.Pt(int(320*dpr), int(rows*50*dpr)); img.Rect.Size() != want {
				t.Fatalf("dpr %v: size %v, want %v", dpr, img.Rect.Size(), want)
			}
			for i := range rows {
				for _, off := range []float64{1, 25, 48} {
					y := int((float64(i*50) + off) * dpr)
					if got := rgb(img, 7, y); got != stripe(i) {
						t.Fatalf("dpr %v: row %d is %v, want %v", dpr, y, got, stripe(i))
					}
				}
			}
		})
	}
}

func TestMaxPixels(t *testing.T) {
	t.Parallel()
	small := variant(t, 320*1000, 0)
	o := quick()
	o.Viewport = model.Viewport{Width: 320, Height: 500, DPR: 1}
	p, img := capturePage(t, open(t, small, site(t, map[string]string{"/": stripes(100)})+"/", o, model.Credentials{}))
	if img.Rect.Dy() != 1000 || p.Height != 5000 || !hasWarning(p, "only the first 1000") {
		t.Errorf("size %v, height %v, warnings %v", img.Rect, p.Height, p.Warnings)
	}
}

func TestScreenshotRect(t *testing.T) {
	t.Parallel()
	const html = `<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0;font:15px/21px serif}
		p{margin:0;padding:7.3px;background:linear-gradient(90deg,#fed,#def);transition:all 1s}#bar{position:fixed;bottom:0;width:100%;height:30px;background:#c00a}</style>
		<div id=bar>bar</div><script>for (let i = 0; i < 120; i++) document.write('<p>Line ' + i + ' of <b>some</b> text</p>')</script>`
	for _, page := range []string{html, strings.Replace(html, "<meta name=viewport", "<meta name=x", 1)} {
		for _, dpr := range []float64{2, 1.5} {
			if page != html && dpr != 2 {
				continue
			}
			t.Run(fmt.Sprint(dpr, page != html), func(t *testing.T) {
				t.Parallel()
				o := quick()
				o.Viewport = model.Viewport{Width: 390, Height: 700, DPR: dpr, Mobile: true}
				s := openHTML(t, page, o)
				full, err := s.Screenshot(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				bottom := float64(full.Rect.Dy())/dpr - 20
				for _, r := range []model.Rect{{X: 11.3, Y: 0, W: 200.4, H: 100}, {X: 0, Y: 640, W: 390, H: 100.7}, {X: 33, Y: 1501.5, W: 77, H: 1}, {X: 380, Y: bottom, W: 100, H: 100}} {
					part, err := s.ScreenshotRect(t.Context(), r)
					if err != nil {
						t.Fatal(err)
					}
					if w := math.Min(r.W, 390-r.X) * dpr; math.Abs(float64(part.Rect.Dx())-w) > 2 {
						t.Errorf("%v: bounds %v", r, part.Rect)
					}
					same := image.NewNRGBA(part.Rect)
					paste(same, full, image.Point{}, same.Rect)
					allowed := 0
					if page != html {
						allowed = part.Rect.Dx() // the blended edge of the fixed bar
					}
					if n := differing(part, same); n > allowed {
						t.Errorf("dpr %v, reduced %v, %v: %d of %d pixels differ", dpr, page != html, r, n, part.Rect.Dx()*part.Rect.Dy())
					}
				}
				if _, err := s.ScreenshotRect(t.Context(), model.Rect{X: 0, Y: 1e6, W: 5, H: 5}); err == nil {
					t.Error("an area outside the page was accepted")
				}
			})
		}
	}
}

// The picture is larger than the viewport, and the page must not notice.
func TestPictureLeavesThePageAlone(t *testing.T) {
	t.Parallel()
	s := openHTML(t, `<!doctype html><style>
		body { margin: 0 } #hero { height: 100vh; background: rgb(10,20,30) } #tall { height: 5000px; background: rgb(40,50,60) }
		#bar { position: fixed; bottom: 0; width: 100%; height: 40px; background: rgb(200,0,0) }
		#box { width: 100px; height: 100px; background: rgb(0,200,0); transition: all 1s }
		@media (max-width: 300px), (min-height: 900px) { #box { width: 10px } }
		#wide { width: 1000px; height: 10px }
		</style><div id=hero></div><div id=box></div><div id=wide></div><div id=tall></div><div id=bar></div><script>
		window.log = []; const say = (x) => () => { log.push(x) };
		addEventListener('resize', say('resize')); window.onresize = say('onresize'); visualViewport.onresize = say('vv');
		matchMedia('(max-width: 300px)').onchange = say('media'); matchMedia('(max-width: 300px)').addListener(say('media'));
		let seen = 0; new ResizeObserver(() => { if (seen++) log.push('ro') }).observe(hero);
		let hit = 0; new IntersectionObserver(() => { if (hit++) log.push('io') }).observe(hero);
		</script>`, quick())
	p, img := capturePage(t, s)
	for range 2 {
		again, err := s.Screenshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n := differing(img, again); n != 0 {
			t.Fatalf("%d pixels differ between two pictures", n)
		}
	}
	for _, c := range []struct {
		y    int
		want [3]uint8
	}{{100, [3]uint8{10, 20, 30}}, {559, [3]uint8{10, 20, 30}}, {561, [3]uint8{200, 0, 0}}, {599, [3]uint8{200, 0, 0}},
		{650, [3]uint8{0, 200, 0}}, {900, [3]uint8{40, 50, 60}}, {5600, [3]uint8{40, 50, 60}}} {
		if got := rgb(img, 95, c.y); got != c.want {
			t.Errorf("row %d is %v, want %v", c.y, got, c.want)
		}
	}
	if img.Rect.Dx() != 800 || !hasWarning(p, "200 px wider") {
		t.Errorf("size %v, warnings %v", img.Rect, p.Warnings)
	}
	raw, err := evaluate(t.Context(), s.target, "[log.join(), innerWidth, innerHeight, hero.offsetHeight, box.offsetWidth, scrollY].join('|')")
	if string(raw) != `"|800|600|600|100|0"` || err != nil {
		t.Errorf("the page noticed: %s %v", raw, err)
	}
}

// Without a viewport meta tag a phone lays the page out at 980 px and shows it
// reduced: picture and boxes must agree.
func TestReducedMobilePage(t *testing.T) {
	t.Parallel()
	o := quick()
	o.Viewport = model.Mobile
	s := openHTML(t, `<!doctype html><style>body{margin:0}</style><div style="height:3000px"></div><div id=a style="margin-left:490px;width:245px;height:300px;background:rgb(1,2,250)"></div>`, o)
	p, img := capturePage(t, s)
	r := byID(t, p, "a").Rect
	if want := (model.Rect{X: 195, Y: 3000 * 390. / 980, W: 97.5, H: 300 * 390. / 980}); !near(r, want, 0.5) {
		t.Errorf("box %v, want %v", r, want)
	}
	if boxes, err := s.Rects(t.Context(), "#a"); err != nil || len(boxes) != 1 || !near(boxes[0], r, 0.5) {
		t.Errorf("Rects = %v, %v", boxes, err)
	}
	if img.Rect.Dx() != 780 {
		t.Errorf("width %d", img.Rect.Dx())
	}
	in, out := rgb(img, int(2*(r.X+3)), int(2*(r.Y+3))), rgb(img, int(2*(r.X-3)), int(2*(r.Y+3)))
	if in != [3]uint8{1, 2, 250} || out != [3]uint8{255, 255, 255} {
		t.Errorf("inside %v, outside %v", in, out)
	}
	hits, err := s.HitTest(t.Context(), []Point{{r.X + 5, r.Y + 5}})
	if err != nil || len(hits[0]) == 0 || hits[0][0] != byID(t, p, "a").BackendID {
		t.Errorf("hits %v, %v", hits, err)
	}
}

func TestFingerprint(t *testing.T) {
	a, b := image.NewNRGBA(image.Rect(0, 0, 330, 200)), image.NewNRGBA(image.Rect(0, 0, 330, 200))
	b.SetNRGBA(5, 5, color.NRGBA{1, 0, 0, 0})
	b.SetNRGBA(20, 20, color.NRGBA{1, 0, 0, 0})
	b.SetNRGBA(329, 199, color.NRGBA{1, 0, 0, 0})
	f, g := newFingerprint(a), newFingerprint(b)
	changed := make([]bool, len(f.hash))
	if !f.mark(g, changed) {
		t.Fatal("not comparable")
	}
	got := f.areas(changed, 2)
	want := []model.Rect{{W: 16, H: 16}, {X: 160, Y: 96, W: 5, H: 4}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("areas %v, want %v", got, want)
	}
	near := []image.Rectangle{image.Rect(0, 0, 4, 4), image.Rect(6, 0, 10, 4), image.Rect(50, 0, 51, 1)}
	if m := mergeBoxes(near, 3); len(m) != 2 || m[0] != image.Rect(0, 0, 10, 4) {
		t.Errorf("merged into %v", m)
	}
	if f.mark(newFingerprint(image.NewNRGBA(image.Rect(0, 0, 330, 300))), changed) || f.mark(nil, changed) {
		t.Error("pictures of other sizes compared")
	}
	for i := range b.Pix {
		b.Pix[i] = 9
	}
	if f.mark(newFingerprint(b), changed) {
		t.Error("a change of everything counts as a moving part")
	}
}

// A picture that the browser does not deliver in time is asked for again.
func TestLatePicture(t *testing.T) {
	t.Parallel()
	b := variant(t, defaultMaxPixels, 0)
	b.shot = 700 * time.Millisecond
	web := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wait" {
			time.Sleep(2500 * time.Millisecond)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<style>body{margin:0;background:#00f}</style>`)
	})
	s := open(t, b, web.URL+"/", quick(), model.Credentials{})
	busy := make(chan struct{})
	go func() {
		defer close(busy)
		// Nothing else runs in the page until the answer is there.
		evaluate(t.Context(), s.target, `{ const x = new XMLHttpRequest(); x.open('GET', '/wait', false); x.send(); }`)
	}()
	defer func() { <-busy }()
	time.Sleep(200 * time.Millisecond)
	// Not Screenshot, which waits for the page before it asks.
	data, err := s.settled(t.Context(), image.Rect(0, 0, 800, 600), page.CaptureScreenshotParams{Format: page.CaptureScreenshotFormatPng})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, b, _ := img.At(400, 300).RGBA(); r != 0 || b != 0xffff {
		t.Errorf("got %v", img.At(400, 300))
	}
}

// Many layers need more tiles than the compositor keeps by default. None may
// be missing from the picture.
func TestManyLayers(t *testing.T) {
	t.Parallel()
	o := quick()
	o.Viewport = model.Mobile
	s := openHTML(t, `<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0}
		div{height:400px;position:relative;overflow:hidden}
		i{position:absolute;inset:0;will-change:transform;background:linear-gradient(#0a0,#0b0)} i:last-child{background:linear-gradient(90deg,#c00,#d00)}</style>
		<script>for (let i = 0; i < 20; i++) document.write('<div>' + '<i></i>'.repeat(12) + '</div>')</script>`, o)
	for range 3 {
		img, err := s.Screenshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		missing := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] < 0xc0 || img.Pix[i+1] != 0 {
				missing++
			}
		}
		if missing > 0 {
			t.Errorf("%d of %d pixels are missing", missing, len(img.Pix)/4)
		}
	}
}

// Whatever a page says about its scroll bars, they take no room.
func TestScrollbars(t *testing.T) {
	t.Parallel()
	const page = `<!doctype html><style>body{margin:0}#a{height:3000px;background:linear-gradient(90deg,red,blue)}
		#in{width:200px;height:100px;overflow-y:scroll}#in div{height:300px;background:lime}</style><style id=own></style><div id=a></div><div id=in><div id=deep></div></div>`
	o := quick()
	o.Viewport = model.Desktop
	s := openHTML(t, page, o)
	var plain *image.NRGBA
	for _, css := range []string{"", "html{scrollbar-gutter:stable}", "html{scrollbar-gutter:stable both-edges}", "html{overflow-y:scroll}",
		"html{scrollbar-gutter:stable;overflow-y:scroll}", "body{overflow-y:scroll;scrollbar-gutter:stable}", "html{scrollbar-width:thin;scrollbar-gutter:stable}",
		"::-webkit-scrollbar{width:20px}", "html::-webkit-scrollbar{width:20px}html{overflow-y:scroll}", "body::-webkit-scrollbar{width:20px}",
		"::-webkit-scrollbar{width:20px}html{scrollbar-gutter:stable}", "#in{scrollbar-gutter:stable}"} {
		raw, err := evaluate(t.Context(), s.target, fmt.Sprintf("own.textContent = %q; ", css)+"[innerWidth, document.documentElement.clientWidth, a.offsetWidth, a.getBoundingClientRect().x, deep.offsetWidth].join()")
		if string(raw) != `"1440,1440,1440,0,200"` || err != nil {
			t.Errorf("%q: %s %v", css, raw, err)
		}
		img, err := s.Screenshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if plain == nil {
			plain = img
		} else if n := differing(plain, img); n != 0 {
			t.Errorf("%q: %d pixels differ", css, n)
		}
	}
}
