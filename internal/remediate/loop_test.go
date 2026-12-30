package remediate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// A fake page is 100 rows of 100 pixels. Each defect paints rows until some
// CSS is there; each harm paints rows once some CSS is there.
type defect struct {
	rows  [2]int
	by    string // CSS that removes it
	after string // CSS without which the fix has no effect
	find  *model.Finding
}

type harm struct {
	rows [2]int
	css  string
	not  string // unless this is there too
}

type fakePage struct {
	defects []defect
	harms   []harm
}

type fakeLab struct {
	pages  []fakePage
	fresh  func(view int, s *engine.LabState)
	bad    string
	calls  int
	drift  string // CSS after which a page stays different, whatever is applied
	stuck  bool
	probe  func(view int, css string, f *model.Fix) *engine.Probe
	glance func(view int, css string) *engine.LabState
	judge  func(view int, after *engine.LabState, places []model.Rect) engine.Verdict
}

func (l *fakeLab) Noise(int) int { return 0 }

func (l *fakeLab) Probe(_ context.Context, view int, _, css string, f *model.Fix) (*engine.Probe, error) {
	if l.probe == nil {
		return nil, nil
	}
	return l.probe(view, css, f), nil
}

func (l *fakeLab) Glance(_ context.Context, view int, p *engine.Probe, _ *engine.LabState, css string) (*engine.LabState, error) {
	if l.glance == nil {
		return nil, nil
	}
	return l.glance(view, css), nil
}

func (l *fakeLab) Steady(context.Context, int, *engine.Probe, *engine.LabState, string) (bool, error) {
	return !l.stuck, nil
}

func (l *fakeLab) Judge(view int, _ *engine.Probe, _, after *engine.LabState, places []model.Rect) engine.Verdict {
	if l.judge == nil {
		return engine.Verdict{Broken: len(places)}
	}
	return l.judge(view, after, places)
}

func (l *fakeLab) state(view int, css string, analyze bool) *engine.LabState {
	l.calls++
	s, mask := &engine.LabState{Compared: 10000}, image.NewGray(image.Rect(0, 0, 100, 100))
	defer func() { s.Mask = engine.NewMask(mask) }()
	paint := func(rows [2]int) {
		n := 0
		for y := rows[0]; y < rows[1]; y++ {
			for x := range 100 {
				if mask.GrayAt(x, y).Y == 0 {
					mask.SetGray(x, y, color.Gray{Y: 255})
					s.Changed++
				}
				n++
			}
		}
		at := &model.Rect{Y: float64(rows[0]), W: 100, H: float64(rows[1] - rows[0])}
		s.Regions = append(s.Regions, model.Region{Reference: at, Target: at, ChangedPixels: n, MeanDelta: 1})
	}
	for _, d := range l.pages[view].defects {
		if strings.Contains(css, d.by) && strings.Contains(css, d.after) {
			continue
		}
		paint(d.rows)
		if analyze && d.find != nil {
			f := *d.find
			f.Impact = 100 * (d.rows[1] - d.rows[0])
			s.Findings = append(s.Findings, f)
		}
	}
	for _, h := range l.pages[view].harms {
		if strings.Contains(css, h.css) && (h.not == "" || !strings.Contains(css, h.not)) {
			paint(h.rows)
		}
	}
	if l.drift != "" && strings.Contains(css, l.drift) {
		l.stuck = true
	}
	if l.stuck {
		paint([2]int{95, 100})
	}
	s.Similarity = 1 - float64(s.Changed)/10000
	s.RawSimilarity = s.Similarity
	return s
}

func (l *fakeLab) Analyze(_ context.Context, view int, css string) (*engine.LabState, error) {
	return l.state(view, css, true), nil
}

func (l *fakeLab) Measure(_ context.Context, view int, css string) (*engine.LabState, error) {
	if l.bad != "" && strings.Contains(css, l.bad) {
		return nil, &engine.CSSError{Err: errors.New("no valid rule")}
	}
	return l.state(view, css, false), nil
}

func (l *fakeLab) Fresh(_ context.Context, view int, css string) (*engine.LabState, error) {
	s := l.state(view, css, false)
	if l.fresh != nil {
		l.fresh(view, s)
	}
	return s, nil
}

func safe(sel, css string) model.Fix {
	return model.Fix{Selector: sel, CSS: css, Scope: &model.Scope{Matches: 1, Affected: 1, Safe: true}}
}

