package engine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/model"
)

const probePage = `<!doctype html><meta charset="utf-8"><title>p</title><style>
body { margin: 0; font: 16px/20px Arial, sans-serif; color: #222; background: #fff }
p { margin: 0 0 10px } #top { height: 40px; background: #dde } .hidden { display: none }
CSS</style><div id="top">Header</div><p class="note">First note</p><p class="note two">Second note</p><p class="last">The last line</p><p class="hidden">Not seen</p>`

// TestProbe reads in Chromium what a fix does before its pixels are measured,
// and then judges single elements.
func TestProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	serve := func(css string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(strings.Replace(probePage, "CSS", css, 1)))
		}))
	}
	ref, tgt := serve(`.two { color: #a00 }`), serve(`body #top { height: 60px }`)
	defer ref.Close()
	defer tgt.Close()
	o := model.DefaultOptions()
	o.AllowInternal = []string{strings.TrimPrefix(ref.URL, "http://"), strings.TrimPrefix(tgt.URL, "http://")}
	lab, err := New(Config{}).OpenLab(t.Context(), []LabView{{Reference: ref.URL, Target: tgt.URL, Viewport: model.Desktop}}, o, 1, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	defer lab.Close()

	fix := func(css string) *model.Fix {
		sel, body, _ := strings.Cut(strings.TrimSuffix(css, "; }"), " { ")
		prop, value, _ := strings.Cut(body, ": ")
		return &model.Fix{Selector: sel, CSS: css, Declarations: []model.Declaration{{Property: prop, Value: value}}}
	}
	probe := func(css string) *Probe {
		t.Helper()
		p, err := lab.Probe(t.Context(), 0, "", css, fix(css))
		if err != nil || p == nil {
			t.Fatal(css, p, err)
		}
		return p
	}
	if p := probe("#top { height: 40px; }"); p.Touched != 0 || p.Seen {
		t.Errorf("a more specific rule wins: %+v", p)
	}
	if p := probe(".last { padding-top: -6px; }"); p.Touched != 0 || p.Seen {
		t.Errorf("not a valid value: %+v", p)
	}
	if p := probe(".hidden { color: #a00; }"); p.Seen {
		t.Errorf("nobody sees it: %+v", p)
	}
	if p := probe(".two { flex-wrap: wrap; }"); p.Touched == 0 || p.Seen {
		t.Errorf("it is not a flex container: %+v", p)
	}
	if p := probe(".two { color: #a00; }"); p.Right == 0 || p.Broken != 0 || !p.Seen {
		t.Errorf("the right one: %+v", p)
	}
	if p := probe(".note { color: #a00; }"); p.Broken == 0 || !strings.Contains(p.Example, "color") {
		t.Errorf("the first note is right already: %+v", p)
	}

	// The height moves every line to its place. None of them changes.
	const height = "body #top { height: 40px; }"
	before, err := lab.Analyze(t.Context(), 0, "")
	if err != nil {
		t.Fatal(err)
	}
	p := probe(height)
	after, err := lab.Measure(t.Context(), 0, height)
	if err != nil {
		t.Fatal(err)
	}
	everywhere := []model.Rect{{W: 1440, H: 900}}
	if v := lab.Judge(0, p, before, after, everywhere); v.Broken != 0 || after.Changed >= before.Changed {
		t.Errorf("%+v, %d changed pixels and then %d", v, before.Changed, after.Changed)
	}
	const wrong = ".last { color: #0a0; }"
	p = probe(wrong)
	if after, err = lab.Measure(t.Context(), 0, wrong); err != nil {
		t.Fatal(err)
	}
	if v := lab.Judge(0, p, before, after, everywhere); v.Broken == 0 || v.OwnAfter <= v.OwnBefore {
		t.Errorf("the last line was right: %+v", v)
	}
	// The same after a new load, where the nodes have other ids.
	if after, err = lab.Fresh(t.Context(), 0, wrong); err != nil {
		t.Fatal(err)
	}
	if v := lab.Judge(0, &Probe{}, before, after, everywhere); v.Broken == 0 {
		t.Errorf("after a new load: %+v", v)
	}
}
