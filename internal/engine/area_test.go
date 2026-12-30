package engine

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/model"
)

const areaPage = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>p</title><style>
* { box-sizing: border-box } body { margin: 0; font: 16px/20px Arial, sans-serif; color: #222; background: #fff; overflow-x: hidden }
section { height: 700px; padding: 30px; background: #eef; border-bottom: 3px solid #99a } section:nth-child(even) { background: #fee }
.card { width: 200px; height: 90px; padding: 10px; background: #fff; box-shadow: 0 4px 12px #0006; border-radius: 9px }
.cut { height: 100px; overflow: hidden } .cut p { margin: 0; height: 300px; background: linear-gradient(#0a0, #00a) }
.fade { background-image: linear-gradient(#fff, #f80) } .over { position: relative; z-index: 1; margin-top: -40px; background: #ff0 }
.bar { position: fixed; bottom: 0; left: 0; right: 0; height: 30px; background: #333 } svg { width: 40px; height: 40px }
CSS</style><div class="bar"></div><main><section id="s1"><p class="t1">One</p><div class="card">Card</div></section><section id="s2"><div class="cut"><p>Inside</p></div></section>
<section id="s3" class="fade"><p>Three</p></section><section id="s4"><div class="over">Over</div><svg><path d="M0 0h40v40z"/></svg></section>
<section id="s5"><input value="x"><button>Go</button></section><section id="s6"><p class="last">Last</p></section></main>`

// Whatever is changed, what is outside of the parts that touched returns stays
// the same pixel by pixel, and the partial measurement is the full one.
func TestTouched(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	serve := func(css string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(strings.Replace(areaPage, "CSS", css, 1)))
		}))
	}
	ref, tgt := serve(`.card { color: #a00 } .last { margin-top: 40px }`), serve("")
	defer ref.Close()
	defer tgt.Close()
	o := model.DefaultOptions()
	o.AllowInternal = []string{strings.TrimPrefix(ref.URL, "http://"), strings.TrimPrefix(tgt.URL, "http://")}
	lab, err := New(Config{}).OpenLab(t.Context(), []LabView{{Reference: ref.URL, Target: tgt.URL, Viewport: model.Desktop, Measured: true}, {Reference: ref.URL, Target: tgt.URL, Viewport: model.Mobile}}, o, 2, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	defer lab.Close()

	for view, v := range []model.Viewport{model.Desktop, model.Mobile} {
		base, err := lab.Measure(t.Context(), view, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			css  string
			part bool // small enough to be taken alone
		}{
			{".card { color: #a00; }", true}, {".card { box-shadow: 0 20px 40px #000; }", true}, {".card { height: 160px; }", true},
			{".t1 { font-size: 30px; }", true}, {".cut { height: 160px; }", true}, {".cut { overflow: visible; }", true}, {".fade { height: 700px; background-image: none; }", false},
			{"#s2 { height: 760px; }", false}, {"#s5 { padding-top: 60px; }", true}, {".over { margin-top: 0px; }", true}, {".over { z-index: -1; }", true},
			{".bar { height: 80px; }", true}, {"svg { width: 80px; }", true}, {".last { margin-top: 40px; }", true}, {"#s6 { height: 600px; }", false},
			{"body { background-color: #000; }", false}, {".card { opacity: 0.5; }", true}, {".card { border-radius: 40px; }", true}, {".card { filter: blur(9px); }", false},
			{"p { color: #0a0; }", false}, {"#s1 { overflow: hidden; }", true}, {"input { width: 300px; }", true}, {".card { transform: translateY(100px); }", true},
		} {
			sel, body, _ := strings.Cut(strings.TrimSuffix(c.css, "; }"), " { ")
			f := &model.Fix{Selector: sel, CSS: c.css}
			for _, d := range strings.Split(body, "; ") {
				prop, value, _ := strings.Cut(d, ": ")
				f.Declarations = append(f.Declarations, model.Declaration{Property: prop, Value: value})
			}
			p, err := lab.Probe(t.Context(), view, "", c.css, f)
			if err != nil {
				t.Fatal(c.css, err)
			}
			part, err := lab.Glance(t.Context(), view, p, base, c.css)
			if err != nil {
				t.Fatal(c.css, err)
			}
			if c.part && part == nil {
				t.Errorf("%s: %q is not taken alone: %v %v", v.Name, c.css, p.bound, p.spans)
			}
			full, err := lab.Measure(t.Context(), view, c.css)
			if err != nil {
				t.Fatal(c.css, err)
			}
			was, now := base.shot.image(), full.shot.image()
			if part != nil && (part.Changed != full.Changed || !bytes.Equal(part.shot.image().Pix, now.Pix)) {
				t.Errorf("%s: %q gives %d changed pixels in part and %d as a whole", v.Name, c.css, part.Changed, full.Changed)
			}
			// The rest, also when it is too much to be worth it.
			if p.bound {
				for y := range min(was.Rect.Dy(), now.Rect.Dy()) {
					at, in := float64(y)/v.DPR, false
					for _, s := range p.spans {
						in = in || at >= s.Y && at <= s.Y+s.H
					}
					if !in && !bytes.Equal(was.Pix[y*was.Stride:][:was.Stride], now.Pix[y*now.Stride:][:now.Stride]) {
						t.Errorf("%s: %q changes row %d, which is outside of %v", v.Name, c.css, y, p.spans)
						break
					}
				}
			}
			if ok, err := lab.Steady(t.Context(), view, p, base, ""); err != nil || part != nil && !ok {
				t.Errorf("%s: after %q the page is not as before (%v)", v.Name, c.css, err)
			}
		}
	}
}