func finding(title string, depth int, fixes ...model.Fix) *model.Finding {
	f := &model.Finding{Title: title, Target: &model.ElementRef{Selector: title, Breadcrumb: make([]string, depth)}}
	f.Cause.Property = title
	if len(fixes) > 0 {
		f.Fix, f.Alternatives = &fixes[0], fixes[1:]
	}
	return f
}

func pagesOf(n int, viewports ...model.Viewport) (out []*Page) {
	if len(viewports) == 0 {
		viewports = []model.Viewport{model.Desktop}
	}
	for i := range n {
		for _, v := range viewports {
			v.DPR = 1
			out = append(out, &Page{Path: "/" + string(rune('a'+i)), Viewport: v})
		}
	}
	return out
}

func runLoop(t *testing.T, lab *fakeLab, pages []*Page, limit int) *Log {
	t.Helper()
	log, err := Loop(t.Context(), lab, pages, limit, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	return log
}

func outcome(log *Log) (out []string) {
	for _, it := range log.Iterations {
		s := "no "
		if it.Accepted {
			s = "ok "
		}
		if it.Pruned {
			s = "pruned "
		}
		out = append(out, s+it.CSS)
	}
	return out
}

func expect(t *testing.T, log *Log, want ...string) {
	t.Helper()
	if got := outcome(log); !slices.Equal(got, want) {
		t.Errorf("iterations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The limit cuts the small fixes, not a large one that only paints.
func TestLargestFirst(t *testing.T) {
	layout := finding("layout", 1, safe(".l", ".l { width: 1px; }"))
	paint := finding("paint", 5, safe(".p", ".p { color: red; }"))
	paint.Fix.Declarations = []model.Declaration{{Property: "color", Value: "red"}}
	lab := &fakeLab{pages: []fakePage{{defects: []defect{
		{rows: [2]int{0, 5}, by: ".l", find: layout},
		{rows: [2]int{20, 60}, by: ".p", find: paint},
	}}}}
	expect(t, runLoop(t, lab, pagesOf(1), 1), "ok .p { color: red; }")
	expect(t, runLoop(t, lab, pagesOf(1), 0), "ok .p { color: red; }", "ok .l { width: 1px; }")
}

func TestOuterLayoutFirstWithTheSameImpact(t *testing.T) {
	inner := finding("inner", 5, safe(".in", ".in { width: 1px; }"))
	outer := finding("outer", 2, safe(".out", ".out { width: 2px; }"))
	paint := finding("paint", 1, safe(".p", ".p { color: red; }"))
	paint.Fix.Declarations = []model.Declaration{{Property: "color", Value: "red"}}
	lab := &fakeLab{pages: []fakePage{{defects: []defect{
		{rows: [2]int{50, 60}, by: ".out", find: inner}, // a consequence of the outer one
		{rows: [2]int{0, 10}, by: ".out", find: outer},
		{rows: [2]int{20, 30}, by: ".p", find: paint},
	}}}}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "ok .out { width: 2px; }", "ok .p { color: red; }")
	if r := log.Iterations[0].Resolved; len(r) != 2 {
		t.Errorf("resolved: %+v", r)
	}
	if !log.Improved || log.After != 1 || log.StopReason != "no visible difference is left" {
		t.Errorf("%+v", log)
	}
	if !strings.Contains(log.CSS, ".out") || !strings.Contains(log.CSS, ".p {") {
		t.Error(log.CSS)
	}
}

func TestFixThatBreaksAnotherPage(t *testing.T) {
	broad, narrow := safe(".title", ".title { color: red; }"), safe(".hero .title", ".hero .title { color: red; }")
	lab := &fakeLab{pages: []fakePage{
		{defects: []defect{{rows: [2]int{0, 10}, by: "color: red", find: finding("title", 1, broad, narrow)}}},
		{harms: []harm{{rows: [2]int{60, 70}, css: "\n.title"}, {rows: [2]int{60, 70}, css: ".title", not: ".hero"}}},
	}}
	pages := pagesOf(2)
	pages[1].Validate = true // a page only to validate is as strong
	log := runLoop(t, lab, pages, 0)
	expect(t, log, "no "+broad.CSS, "ok "+narrow.CSS)
	it := log.Iterations[0]
	if len(it.Pages) != 2 || len(it.Pages[1].Regressions) != 1 || !strings.Contains(it.Reason, "/b at desktop") {
		t.Errorf("%+v", it)
	}
	if !log.Improved || strings.Contains(log.CSS, broad.CSS+"\n") && !strings.Contains(log.CSS, narrow.CSS) {
		t.Error(log.CSS)
	}
}

func TestOnlyOneViewport(t *testing.T) {
	fix := safe(".menu", ".menu { gap: 8px; }")
	f := finding("menu", 1, fix)
	lab := &fakeLab{pages: []fakePage{
		{harms: []harm{{rows: [2]int{0, 20}, css: ".menu", not: "@media"}}},
		{defects: []defect{{rows: [2]int{0, 20}, by: ".menu", find: f}}},
	}}
	log := runLoop(t, lab, pagesOf(1, model.Desktop, model.Mobile), 0)
	expect(t, log, "no "+fix.CSS, "ok @media (max-width: 767px) {\n  .menu { gap: 8px; }\n}")
	if !log.Improved || log.Iterations[1].Media != "(max-width: 767px)" {
		t.Errorf("%+v", log.Iterations[1])
	}

	// A breakpoint of the site is better than the usual one.
	f.Cause.Rules = []model.Rule{{Media: "(max-width: 600px)"}}
	log = runLoop(t, lab, pagesOf(1, model.Desktop, model.Mobile), 0)
	if m := log.Iterations[1].Media; m != "(max-width: 600px)" {
		t.Error(m)
	}
}

func TestUnsafeFixesAreNeverTried(t *testing.T) {
	missing := model.Fix{Selector: ".a", CSS: ".a { color: red; }"}
	wide := safe(".b", ".b { color: red; }")
	wide.Scope = &model.Scope{Matches: 40, Affected: 1}
	elsewhere := safe(".b", ".b { width: 1px; }") // fine on this page, not on the other one
	lab := &fakeLab{pages: []fakePage{
		{defects: []defect{{rows: [2]int{0, 9}, by: ".a", find: finding("a", 1, missing)}, {rows: [2]int{10, 19}, by: ".b", find: finding("b", 1, wide)}}},
		{defects: []defect{{rows: [2]int{0, 9}, by: ".b", find: finding("c", 1, elsewhere)}}},
	}}
	log := runLoop(t, lab, pagesOf(2), 0)
	expect(t, log)
	if len(log.Skipped) != 3 || log.Improved || log.CSS != "" || log.Before != log.After {
		t.Errorf("%+v", log)
	}
}

func TestRejectedFixGetsAnotherChance(t *testing.T) {
	first, second := safe(".x", ".x { width: 1px; }"), safe(".y", ".y { width: 1px; }")
	lab := &fakeLab{pages: []fakePage{{defects: []defect{
		{rows: [2]int{0, 10}, by: ".x", after: ".y", find: finding("x", 1, first)},
		{rows: [2]int{20, 30}, by: ".y", find: finding("y", 2, second)},
	}}}}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "no "+first.CSS, "ok "+second.CSS, "ok "+first.CSS)
	if log.Iterations[0].Reason != "no measurable improvement" {
		t.Error(log.Iterations[0].Reason)
	}
}

func TestPrune(t *testing.T) {
	first, both := safe(".s", ".s { width: 1px; }"), safe(".l", ".l { width: 1px; }")
	lab := &fakeLab{pages: []fakePage{{defects: []defect{{rows: [2]int{0, 30}, by: "width: 1px", find: finding("s", 1, first)}, {rows: [2]int{40, 60}, by: ".l", find: finding("l", 2, both)}}}}}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "pruned "+first.CSS, "ok "+both.CSS)
	if strings.Contains(log.CSS, ".s ") || !log.Improved || log.Accepted() != 1 {
		t.Error(log.CSS)
	}
}

func TestLimitAndBadCSS(t *testing.T) {
	bad, good := safe(".bad", ".bad {"), safe(".g", ".g { width: 1px; }")
	lab := &fakeLab{bad: ".bad", pages: []fakePage{{defects: []defect{{rows: [2]int{0, 10}, by: ".g", find: finding("x", 1, bad, good)}}}}}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "no "+bad.CSS, "ok "+good.CSS)
	log = runLoop(t, lab, pagesOf(1), 1)
	expect(t, log, "no "+bad.CSS)
	if log.Improved || log.StopReason != "the limit of 1 iterations was reached" {
		t.Errorf("%+v", log)
	}
}

