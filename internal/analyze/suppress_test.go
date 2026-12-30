package analyze

import (
	"slices"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/match"
	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

// The utility class is on an element that is right already: the fix must not
// reach it.
func TestUtilitySelectorIsNarrowed(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(
			E("section", "intro", "", E("div", "u-box", "padding-top: 10px; background-color: rgb(240, 240, 240)", T("Intro text"))),
			E("section", "offer", "", E("div", "u-box", css+"; background-color: rgb(240, 240, 240)", T("Offer text"))),
			p("After"))
	}
	f := only(t, run(t, page("padding-top: 10px"), page("padding-top: 40px")))
	if f.Fix == nil || f.Fix.Scope == nil {
		t.Fatalf("%+v", f.Fix)
	}
	if s := f.Fix.Scope; f.Fix.Selector == ".u-box" || !s.Safe || s.Matches != 1 || s.Affected != 1 {
		t.Errorf("%s %+v", f.Fix.Selector, s)
	}
	// The rule that wins in the style sheet is the utility: it stays out.
	AttachRules(f, nil, []model.Rule{{Selector: ".u-box", Property: "padding-top", Value: "40px", Active: true}})
	if f.Fix.Selector == ".u-box" {
		t.Error("widened to the rule of the utility class")
	}
}

func TestScopeCounts(t *testing.T) {
	pg := Page(
		E("div", "u-box a", "color: rgb(1, 1, 1)", T("One")),
		E("div", "u-box b", "color: rgb(9, 9, 9)", T("Two")),
		E("section", "c", "", E("div", "u-box", "color: rgb(5, 5, 5)", T("Three"))))
	x := indexClasses(pg)
	for sel, want := range map[string]int{
		".u-box": 3, "div.u-box.a": 1, "section > .u-box": 1, "section div": 1, ".a, .b": 2, ".none": 0, "body > div:nth-of-type(2)": 1, ".a .u-box": 0,
	} {
		if got, ok := x.matching(sel); !ok || len(got) != want {
			t.Errorf("%s matches %d %v, want %d", sel, len(got), ok, want)
		}
	}
	if _, ok := x.matching("a:hover"); ok {
		t.Error("counted a selector it does not know")
	}

	a := &analysis{Input: Input{Tgt: pg, Match: &match.Result{}}, sel: x}
	owner := slices.IndexFunc(pg.Nodes, func(n model.Node) bool { return n.Attrs["class"] == "u-box a" })
	issue := &issue{owners: []int{owner}, changes: []change{{prop: "color", tgt: "rgb(1, 1, 1)", fix: "rgb(9, 9, 9)"}}}
	if s := a.scope(".u-box", issue); s.Safe || s.Matches != 3 || s.Affected != 1 || !strings.Contains(s.Note, "1 would change and should not") || !strings.Contains(s.Note, "1 have the wanted value") {
		t.Errorf("%+v", s)
	}
	if s := a.scope(".a, .b", issue); !s.Safe || s.Matches != 2 {
		t.Errorf("%+v", s)
	}
}

// A box as tall as what is in it is never the cause.
func TestHeightThatComesFromTheContent(t *testing.T) {
	page := func(lh string) *model.Page {
		return Page(E("section", "outer", "background-color: rgb(240, 240, 240)", E("div", "inner", "", E("p", "copy", "line-height: "+lh, T("Some text here")))), p("After"), p("Last"))
	}
	o := run(t, page("20px"), page("50px"))
	f := only(t, o)
	if !strings.Contains(f.Title, "Line height") || f.Fix == nil || f.Impact == 0 {
		t.Errorf("%s", titles(o))
	}
	for _, d := range f.Fix.Declarations {
		if d.Property == "height" || d.Property == "width" {
			t.Errorf("proposes %+v", d)
		}
	}
}

