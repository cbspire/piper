package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/model"
)

const restPage = `<!doctype html><meta charset="utf-8"><title>p</title><style>
body { margin: 0; font: 16px/20px Arial, sans-serif; color: #222; background: #fff }
h1 { margin: 0; padding: 10px 20px; font-size: 24px; line-height: 30px; color: #123 }
p { margin: 0 0 10px; padding: 0 20px }
.box { width: 260px; height: 80px; margin: 0 20px; background: #dde }
.over { position: relative; width: 200px; height: 60px; margin: -30px 0 20px 60px; background: #fc0 }
#alike { color: #345 }
CSS</style><h1 id="title">A title</h1><p id="note">A note about the page</p><div class="box" id="box">Box</div><div class="over" id="over">Over</div>EXTRA<p id="alike">The same on both pages</p><p id="last">The last line</p>`

const (
	restRefCSS = `h1 { color: #a00; font-size: 32px; line-height: 40px } #note { margin-bottom: 30px } .over { background: #0a0; margin-left: 90px }`
	restExtra  = `<p id="only">Only in the reference</p>`
)

// restSites serves the two pages and returns the options to reach them.
func restSites(t *testing.T) (view LabView, o model.Options) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	serve := func(css, extra string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(strings.NewReplacer("CSS", css, "EXTRA", extra).Replace(restPage)))
		}))
		t.Cleanup(s.Close)
		return s
	}
	ref, tgt := serve(restRefCSS, restExtra), serve("", "")
	o = model.DefaultOptions()
	o.AllowInternal = []string{strings.TrimPrefix(ref.URL, "http://"), strings.TrimPrefix(tgt.URL, "http://")}
	return LabView{Reference: ref.URL, Target: tgt.URL, Viewport: model.Desktop}, o
}

func restLab(t *testing.T, e *Engine, o model.Options, views ...LabView) *Lab {
	t.Helper()
	lab, err := e.OpenLab(t.Context(), views, o, 1, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lab.Close)
	return lab
}

// The reference is closed after the first analysis, and a page that is only
// measured keeps nothing of it.
func TestRestCloses(t *testing.T) {
	view, o := restSites(t)
	measured := view
	measured.Measured = true
	lab := restLab(t, New(Config{}), o, view, measured)

	if s := lab.views[0].sides[0]; s.sess != nil || s.still == nil {
		t.Errorf("a normal view: session %v, still %v", s.sess, s.still)
	}
	if s := lab.views[1].sides[0]; s.sess != nil || s.still != nil {
		t.Errorf("a measured view: session %v, still %v", s.sess, s.still)
	}
	if _, err := lab.Analyze(t.Context(), 1, ""); err == nil {
		t.Error("a measured view was analysed")
	}
}

// openSession hides Still, so the page stays open.
type openSession struct{ session }

type openBrowser struct {
	browser
	url string
}

func (b openBrowser) Open(ctx context.Context, url string, o model.Options, cred model.Credentials) (session, error) {
	s, err := b.browser.Open(ctx, url, o, cred)
	if err != nil || url != b.url {
		return s, err
	}
	return openSession{s}, nil
}

// countingBrowser counts how often one page is opened.
type countingBrowser struct {
	browser
	url   string
	opens *atomic.Int32
}

func (b countingBrowser) Open(ctx context.Context, url string, o model.Options, cred model.Credentials) (session, error) {
	if url == b.url {
		b.opens.Add(1)
	}
	return b.browser.Open(ctx, url, o, cred)
}