func TestPatchThatDoesNotHoldAfterLoading(t *testing.T) {
	fix := safe(".x", ".x { width: 1px; }")
	lab := &fakeLab{
		pages: []fakePage{{defects: []defect{{rows: [2]int{0, 10}, by: ".x", find: finding("x", 1, fix)}}}},
		fresh: func(_ int, s *engine.LabState) { s.Changed, s.Similarity = 5000, 0.5 },
	}
	log := runLoop(t, lab, pagesOf(1), 0)
	if log.Improved || log.Valid || log.Pages[0].Worse == "" {
		t.Errorf("%+v", log)
	}
	var b bytes.Buffer
	log.Markdown(&b)
	if !strings.Contains(b.String(), "do not use it") {
		t.Error(b.String())
	}
}

func TestSameLogTwice(t *testing.T) {
	var logs [2][]byte
	for i := range logs {
		a, b := safe(".a", ".a { width: 1px; }"), safe(".b", ".b { width: 1px; }")
		lab := &fakeLab{pages: []fakePage{{defects: []defect{{rows: [2]int{0, 10}, by: ".a", find: finding("a", 1, a)}, {rows: [2]int{20, 30}, by: ".b", find: finding("b", 1, b)}}}}}
		log := runLoop(t, lab, pagesOf(1), 0)
		log.CreatedAt = log.CreatedAt.Truncate(1 << 62)
		logs[i], _ = json.Marshal(log)
	}
	if !bytes.Equal(logs[0], logs[1]) {
		t.Errorf("%s\n%s", logs[0], logs[1])
	}
}