func TestUnexplainedIsOneGroupPerSection(t *testing.T) {
	page := func(colour string) *model.Page {
		return Page(E("section", "a", "", p("First words"), E("div", "", "height: 400px"), p("Second words")), E("h2", "", colour, T("A title")))
	}
	ref, tgt := page("color: rgb(0, 0, 0)"), page("color: rgb(200, 0, 0)")
	regions := []model.Region{}
	for i, n := range ref.Nodes {
		if n.Kind == model.KindText {
			regions = append(regions, region([]string{"r1", "r2", "r3"}[len(regions)], ref.Nodes[i].Rect))
		}
	}
	o := runWith(t, ref, tgt, regions, nil)
	if len(o.Findings) != 2 || o.Findings[1].Fix == nil || o.Findings[0].Cause.Status != model.CauseUnexplained || !slices.Equal(o.Findings[0].Regions, []string{"r1", "r2"}) {
		t.Fatalf("%s", titles(o))
	}
	if o.SuppressedTotal != 1 || o.Suppressed[0].By != "f1" || o.Suppressed[0].Reason == "" {
		t.Errorf("%+v", o.Suppressed)
	}
}

// No region is lost: each one is in a finding.
func TestSuppressedRegionsStayInTheAccount(t *testing.T) {
	page := func(display string) *model.Page {
		return Page(E("div", "row", "display: "+display+"; background-color: rgb(240, 240, 240)", E("div", "x", "", T("One")), E("div", "y", "", T("Two")), E("div", "z", "", T("Three"))), p("After"))
	}
	ref, tgt := page("flex"), page("block")
	regions := Regions(ref, tgt)
	o := runWith(t, ref, tgt, regions, nil)
	in := map[string]bool{}
	for _, f := range o.Findings {
		for _, r := range f.Regions {
			in[r] = true
		}
	}
	for _, r := range regions {
		if !in[r.ID] {
			t.Errorf("%s is in no finding:%s", r.ID, titles(o))
		}
	}
	if f := only(t, o); !strings.Contains(f.Title, "Layout") {
		t.Errorf("%s", titles(o))
	}
}

func TestTitlesNameTheHeading(t *testing.T) {
	pg := Page(E("div", "card", "", E("span", "", "", T("-")), E("h3", "", "", T("Opening hours")), p("We are open every day of the week from nine to six")), E("div", "dots", "", E("i", "", "", T("-")), E("b", "", "", T("+"))), E("footer", "", "", p("One"), p("Two")))
	want := map[string]string{"card": "the block of 'Opening hours'", "dots": "the block div.dots"}
	for i, n := range pg.Nodes {
		if w := want[n.Attrs["class"]]; w != "" && boxLabel(pg, i) != w {
			t.Errorf("%q, want %q", boxLabel(pg, i), w)
		}
		if n.Tag == "footer" && boxLabel(pg, i) != "the footer" {
			t.Errorf("%q", boxLabel(pg, i))
		}
	}
}

// The same space on the element or on its first child looks the same.
func TestSpaceThatWentToTheChildIsNotADifference(t *testing.T) {
	page := func(outer, inner, colour string) *model.Page {
		return Page(E("div", "body", "background-color: rgb(240, 240, 240); padding-top: "+outer, E("div", "content", "padding-top: "+inner, E("p", "", colour, T("Some words")))), p("After"))
	}
	o := run(t, page("16px", "0px", "color: rgb(0, 0, 0)"), page("0px", "16px", "color: rgb(200, 0, 0)"))
	if f := only(t, o); !strings.Contains(f.Title, "colour") {
		t.Errorf("%s", titles(o))
	}
}