// A closed reference explains the differences as an open one does.
func TestRestSameFindings(t *testing.T) {
	view, o := restSites(t)
	closed := restLab(t, New(Config{}), o, view)
	e := New(Config{})
	launch := e.steps.launch
	e.steps.launch = func(ctx context.Context, c capture.Config) (browser, error) {
		br, err := launch(ctx, c)
		if err != nil {
			return nil, err
		}
		return openBrowser{br, view.Reference}, nil
	}
	open := restLab(t, e, o, view)
	if closed.views[0].sides[0].still == nil || open.views[0].sides[0].sess == nil {
		t.Fatal("one reference should be closed and the other one open")
	}
	var visits atomic.Int32
	closed.br = countingBrowser{closed.br, view.Reference, &visits}

	// The first patch repairs one difference. The second one also changes an
	// element that was alike, whose rules were not kept.
	referenceRules := 0
	for _, css := range []string{"h1 { color: #a00; }", "#alike { color: #c0c; padding-left: 50px; }"} {
		want, err := open.Analyze(t.Context(), 0, css)
		if err != nil {
			t.Fatal(err)
		}
		got, err := closed.Analyze(t.Context(), 0, css)
		if err != nil {
			t.Fatal(err)
		}
		if len(want.Findings) < 3 || len(got.Findings) != len(want.Findings) {
			t.Fatalf("%s: %d findings with the reference closed, %d with it open", css, len(got.Findings), len(want.Findings))
		}
		for i, w := range want.Findings {
			g := got.Findings[i]
			selector := func(f model.Finding) string {
				if f.Target != nil {
					return f.Target.Selector
				}
				if f.Reference != nil {
					return f.Reference.Selector
				}
				return ""
			}
			referenceRules += len(w.Cause.Reference)
			if selector(g) != selector(w) {
				t.Errorf("%s: finding %d is about %q instead of %q", css, i, selector(g), selector(w))
			}
			if !reflect.DeepEqual(g.Cause.Rules, w.Cause.Rules) {
				t.Errorf("%s: %s: rules %+v instead of %+v", css, selector(w), g.Cause.Rules, w.Cause.Rules)
			}
			if !reflect.DeepEqual(g.Cause.Reference, w.Cause.Reference) {
				t.Errorf("%s: %s: reference rules %+v instead of %+v", css, selector(w), g.Cause.Reference, w.Cause.Reference)
			}
			if !reflect.DeepEqual(g.Cause, w.Cause) {
				t.Errorf("%s: %s: cause %+v instead of %+v", css, selector(w), g.Cause, w.Cause)
			}
			if !reflect.DeepEqual(g.Fix, w.Fix) {
				t.Errorf("%s: %s: fix %+v instead of %+v", css, selector(w), g.Fix, w.Fix)
			}
		}
	}
	if referenceRules == 0 {
		t.Error("no finding has rules of the reference, so nothing was compared")
	}
	t.Logf("the reference was visited %d more times", visits.Load())
}

// Rules that were not kept are read on one more visit, and only one.
func TestRestLearnsOnce(t *testing.T) {
	view, o := restSites(t)
	lab := restLab(t, New(Config{}), o, view)
	var visits atomic.Int32
	lab.br = countingBrowser{lab.br, view.Reference, &visits}
	ref := lab.views[0].sides[0]

	i := slices.IndexFunc(ref.page.Nodes, func(n model.Node) bool { return n.Selector == "#alike" })
	if i < 0 {
		t.Fatal("no #alike")
	}
	id := ref.page.Nodes[i].BackendID
	props := []string{"color"}
	if _, err := ref.asks().Rules(t.Context(), id, props); !errors.Is(err, capture.ErrNotKept) {
		t.Fatalf("an element that is alike: %v", err)
	}
	for range 2 {
		if err := ref.learn(t.Context(), []int64{id}); err != nil {
			t.Fatal(err)
		}
	}
	if n := visits.Load(); n != 1 {
		t.Errorf("%d visits instead of one", n)
	}
	if rules, err := ref.asks().Rules(t.Context(), id, props); err != nil || len(rules) == 0 {
		t.Errorf("after the visit: %+v, %v", rules, err)
	}
}

// A page that does not load ends OpenLab, and nothing of it stays waiting.
func TestRestOpenFails(t *testing.T) {
	view, o := restSites(t)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close() // nobody listens there
	o.AllowInternal = append(o.AllowInternal, strings.TrimPrefix(gone.URL, "http://"))
	badRef, badTgt, measured := view, view, view
	badRef.Reference, badTgt.Target, measured.Measured = gone.URL, gone.URL, true

	for _, c := range []struct {
		name  string
		views []LabView
	}{
		{"bad target in the middle", []LabView{view, measured, badTgt, view, measured}},
		{"bad reference first", []LabView{badRef, view, view, measured}},
		{"every page bad", []LabView{badRef, badTgt, badRef, badTgt}},
	} {
		for _, workers := range []int{1, 4} {
			e := New(Config{})
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			done := make(chan error, 1)
			go func() {
				lab, err := e.OpenLab(ctx, c.views, o, workers, func(int) {})
				if lab != nil {
					lab.Close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil || ctx.Err() != nil {
					t.Errorf("%s, %d workers: %v", c.name, workers, err)
				}
			case <-time.After(100 * time.Second):
				t.Fatalf("%s, %d workers: OpenLab does not return", c.name, workers)
			}
			cancel()
			if len(e.slots) != 0 {
				t.Errorf("%s, %d workers: the browser slot is still taken", c.name, workers)
			}
			stacks := make([]byte, 1<<20)
			for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				s := string(stacks[:runtime.Stack(stacks, true)])
				if !strings.Contains(s, "(*Lab).openAll") {
					break
				}
				if time.Now().After(until) {
					t.Fatalf("%s, %d workers: a page is still loading:\n%s", c.name, workers, s)
				}
			}
		}
	}
}