func TestViews(t *testing.T) {
	q := Request{Reference: "https://reference.example/x?token=abcdefgh", Target: "https://target.example/x", Viewports: []model.Viewport{model.Desktop, model.Mobile},
		Pages: []string{"/a", "/a", "/b?c=1"}, ValidatePages: []string{"/a", "/v"}, Options: model.DefaultOptions()}
	pages, open, err := q.views()
	if err != nil || len(pages) != 8 || len(open) != 8 {
		t.Fatal(len(pages), err)
	}
	if open[4].Target != "https://target.example/b?c=1" || pages[2].Validate || !pages[6].Validate {
		t.Errorf("%+v", open)
	}
	if strings.Contains(pages[0].Reference, "abcdefgh") {
		t.Error(pages[0].Reference)
	}
	if err := q.Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"//other.example/", "https://other.example/", "a", "/\\other.example", ""} {
		r := q
		if r.Pages = []string{bad}; bad == "" {
			r = q
			r.Viewports = nil
		}
		if r.Validate() == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	q.Pages = []string{"/1", "/2", "/3", "/4", "/5", "/6", "/7", "/8"}
	if q.Validate() == nil {
		t.Error("too many pages")
	}
}

// Blank rows that the target lacks count one pixel each, which no mask has: they
// are not new when they were there before.
func TestBlankRowsAreNotIntroduced(t *testing.T) {
	blank := func(rows int) *engine.LabState {
		return &engine.LabState{Changed: rows, Mask: engine.NewMask(image.NewGray(image.Rect(0, 0, 100, 400))),
			Regions: []model.Region{{Reference: &model.Rect{Y: 20, W: 100, H: float64(rows)}, ChangedPixels: rows}}}
	}
	if fresh, n := introduced(blank(140), blank(140), 1); n != 0 || len(fresh) != 0 {
		t.Errorf("the same page has %d new pixels, %v", n, fresh)
	}
	if _, n := introduced(blank(140), blank(200), 1); n != 60 {
		t.Errorf("%d new pixels for 60 more blank rows", n)
	}
}

// The first patch leaves the page in another state, which must not be blamed on
// the next one.
func TestPageThatKeepsATrace(t *testing.T) {
	lab := &fakeLab{drift: "bad{}", pages: []fakePage{{
		defects: []defect{
			{rows: [2]int{0, 30}, by: "never{}", find: finding("first", 1, safe("a", "bad{}"))},
			{rows: [2]int{40, 42}, by: "good{}", find: finding("second", 2, safe("b", "good{}"))},
		},
	}}}
	log, err := Loop(context.Background(), lab, []*Page{{Path: "/", Viewport: model.Desktop}}, 0, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := slices.IndexFunc(log.Iterations, func(i *Iteration) bool { return i.CSS == "good{}" && i.Accepted }); n < 0 {
		t.Errorf("the good patch was refused: %+v", log.Iterations[len(log.Iterations)-1])
	}
}