func TestNoValueThatNoPageHas(t *testing.T) {
	pg := Page(E("div", "a", "margin-top: 10px", T("Some words")))
	i := slices.IndexFunc(pg.Nodes, func(n model.Node) bool { return n.Attrs["class"] == "a" })
	a := &analysis{Input: Input{Ref: pg, Tgt: pg, Match: &match.Result{Pairs: []match.Pair{{Ref: i, Tgt: i}}, TgtTo: map[int]int{i: 0}}}}
	for fix, want := range map[string]bool{"10px": true, "49.1px": false, "24px": false} {
		if got := a.measured(&issue{owners: []int{i}, changes: []change{{prop: "margin-top", fix: fix}}}); got != want {
			t.Errorf("%s: %v", fix, got)
		}
	}
}

func TestImpactsAreNeverMoreThanWhatChanged(t *testing.T) {
	page := func(outer, inner, colour string) *model.Page {
		return Page(E("div", "outer", "background-color: rgb(240, 240, 240); padding-top: "+outer, E("div", "inner", "background-color: rgb(250, 250, 250); padding-top: "+inner, E("p", "", colour, T("Some words")), p("Other words"))), p("After"))
	}
	ref, tgt := page("0px", "0px", "color: rgb(0, 0, 0)"), page("40px", "10px", "color: rgb(200, 0, 0)")
	regions := []model.Region{region("r1", model.Rect{W: 1200, H: 200})}
	o := runWith(t, ref, tgt, regions, nil)
	sum, by := 0, map[string]int{}
	for _, f := range o.Findings {
		sum += f.Impact
		by[f.Cause.Property+f.Cause.Selector] = f.Impact
	}
	if len(o.Findings) < 3 || sum > regions[0].ChangedPixels || sum < regions[0].ChangedPixels-3 {
		t.Errorf("%d of %d %v%s", sum, regions[0].ChangedPixels, by, titles(o))
	}
}

// Both boxes fill what is around them: the padding is the only cause.
func TestWidthThatFollowsFromTheParent(t *testing.T) {
	page := func(pad string) *model.Page {
		return Page(E("section", "wrap", "padding-left: "+pad+"; padding-right: "+pad, E("div", "border-default", "background-color: rgb(220, 220, 220)", E("p", "", "", T("Some words here")))), p("After"))
	}
	o := run(t, page("0px"), page("16px"))
	f := only(t, o)
	if !strings.Contains(f.Title, "padding") || strings.Contains(f.Fix.CSS, "width") {
		t.Errorf("%s", titles(o))
	}
	f = &model.Finding{Cause: model.Cause{Property: "width"}, Fix: &model.Fix{Selector: ".a", Declarations: []model.Declaration{{Property: "width", Value: "390px"}}}}
	AttachRules(f, nil, []model.Rule{{Selector: ".a", Property: "width", Value: "100%", Active: true}})
	if f.Fix != nil {
		t.Errorf("a size that no style sheet sets: %+v", f.Fix)
	}
	f = &model.Finding{Cause: model.Cause{Property: "width"}, Fix: &model.Fix{Selector: ".a", Declarations: []model.Declaration{{Property: "width", Value: "390px"}}}}
	AttachRules(f, []model.Rule{{Selector: ".b", Property: "width", Value: "390px", Active: true}}, nil)
	if f.Fix == nil {
		t.Error("a size that the reference declares was dropped")
	}
}

func TestSizeThatNoRuleSetsLeavesTheFix(t *testing.T) {
	f := &model.Finding{Cause: model.Cause{Property: "margin-top"}, Fix: &model.Fix{Selector: ".a", Declarations: []model.Declaration{{Property: "margin-top", Value: "8px"}, {Property: "width", Value: "1424px"}}}}
	AttachRules(f, nil, []model.Rule{{Selector: ".a", Property: "margin-top", Value: "0px", Active: true}})
	if f.Fix == nil || strings.Contains(f.Fix.CSS, "width") || !strings.Contains(f.Fix.CSS, "margin-top: 8px") {
		t.Errorf("%+v", f.Fix)
	}
}

