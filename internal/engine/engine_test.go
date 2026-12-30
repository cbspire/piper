package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/analyze"
	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

const (
	refURL = "https://reference.example/"
	tgtURL = "https://target.example/"
)

// fakeSession is a white page with black rectangles; injected CSS replaces
// what it paints.
type fakeSession struct {
	panics  bool // instead of a capture
	page    *model.Page
	painted []image.Rectangle
	byCSS   map[string][]image.Rectangle
	stuck   bool // restore does nothing
	rects   map[string][]model.Rect
	h       int
	hitErr  error
	points  []point

	mu     sync.Mutex
	now    []image.Rectangle
	sheets []*string
	clips  int
	closed bool
	shots  int
}

func (s *fakeSession) draw() *image.NRGBA {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shots++
	img := image.NewNRGBA(image.Rect(0, 0, 200, s.h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for _, r := range s.now {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.SetNRGBA(x, y, color.NRGBA{A: 255})
			}
		}
	}
	return img
}

func (s *fakeSession) Capture(context.Context) (*model.Page, *image.NRGBA, error) {
	if s.panics {
		panic("no page")
	}
	s.now = s.painted
	return s.page, s.draw(), nil
}
func (s *fakeSession) Screenshot(context.Context) (*image.NRGBA, error) {
	if s.now == nil {
		s.now = s.painted
	}
	return s.draw(), nil
}
func (s *fakeSession) Rects(_ context.Context, sel string) ([]model.Rect, error) {
	if sel == "!" {
		return nil, errors.New("bad selector")
	}
	return s.rects[sel], nil
}
func (s *fakeSession) Rules(_ context.Context, id int64, props []string) ([]model.Rule, error) {
	return []model.Rule{{Selector: fmt.Sprint("n", id), Property: props[0], Source: "https://u:hunter22@target.example/a.css?token=sheetsecret"}}, nil
}
func (s *fakeSession) HitTest(_ context.Context, points []point) ([][]int64, error) {
	s.points = points
	if s.hitErr != nil {
		return nil, s.hitErr
	}
	out := make([][]int64, len(points))
	for i := range out {
		out[i] = []int64{99, 7} // the first one is not in the snapshot
	}
	return out, nil
}
func (s *fakeSession) InjectCSS(_ context.Context, css string) (func(context.Context) error, error) {
	if css == "bad" {
		return nil, errors.New("syntax")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sheet := &css
	s.sheets = append(s.sheets, sheet)
	s.show()
	return func(context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.stuck {
			s.sheets = slices.DeleteFunc(s.sheets, func(o *string) bool { return o == sheet })
			s.show()
		}
		return nil
	}, nil
}

// show paints what all the sheets give together, or else what the last one
// that is known gives.
func (s *fakeSession) show() {
	var names []string
	for _, c := range s.sheets {
		names = append(names, *c)
	}
	s.now = s.painted
	for _, key := range append(names, strings.Join(names, "+")) {
		if p, ok := s.byCSS[key]; ok {
			s.now = p
		}
	}
}
func (s *fakeSession) Close() error { s.closed = true; return nil }

type fakeBrowser struct {
	sessions map[string]*fakeSession
	openErr  error
	block    bool
	closed   atomic.Bool
}

func (b *fakeBrowser) Version() string { return "Fake 1" }
func (b *fakeBrowser) Close() error    { b.closed.Store(true); return nil }
func (b *fakeBrowser) Open(ctx context.Context, url string, _ model.Options, _ model.Credentials) (session, error) {
	if b.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if b.openErr != nil {
		return nil, b.openErr
	}
	for host, s := range b.sessions {
		if strings.Contains(url, host) {
			return s, nil
		}
	}
	return nil, errors.New("unknown page")
}

// fakeCompare compares the same coordinates, one region for the whole change.
func fakeCompare(_ context.Context, ref, tgt image.Image, o imaging.Options) (*imaging.Result, error) {
	b := ref.Bounds()
	r := &imaging.Result{Mask: image.NewGray(b), Bands: []model.Band{{H: float64(b.Dy())}}}
	box := image.Rectangle{}
	for y := range b.Dy() {
		for x := range b.Dx() {
			ignored := false
			for _, ig := range o.IgnoreReference {
				ignored = ignored || image.Pt(x, y).In(ig)
			}
			if ignored {
				r.Ignored++
				continue
			}
			r.Compared++
			r.RawTotal++
			if ref.At(x, y) != tgt.At(x, y) {
				r.Changed++
				r.Raw++
				r.Mask.SetGray(x, y, color.Gray{Y: 255})
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if r.Changed > 0 {
		c := model.Rect{X: float64(box.Min.X), Y: float64(box.Min.Y), W: float64(box.Dx()), H: float64(box.Dy())}
		r.Regions = []model.Region{{ID: "r1", Reference: &c, Target: &c, ChangedPixels: r.Changed}}
	}
	return r, nil
}

func fakeCount(a, b image.Image, ra, rb image.Rectangle, o imaging.Options) int {
	n := 0
	rb = rb.Add(b.Bounds().Min) // the areas are relative to the images
	for y := range ra.Dy() {
		for x := range ra.Dx() {
			skip := false
			for _, ig := range o.IgnoreReference {
				skip = skip || image.Pt(x, y).In(ig)
			}
			if !skip && a.At(ra.Min.X+x, ra.Min.Y+y) != b.At(rb.Min.X+x, rb.Min.Y+y) {
				n++
			}
		}
	}
	return n
}

func page(url string) *model.Page {
	return &model.Page{URL: url, FinalURL: url, Title: "Page", Viewport: model.Desktop, Width: 200, Height: 100,
		Nodes: []model.Node{{BackendID: 7, Parent: -1, Kind: model.KindElement, Tag: "html"}}}
}

type rig struct {
	e        *Engine
	br       *fakeBrowser
	ref, tgt *fakeSession
	launched atomic.Int32
	scope    match.Scope
}

func newRig(css ...string) *rig {
	r := &rig{}
	r.ref = &fakeSession{page: page(refURL), painted: []image.Rectangle{}, h: 100}
	r.tgt = &fakeSession{page: page(tgtURL), painted: []image.Rectangle{image.Rect(10, 10, 30, 30)}, h: 100, byCSS: map[string][]image.Rectangle{
		"fix":   {},
		"half":  {image.Rect(10, 10, 20, 30)},
		"none":  {image.Rect(10, 10, 30, 30)},
		"worse": {image.Rect(10, 10, 30, 30), image.Rect(100, 50, 150, 90)},
		"moved": {image.Rect(100, 50, 110, 60)}, // fixes the area, breaks another place
	}}
	r.br = &fakeBrowser{sessions: map[string]*fakeSession{"reference.example": r.ref, "target.example": r.tgt}}
	r.e = New(Config{Version: "test"})
	r.e.steps = steps{
		launch:       func(context.Context, capture.Config) (browser, error) { r.launched.Add(1); return r.br, nil },
		compare:      fakeCompare,
		countChanged: fakeCount,
		match: func(_, _ *model.Page, s match.Scope) *match.Result {
			r.scope = s
			return &match.Result{Pairs: []match.Pair{{}}}
		},
		analyze: func(in analyze.Input) *analyze.Output {
			out := &analyze.Output{ImplementationTotal: 3}
			for i, c := range css {
				f := model.Finding{ID: fmt.Sprint("f", i+1), Severity: model.SeverityHigh, Regions: []string{"r1"}, Cause: model.Cause{Status: model.CauseProbable}}
				if c != "" {
					f.Fix = &model.Fix{CSS: c}
				}
				out.Findings = append(out.Findings, f)
				out.Wanted = append(out.Wanted, analyze.Wanted{Finding: i, Ref: -1, Tgt: 0, Properties: []string{"color"}})
			}
			return out
		},
		attachRules: func(f *model.Finding, _, tgt []model.Rule) { f.Cause.Rules = tgt },
		apply:       func(f *model.Finding, v model.Verification) { f.Fix.Verification = &v },
	}
	return r
}

func request() Request {
	o := model.DefaultOptions()
	o.Verify = true
	return Request{Reference: refURL, Target: tgtURL, Options: o}
}

func TestCompare(t *testing.T) {
	r := newRig("fix", "half", "none", "worse", "moved", "bad", "")
	var stages []string
	req := request()
	req.Progress = func(s string) { stages = append(stages, s) }
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(stages, " "); got != "queued capturing comparing analyzing verifying" {
		t.Errorf("stages: %s", got)
	}
	if c := res.Report.CombinedFix; c == nil || c.CSS != "fix" || c.BeforePixels != 400 || c.AfterPixels != 0 {
		t.Errorf("combined: %+v", c)
	}
	for _, f := range res.Report.Findings[:6] {
		if f.Fix.Verification == nil {
			t.Errorf("%s was not tried", f.ID)
		}
	}
	if s := res.Report.Summary; s.ChangedPixels != 400 || s.Identical || s.Implementation != 3 || s.BySeverity["high"] != 7 || s.Similarity != 1-400.0/20000 {
		t.Errorf("summary: %+v", s)
	}
	if !r.ref.closed || !r.tgt.closed || !r.br.closed.Load() {
		t.Error("sessions or browser left open")
	}
	if len(r.e.slots) != 0 {
		t.Error("slot not released")
	}
	js, _ := json.Marshal(res.Report)
	if strings.Contains(string(js), `:null`) {
		t.Errorf("null list in %s", js)
	}
	for _, name := range []string{model.ArtifactReference, model.ArtifactTarget, model.ArtifactMask} {
		if res.Images[name] == nil {
			t.Errorf("no %s", name)
		}
	}
	if _, ok := res.Images[model.ArtifactDiff]; ok {
		t.Error("typed nil image")
	}
}

func TestSingleFixes(t *testing.T) {
	for css, want := range map[string]string{
		"fix": "resolved", "half": "improved", "none": "unchanged", "worse": "regressed", "moved": "improved", "bad": "failed",
	} {
		res, err := newRig(css).e.Compare(context.Background(), request())
		if err != nil {
			t.Fatal(err)
		}
		v := res.Report.Findings[0].Fix.Verification
		if v == nil || v.Status != want || v.BeforePixels != 400 || !v.Restored {
			t.Errorf("%s: got %+v, want %s", css, v, want)
		}
	}
}

func TestVerifyLimitAndDriftingPage(t *testing.T) {
	r := newRig("fix", "fix", "fix")
	req := request()
	req.Options.MaxVerify = 1
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Findings[1].Fix.Verification != nil || !hasWarning(res.Report, "2 proposed fixes were not tried") || !hasWarning(res.Report, "limit is 1.") {
		t.Errorf("limit not honoured: %v", res.Report.Warnings)
	}

	r = newRig("half", "fix")
	r.tgt.stuck = true
	res, err = r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	v := res.Report.Findings[0].Fix.Verification
	if v.Restored || v.Status != "failed" {
		t.Errorf("a page that does not go back cannot prove a fix: %+v", v)
	}
}

func TestIgnore(t *testing.T) {
	r := newRig()
	r.tgt.rects = map[string][]model.Rect{".ad": {{X: 10, Y: 10, W: 20, H: 10}}}
	r.tgt.page.Unstable = []model.Rect{{X: 10, Y: 20, W: 20, H: 5}}
	var got imaging.Options
	r.e.steps.compare = func(ctx context.Context, a, b image.Image, o imaging.Options) (*imaging.Result, error) {
		got = o
		return fakeCompare(ctx, a, b, o)
	}
	req := request()
	req.Options.Viewport = model.Mobile
	req.Options.IgnoreSelectors = []string{".ad", ".nothing", "!"}
	req.Options.IgnoreRegions = []model.Rect{{X: 1, Y: 1, W: 1.2, H: 1}}
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.IgnoreReference) != 1 || got.IgnoreReference[0] != image.Rect(2, 2, 5, 4) {
		t.Errorf("reference areas: %v", got.IgnoreReference)
	}
	if len(got.IgnoreTarget) != 2 || got.IgnoreTarget[0] != image.Rect(20, 20, 60, 40) || got.Scale != 2 {
		t.Errorf("target areas: %v", got.IgnoreTarget)
	}
	if len(res.Report.Ignored) != 3 {
		t.Errorf("ignored: %v", res.Report.Ignored)
	}
	for _, w := range []string{"matches nothing", "could not be evaluated", "was ignored"} {
		if !hasWarning(res.Report, w) {
			t.Errorf("no warning %q in %v", w, res.Report.Warnings)
		}
	}
}

func hasWarning(r *model.Report, s string) bool {
	return strings.Contains(strings.Join(r.Warnings, "\n"), s)
}

func TestSecretsDoNotReachTheReport(t *testing.T) {
	r := newRig("fix")
	r.tgt.page.FinalURL = "https://target.example/?api_key=querysecret"
	r.tgt.page.Title = "Hello cookiesecret"
	req := request()
	req.Target = "https://admin:passsecret@target.example/?api_key=querysecret&page=2"
	req.Options.Target = model.Credentials{
		Headers: map[string]string{"Authorization": "Bearer headersecret"},
		Cookies: []model.Cookie{{Name: "sid", Value: "cookiesecret"}},
	}
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(res.Report)
	for _, s := range []string{"passsecret", "querysecret", "headersecret", "cookiesecret", "sheetsecret", "hunter22", "admin"} {
		if strings.Contains(string(js), s) {
			t.Errorf("%s leaked", s)
		}
	}
	if res.Report.Target.URL != "https://target.example/?api_key=REDACTED&page=2" {
		t.Errorf("url: %s", res.Report.Target.URL)
	}
	if len(res.Report.Options.Target.Headers) != 0 {
		t.Error("credentials kept in the options")
	}
	if _, err := r.e.Verify(context.Background(), VerifyRequest{Report: res.Report, Reference: r.ref.draw(), Target: r.tgt.draw()}); err == nil || !strings.Contains(err.Error(), "not stored") {
		t.Errorf("verify with a redacted URL: %v", err)
	}

	r.br.openErr = errors.New("cannot open https://admin:passsecret@target.example/?api_key=querysecret")
	_, err = r.e.Compare(context.Background(), req)
	if err == nil || strings.Contains(err.Error(), "secret@") || strings.Contains(err.Error(), "querysecret") {
		t.Errorf("error: %v", err)
	}
}

func TestRedactURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://target.example/a?b=1&&c=%20":                "https://target.example/a?b=1&&c=%20",
		"https://u:p@target.example/a":                       "https://target.example/a",
		"https://target.example/?access_token=x&q=1":         "https://target.example/?access_token=REDACTED&q=1",
		"https://target.example/?X-Amz-Signature=abc":        "https://target.example/?X-Amz-Signature=REDACTED",
		"https://target.example/?author=me&keyword=k":        "https://target.example/?author=me&keyword=k",
		"https://target.example/?x=eyJhbGciOi.a.b":           "https://target.example/?x=REDACTED",
		"https://target.example/cb#access_token=zzz&state=1": "https://target.example/cb#access_token=REDACTED&state=1",
		"https://u:p@target.example/%zz?token=x":             "https://target.example/%zz",
	} {
		if got := RedactURL(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestPanicsBecomeErrors(t *testing.T) {
	r := newRig()
	r.e.steps.match = func(_, _ *model.Page, _ match.Scope) *match.Result { panic("boom") }
	if _, err := r.e.Compare(context.Background(), request()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("got %v", err)
	}
	r = newRig()
	// In the goroutine of one side. A plain panic: recovering from a nil
	// dereference can crash the Go runtime on Windows (golang/go#81238).
	r.tgt.panics = true
	if _, err := r.e.Compare(context.Background(), request()); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("got %v", err)
	}
	if !r.br.closed.Load() || len(r.e.slots) != 0 {
		t.Error("the browser or the slot leaked")
	}
}

func TestQueueAndCancellation(t *testing.T) {
	r := newRig()
	r.br.block = true
	r.e.slots = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		req := request()
		req.Progress = func(s string) {
			if s == "capturing" {
				close(started)
			}
		}
		_, err := r.e.Compare(ctx, req)
		done <- err
	}()
	<-started
	qctx, qcancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer qcancel()
	if _, err := r.e.Compare(qctx, request()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("queued: %v", err)
	}
	if n := r.launched.Load(); n != 1 {
		t.Errorf("%d browsers", n)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if !r.br.closed.Load() {
		t.Error("browser left running")
	}
}

func TestVerifyLater(t *testing.T) {
	r := newRig("half", "")
	req := request()
	req.Options.Verify = false
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Report
	if rep.Findings[0].Fix.Verification != nil || rep.CombinedFix != nil {
		t.Fatal("detection tried a fix")
	}
	verify := func(css string, ids ...string) (*VerifyResult, error) {
		return r.e.Verify(context.Background(), VerifyRequest{
			Report: rep, Reference: res.Images[model.ArtifactReference], Target: res.Images[model.ArtifactTarget], Findings: ids, CSS: css})
	}
	v, err := verify("fix", "f2")
	if err != nil || v.Own.Status != "resolved" || !v.Own.Restored || v.Improved != 1 || rep.CombinedFix != nil {
		t.Errorf("own css: %+v %v", v, err)
	}
	for _, ids := range [][]string{nil, {"f1"}} {
		v, err = verify("", ids...)
		if err != nil || v.Improved != 1 || strings.Join(v.Tried, " ") != "f1" || rep.Findings[0].Fix.Verification.Status != "improved" || rep.CombinedFix.AfterPixels != 200 {
			t.Errorf("proposed fix: %+v %v", v, err)
		}
	}
	if _, err := verify("", "f2"); !errors.Is(err, ErrNoCSS) {
		t.Errorf("no css: %v", err)
	}
	if _, err := verify("", "f9"); !errors.Is(err, ErrNoFinding) {
		t.Errorf("unknown finding: %v", err)
	}
	if _, err := verify("a{}"); err == nil {
		t.Error("css without a finding accepted")
	}
	if _, err := verify(strings.Repeat("a", maxCSS+1), "f1"); err == nil {
		t.Error("oversized css accepted")
	}
	r.tgt.painted = []image.Rectangle{image.Rect(0, 0, 200, 80)}
	if _, err := verify(""); !errors.Is(err, ErrTargetChanged) {
		t.Errorf("another page: %v", err)
	}
	r.tgt.painted = []image.Rectangle{image.Rect(10, 10, 30, 25)} // half a percent of the page
	if _, err := verify(""); !errors.Is(err, ErrTargetChanged) {
		t.Errorf("another element: %v", err)
	}
}

func TestAreaCountsTargetOnlyStrips(t *testing.T) {
	// 20 px were inserted in the target at reference row 50.
	bands := []model.Band{{ReferenceY: 0, TargetY: 0, H: 50}, {ReferenceY: -1, TargetY: 50, H: 20}, {ReferenceY: 50, TargetY: 70, H: 50}}
	strip := model.Region{ID: "r1", Target: &model.Rect{Y: 50, W: 200, H: 20}, ChangedPixels: 4000}
	other := model.Region{ID: "r2", Reference: &model.Rect{X: 5, Y: 90, W: 10, H: 10}, ChangedPixels: 100}
	f := &model.Finding{Regions: []string{"r1"}}
	a := newArea(f, []model.Region{strip, other}, bands, 1)
	if got := a.count(&imaging.Result{Bands: bands, Regions: []model.Region{strip, other}}); got != 4000 {
		t.Errorf("before: %d", got)
	}
	if got := a.count(&imaging.Result{Bands: []model.Band{{H: 100}}}); got != 0 {
		t.Errorf("after: %d", got)
	}
	if got := toReference(model.Rect{Y: 40, W: 10, H: 40}, bands); len(got) != 1 || got[0] != (model.Rect{Y: 40, W: 10, H: 20}) {
		t.Errorf("split: %v", got)
	}
}

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		before, after, elsewhere, page, pageBefore int
		want                                       string
	}{
		{1000, 0, 0, -1000, 5000, "resolved"},
		{1000, 50, 0, -950, 5000, "resolved"},
		{1000, 51, 0, -949, 5000, "improved"},
		{1000, 0, 500, -500, 5000, "improved"}, // moved the problem elsewhere
		{1000, 0, 1500, 500, 5000, "regressed"},
		{1000, 950, 0, -50, 5000, "improved"}, // the area has other differences too
		{1000, 950, 50, 0, 5000, "unchanged"}, // only moved
		{1000, 985, 0, -15, 5000, "unchanged"},
		{1000, 1010, 0, 10, 5000, "unchanged"},
		{1000, 1100, 0, 100, 5000, "regressed"},
		{0, 0, 0, 0, 0, "unchanged"},
		{0, 100, 0, 100, 0, "regressed"},
	} {
		if got, _ := judge(c.before, c.after, c.elsewhere, c.page, c.pageBefore, 4); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestWarnings(t *testing.T) {
	p := page(refURL)
	p.FinalURL = "https://login.reference.example/"
	p.Width, p.Height = 1600, 5000
	p.Warnings = []string{"blocked request"}
	p.Nodes = []model.Node{
		{Parent: -1, Kind: model.KindElement, Tag: "body", Children: []int{1}, Visible: true},
		{Parent: 0, Kind: model.KindElement, Tag: "div", Selector: "#bar", Fixed: true, Visible: true, Rect: model.Rect{W: 1000, H: 200}, Children: []int{2}},
		{Parent: 1, Kind: model.KindText, Text: "We use cookies", Visible: true},
	}
	got := strings.Join(pageWarnings("Reference", refURL, p, image.NewNRGBA(image.Rect(0, 0, 1600, 100))), "\n")
	for _, w := range []string{"blocked request", "redirected to another host", "scrolls sideways", "stops at 100 px", "#bar"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "bot check") {
		t.Error("false bot check")
	}
	p.Title = "Just a moment..."
	if got := strings.Join(pageWarnings("Reference", refURL, p, nil), "\n"); !strings.Contains(got, "bot check") {
		t.Error("bot check not seen")
	}
}

func TestValidate(t *testing.T) {
	if err := ValidateOptions(model.DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Options){
		"viewport":  func(o *model.Options) { o.Viewport.Width = 1e6 },
		"dpr":       func(o *model.Options) { o.Viewport.DPR = math.NaN() },
		"timeout":   func(o *model.Options) { o.Timeout = 24 * time.Hour },
		"nav":       func(o *model.Options) { o.NavTimeout = 0 },
		"threshold": func(o *model.Options) { o.Threshold = -1 },
		"scheme":    func(o *model.Options) { o.ColorScheme = "x" },
		"wait":      func(o *model.Options) { o.WaitUntil = "" },
		"locale":    func(o *model.Options) { o.Locale = "en\r\nX: y" },
		"agent":     func(o *model.Options) { o.UserAgent = "a\nb" },
		"region":    func(o *model.Options) { o.IgnoreRegions = []model.Rect{{X: -1}} },
		"selector":  func(o *model.Options) { o.HideSelectors = []string{" "} },
		"header":    func(o *model.Options) { o.Target.Headers = map[string]string{"X": "a\r\nb"} },
		"host":      func(o *model.Options) { o.Target.Headers = map[string]string{"Host": "a"} },
		"cookie":    func(o *model.Options) { o.Reference.Cookies = []model.Cookie{{Name: "a b"}} },
	} {
		o := model.DefaultOptions()
		change(&o)
		if ValidateOptions(o) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	for _, u := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "https://", "reference.example", "ftp://reference.example"} {
		if ValidateURL(u) == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestIdenticalPagesStopEarly(t *testing.T) {
	r := newRig("fix")
	r.tgt.painted = []image.Rectangle{}
	r.e.steps.match = func(_, _ *model.Page, _ match.Scope) *match.Result { t.Error("matched"); return &match.Result{} }
	r.e.steps.analyze = func(analyze.Input) *analyze.Output { t.Error("analysed"); return &analyze.Output{} }
	var stages []string
	req := request()
	req.Progress = func(s string) { stages = append(stages, s) }
	res, err := r.e.Compare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Report.Summary.Identical || res.Report.Summary.Similarity != 1 || r.tgt.points != nil || r.tgt.shots != 1 {
		t.Errorf("%+v, points %v, %d screenshots", res.Report.Summary, r.tgt.points, r.tgt.shots)
	}
	if strings.Join(stages, " ") != "queued capturing comparing" {
		t.Errorf("stages: %v", stages)
	}
}

func TestHitTest(t *testing.T) {
	r := newRig()
	if _, err := r.e.Compare(context.Background(), request()); err != nil {
		t.Fatal(err)
	}
	if n := len(r.ref.points); n == 0 || n > samplesPerRegion || len(r.tgt.points) != n {
		t.Errorf("%d and %d points", n, len(r.tgt.points))
	}
	if got := r.scope.RefHits["r1"]; len(got) != 1 || got[0] != 0 {
		t.Errorf("hits: %v", r.scope.RefHits)
	}
	r.tgt.hitErr = errors.New("no such frame")
	res, err := r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(res.Report, "Target: the browser could not tell") || len(r.scope.TgtHits) != 0 || len(r.scope.RefHits) != 1 {
		t.Errorf("warnings %v, scope %+v", res.Report.Warnings, r.scope)
	}
}

func TestSamples(t *testing.T) {
	mask := image.NewGray(image.Rect(0, 0, 600, 600))
	mask.SetGray(70, 90, color.Gray{Y: 255}) // at DPR 2: 35.25, 45.25
	moved := model.Region{ID: "a", Reference: &model.Rect{X: 30, Y: 40, W: 60, H: 60}, Target: &model.Rect{X: 30, Y: 140, W: 60, H: 60}, ChangedPixels: 1}
	extra := model.Region{ID: "b", Target: &model.Rect{Y: 10, W: 90, H: 90}, ChangedPixels: 50}
	got := samples([]model.Region{moved, extra}, mask, 2)
	if len(got) != 11 || got[0].region != "b" || got[0].ref != nil || *got[0].tgt != (point{45, 55}) {
		t.Fatalf("got %+v", got)
	}
	if s := got[9]; s.region != "a" || *s.ref != (point{35.25, 45.25}) || *s.tgt != (point{35.25, 145.25}) {
		t.Errorf("changed pixel: %v %v", s.ref, s.tgt)
	}
	if s := got[10]; *s.ref != (point{60, 70}) {
		t.Errorf("centre: %v", s.ref)
	}
	many := make([]model.Region, 500)
	for i := range many {
		many[i] = extra
	}
	if n := len(samples(many, mask, 1)); n != samplesTotal {
		t.Errorf("%d samples", n)
	}
}

func TestUnstableAreasCoverWholeTexts(t *testing.T) {
	p := page(tgtURL)
	p.Unstable = []model.Rect{{X: 48, Y: 16, W: 16, H: 16}}
	p.Nodes = append(p.Nodes,
		model.Node{Kind: model.KindText, Visible: true, Rect: model.Rect{X: 10, Y: 10, W: 60, H: 50}, LineRects: []model.Rect{{X: 10, Y: 14, W: 60, H: 20}, {X: 10, Y: 40, W: 60, H: 20}}},
		model.Node{Kind: model.KindText, Visible: true, Rect: model.Rect{X: 100, Y: 14, W: 60, H: 20}})
	if got := wholeTexts(p, p.Unstable); len(got) != 1 || got[0] != (model.Rect{X: 10, Y: 14, W: 60, H: 20}) {
		t.Errorf("got %v", got)
	}
}

// Two differences in one area: "grow" and "move" are both right, and the first
// one alone leaves more pixels different than before.
func TestFixesThatShareAnArea(t *testing.T) {
	r := newRig("grow", "bogus", "move")
	r.ref.painted = []image.Rectangle{image.Rect(10, 40, 30, 60)}
	r.tgt.painted = []image.Rectangle{image.Rect(10, 10, 30, 20)}
	r.tgt.byCSS = map[string][]image.Rectangle{
		"grow":            {image.Rect(10, 10, 30, 30)},
		"move":            {image.Rect(10, 40, 30, 50)},
		"bogus":           {image.Rect(10, 10, 30, 20)},
		"move+grow":       {image.Rect(10, 40, 30, 60)},
		"move+bogus":      {image.Rect(10, 40, 30, 50)},
		"move+grow+bogus": {image.Rect(10, 40, 30, 60)},
	}
	res, err := r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	fs := res.Report.Findings
	for i, want := range []string{"resolved", "unchanged", "improved"} {
		if got := fs[i].Fix.Verification; got == nil || got.Status != want || got.CSS != fs[i].Fix.CSS || !got.Restored {
			t.Errorf("%s: %+v, want %s", fs[i].ID, got, want)
		}
	}
	if n := fs[0].Fix.Note; !strings.Contains(n, "fix of f3,") {
		t.Errorf("note: %q", n)
	}
	c := res.Report.CombinedFix
	if c == nil || c.CSS != "move\n\ngrow" || strings.Join(c.Findings, " ") != "f3 f1" || c.BeforePixels != 600 || c.AfterPixels != 0 {
		t.Errorf("combined: %+v", c)
	}

	// One finding again: on top of the others, as before.
	v, err := r.e.Verify(context.Background(), VerifyRequest{Report: res.Report, Findings: []string{"f1"},
		Reference: res.Images[model.ArtifactReference], Target: res.Images[model.ArtifactTarget]})
	if err != nil || v.Improved != 1 || fs[0].Fix.Verification.Status != "resolved" || strings.Count(fs[0].Fix.Note, togetherMark) != 1 {
		t.Errorf("later: %+v %v, %+v", v, err, fs[0].Fix)
	}
	if c := res.Report.CombinedFix; strings.Join(c.Findings, " ") != "f3 f1" || c.AfterPixels != 0 {
		t.Errorf("combined later: %+v", c)
	}
}

func TestAlternatives(t *testing.T) {
	r := newRig("none")
	run := r.e.steps.analyze
	r.e.steps.analyze = func(in analyze.Input) *analyze.Output {
		out := run(in)
		out.Findings[0].Cause = model.Cause{Status: model.CauseProbable, Property: "margin", Summary: "wrong", Rules: []model.Rule{{Property: "margin"}}}
		alt := func(css string) model.Fix {
			return model.Fix{CSS: css, Selector: ".a", Declarations: []model.Declaration{{Property: "top", Value: "0px", Previous: "1px"}}}
		}
		out.Findings[0].Alternatives = []model.Fix{alt("half"), alt("fix"), alt("worse")}
		return out
	}
	res, err := r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	f := res.Report.Findings[0]
	if f.Fix.CSS != "fix" || f.Fix.Verification.Status != "resolved" || f.Cause.Property != "top" || !strings.Contains(f.Cause.Summary, "top on .a is 1px") || len(f.Cause.Rules) != 0 && f.Cause.Rules[0].Property != "top" {
		t.Errorf("winner: %+v, cause %+v", f.Fix, f.Cause)
	}
	var rest []string
	for _, a := range f.Alternatives {
		s := a.CSS + " untried"
		if a.Verification != nil {
			s = a.CSS + " " + a.Verification.Status
		}
		rest = append(rest, s)
	}
	if got := strings.Join(rest, ", "); got != "none unchanged, half improved, worse untried" {
		t.Errorf("alternatives: %s", got)
	}
	if c := res.Report.CombinedFix; c.CSS != "fix" || c.AfterPixels != 0 {
		t.Errorf("combined: %+v", c)
	}

	// The best of those that only help a little is applied again.
	r = newRig("half")
	run2 := r.e.steps.analyze
	r.e.steps.analyze = func(in analyze.Input) *analyze.Output {
		out := run2(in)
		out.Findings[0].Alternatives = []model.Fix{{CSS: "none"}, {CSS: "worse"}}
		return out
	}
	if res, err = r.e.Compare(context.Background(), request()); err != nil {
		t.Fatal(err)
	}
	if c := res.Report.CombinedFix; c == nil || c.CSS != "half" || c.AfterPixels != 200 || len(res.Report.Findings[0].Alternatives) != 2 {
		t.Errorf("combined: %+v", c)
	}
}

// clipSession can take a part of the page.
type clipSession struct{ *fakeSession }

func (s clipSession) ScreenshotRect(_ context.Context, r model.Rect) (*image.NRGBA, error) {
	s.clips++
	full := s.draw()
	s.shots--
	at := toDevice(r, 1).Intersect(full.Rect)
	out := image.NewNRGBA(at)
	draw.Draw(out, at, full, at.Min, draw.Src)
	return out, nil
}

func TestPaintIsMeasuredWithAPartOfThePage(t *testing.T) {
	r := newRig("red", "blue")
	r.tgt.h, r.ref.h = 400, 400
	r.tgt.painted = []image.Rectangle{image.Rect(10, 10, 30, 30), image.Rect(100, 60, 120, 70)}
	r.tgt.byCSS = map[string][]image.Rectangle{
		"red": {image.Rect(100, 60, 120, 70)}, "red+blue": {}, "blue": {image.Rect(10, 10, 30, 30)},
	}
	r.e.steps.launch = func(context.Context, capture.Config) (browser, error) { return clipBrowser{r.br}, nil }
	run := r.e.steps.analyze
	r.e.steps.analyze = func(in analyze.Input) *analyze.Output {
		out := run(in)
		for i, rect := range []model.Rect{{X: 10, Y: 10, W: 20, H: 20}, {X: 100, Y: 60, W: 20, H: 10}} {
			f := &out.Findings[i]
			f.Regions, f.Reference, f.Pixels = nil, &model.ElementRef{Rect: rect}, 400-i
			f.Fix.Selector, f.Fix.Declarations = "x", []model.Declaration{{Property: "color"}}
		}
		return out
	}
	res, err := r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	for i, before := range []int{400, 200} {
		if v := res.Report.Findings[i].Fix.Verification; v.Status != "resolved" || v.BeforePixels != before || v.AfterPixels != 0 {
			t.Errorf("fix %d: %+v", i, v)
		}
	}
	if c := res.Report.CombinedFix; c == nil || c.BeforePixels != 600 || c.AfterPixels != 0 {
		t.Errorf("combined: %+v", c)
	}
	// The capture, the page with every fix, and the page without.
	if r.tgt.clips != 2 || r.tgt.shots != 3 {
		t.Errorf("%d parts and %d whole pages", r.tgt.clips, r.tgt.shots)
	}
}

type clipBrowser struct{ *fakeBrowser }

func (b clipBrowser) Open(ctx context.Context, url string, o model.Options, c model.Credentials) (session, error) {
	s, err := b.fakeBrowser.Open(ctx, url, o, c)
	if err != nil {
		return nil, err
	}
	return clipSession{s.(*fakeSession)}, nil
}

// "fix" would resolve it, but its selector reaches elements that are right.
func TestUnsafeFixesAreNotTried(t *testing.T) {
	r := newRig("fix")
	run := r.e.steps.analyze
	r.e.steps.analyze = func(in analyze.Input) *analyze.Output {
		out := run(in)
		out.Findings[0].Fix.Scope = &model.Scope{Matches: 9, Affected: 1}
		return out
	}
	res, err := r.e.Compare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if f := res.Report.Findings[0]; f.Fix.Verification != nil || res.Report.CombinedFix != nil {
		t.Errorf("tried: %+v", f.Fix)
	}
	_, err = r.e.Verify(context.Background(), VerifyRequest{Report: res.Report, Findings: []string{res.Report.Findings[0].ID}})
	if !errors.Is(err, ErrNoCSS) || !strings.Contains(err.Error(), "9 elements") {
		t.Errorf("asked for it: %v", err)
	}
}

func TestVerificationBudget(t *testing.T) {
	r := newRig("fix", "fix")
	req := request()
	req.Options.Timeout = verifyReserve // nothing is left for the fixes
	res, err := r.e.Compare(context.Background(), req)
	if err != nil || !hasWarning(res.Report, "2 proposed fixes were not tried: the time") {
		t.Errorf("%v %v", res, err)
	}
}

func TestPairsOfOtherBands(t *testing.T) {
	v := &verifier{cmp: &imaging.Result{Bands: []model.Band{{H: 100}, {ReferenceY: -1, TargetY: 100, H: 20}, {ReferenceY: 100, TargetY: 120, H: 100}}}}
	v.opts.Scale = 1
	got := v.pairs(image.Rect(0, 150, 10, 160), true)
	if len(got) != 1 || got[0] != [2]image.Rectangle{image.Rect(0, 150, 10, 160), image.Rect(0, 170, 10, 180)} {
		t.Errorf("got %v", got)
	}
}

func TestDisjoint(t *testing.T) {
	n := 0
	for _, r := range disjoint([]image.Rectangle{image.Rect(0, 0, 10, 10), image.Rect(5, 5, 15, 15), image.Rect(20, 0, 25, 5), image.Rect(2, 2, 3, 3)}) {
		n += r.Dx() * r.Dy()
	}
	if n != 200 {
		t.Errorf("%d pixels, want 200", n)
	}
}

func TestUnstableAreasAreMerged(t *testing.T) {
	var many []model.Rect
	for i := range 80 {
		many = append(many, model.Rect{X: float64(i%8) * 20, Y: float64(i/8) * 20, W: 16, H: 16})
	}
	if got := mergeRects(many); len(got) != 1 || got[0] != (model.Rect{W: 156, H: 196}) {
		t.Errorf("a grid: %v", got)
	}
	far := []model.Rect{{W: 10, H: 10}, {X: 500, W: 10, H: 10}, {X: 5, Y: 5, W: 10, H: 10}}
	if got := mergeRects(far); len(got) != 2 {
		t.Errorf("far apart: %v", got)
	}
}