func TestSliderPositionIsState(t *testing.T) {
	page := func(x, colour string) *model.Page {
		return Page(E("div", "swiper", "", E("div", "swiper-wrapper", "transform: "+x, E("div", "slide", "", E("p", "", colour, T("One slide"))))), p("After"))
	}
	ref, tgt := page("none", "color: rgb(0, 0, 0)"), page("matrix(1, 0, 0, 1, -40, 0)", "color: rgb(200, 0, 0)")
	o := run(t, ref, tgt)
	f := find(o, "Sliders or maps")
	if f == nil || f.Severity != model.SeverityInfo || f.Fix != nil || len(o.Findings) != 2 {
		t.Errorf("%s", titles(o))
	}
}

func TestVariableInsteadOfALongList(t *testing.T) {
	page := func(font string) *model.Page {
		var kids []*El
		for _, c := range []string{"e-a1b2c3d-l", "e-86d2477-l", "e-0f88f54-l", "e-d677769-l", "e-1ba73c8-l"} {
			kids = append(kids, E("div", "", "", E("p", c, "font-family: "+font, T("Words of "+c))))
		}
		return Page(append(kids, E("h2", "", "font-family: Georgia", T("A title")))...)
	}
	f := only(t, run(t, page("Lato"), page("Exo")))
	if f.Fix == nil || !strings.Contains(f.Fix.Note, "No shared rule: the fix needs 5 selectors") || !f.Fix.Scope.Uniform {
		t.Fatalf("%+v", f.Fix)
	}
	list := f.Fix.Selector
	AttachRules(f, nil, []model.Rule{{Selector: ".e-a1b2c3d-l", Property: "font-family", Value: "var(--text-font)", Active: true}})
	if f.Fix.Selector != ":root" || !strings.Contains(f.Fix.CSS, "--text-font: Lato") || len(f.Alternatives) == 0 || f.Alternatives[0].Selector != list {
		t.Errorf("%+v %+v", f.Fix, f.Alternatives)
	}
}

// The rows that one page lacks can be far below what makes it shorter: they
// count for it all the same.
func TestRowsOfOnePageGoToTheirCause(t *testing.T) {
	block := E("section", "map", "height: 300px; background-color: rgb(90, 150, 210)", T("Old pier"))
	ref := Page(p("Before"), block, p("After"), p("Last"))
	tgt := Page(p("Before"), p("After"), p("Last"))
	regions := Regions(ref, tgt)
	rows := model.Rect{X: 0, Y: 400, W: ref.Width, H: 300}
	regions = append(regions, model.Region{ID: "rows", Reference: &rows, ChangedPixels: 90000, MeanDelta: 0.4})
	f := runWith(t, ref, tgt, regions, nil).Findings[0]
	if f.Category != model.CategoryMissing || f.Impact < 90000 || !slices.Contains(f.Regions, "rows") {
		t.Errorf("%s %d %v", f.Title, f.Impact, f.Regions)
	}
}

func TestWritable(t *testing.T) {
	pg := Page(E("div", "row", "display: flex", E("div", "item", "display: block", T("One"))), E("div", "grid", "display: grid", T("Two")))
	a := &analysis{Input: Input{Tgt: pg}}
	at := func(class string) int {
		return slices.IndexFunc(pg.Nodes, func(n model.Node) bool { return n.Attrs["class"] == class })
	}
	for _, x := range [][4]string{
		{"row", "align-items", "flow-start", "flex-start"}, {"row", "align-items", "safe flow-end", "safe flex-end"},
		{"item", "align-self", "flow-start", "flex-start"}, {"item", "align-items", "flow-start", "start"},
		{"grid", "align-items", "flow-end", "end"}, {"grid", "align-items", "center", "center"}, {"row", "display", "flow-root", "flow-root"},
	} {
		if got := a.writable(change{prop: x[1], fix: x[2]}, at(x[0])); got != x[3] {
			t.Errorf("%s %s: %s is written %s, want %s", x[0], x[1], x[2], got, x[3])
		}
	}
}
