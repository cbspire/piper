package analyze

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/match"
	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

func region(id string, r model.Rect) model.Region {
	q := r
	return model.Region{ID: id, Reference: &r, Target: &q, ChangedPixels: int(r.W * r.H / 3), MeanDelta: 0.3}
}

func find(o *Output, title string) *model.Finding {
	for i := range o.Findings {
		if strings.HasPrefix(o.Findings[i].Title, title) {
			return &o.Findings[i]
		}
	}
	return nil
}

func TestSameImageEncodedAgainIsApart(t *testing.T) {
	page := func(a, b string) *model.Page {
		return Page(Img(a, 400, 300), p("Between"), Img(b, 400, 300), p("After"))
	}
	ref, tgt := page("https://a.test/red.jpg", "https://a.test/blue.jpg"), page("https://b.test/red.jpg", "https://b.test/green.jpg")
	var regions []model.Region
	for i := range ref.Nodes {
		if ref.Nodes[i].Image != "" {
			regions = append(regions, region([]string{"r1", "r2"}[len(regions)], ref.Nodes[i].Rect))
		}
	}
	regions[0].Soft = true
	o := runWith(t, ref, tgt, regions, nil)
	soft, other := find(o, "Images are encoded or scaled differently"), find(o, "Image differs")
	if len(o.Findings) != 2 || soft == nil || other == nil {
		t.Fatalf("want the encoding and the content apart:%s", titles(o))
	}
	if soft.Fix != nil || other.Fix != nil || !reflect.DeepEqual(soft.Regions, []string{"r1"}) || !reflect.DeepEqual(other.Regions, []string{"r2"}) {
		t.Errorf("%s", titles(o))
	}
	if soft.Severity != model.SeverityLow && soft.Severity != model.SeverityInfo {
		t.Errorf("severity %s", soft.Severity)
	}
}

func TestFarPlacesWithOneCauseNearPlacesWithTwo(t *testing.T) {
	page := func(note, size string) *model.Page {
		return Page(E("p", "note", note, T("First note")), E("h2", "", size, T("A title")), E("div", "", "height: 900px"), E("p", "note", note, T("Second note")))
	}
	o := run(t, page("color: rgb(0, 0, 0)", "letter-spacing: 0px"), page("color: rgb(160, 0, 0)", "letter-spacing: 3px"))
	c := find(o, "Text colour differs")
	if len(o.Findings) != 2 || c == nil || len(c.Occurrences) != 1 || c.Fix == nil || c.Fix.Selector != ".note" {
		t.Fatalf("%s", titles(o))
	}
}

func TestOneRestyledElementIsOneFinding(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(E("a", "more", "display: inline-block; "+css, T("See all")), p("After"))
	}
	o := run(t, page("color: rgb(200, 0, 0); background-color: rgb(255, 255, 255)"), page("color: rgb(255, 255, 255); background-color: rgb(200, 0, 0)"))
	f := only(t, o)
	if f.Fix == nil || len(f.Fix.Declarations) != 2 || !strings.HasSuffix(f.Title, "'See all'") {
		t.Errorf("%s", titles(o))
	}
}

func TestSiblingsOfOneSideAreOneFinding(t *testing.T) {
	icons := func(names ...string) *model.Page {
		row := E("div", "social", "display: flex; height: 24px")
		for _, n := range names {
			row.Kids = append(row.Kids, E("span", "i-"+n, "", T(n)))
		}
		return Page(row, p("After"))
	}
	o := run(t, icons("one", "two", "three", "four"), icons("one"))
	f := only(t, o)
	if f.Category != model.CategoryMissing || len(f.Occurrences) != 2 {
		t.Errorf("%s", titles(o))
	}
}

func TestNarrowerPage(t *testing.T) {
	page := func(width string) *model.Page {
		var kids []*El
		for _, s := range []string{"One", "Two", "Three", "Four"} {
			kids = append(kids, E("h2", "", "text-align: center", T(s)))
		}
		pg := Page(E("div", "all", "width: "+width, kids...))
		for i := range pg.Nodes {
			if tag := pg.Nodes[i].Tag; tag == "body" || tag == "html" {
				pg.Nodes[i].Rect.W = pg.Nodes[i].Rect.W - 1200 + map[string]float64{"1200px": 1200, "1185px": 1185}[width]
			}
		}
		return pg
	}
	o := run(t, page("1200px"), page("1185px"))
	f := only(t, o)
	if !strings.HasPrefix(f.Title, "Width differs on the page") || f.Fix != nil {
		t.Errorf("%s", titles(o))
	}
}

func TestHiddenBackgroundIsNotACause(t *testing.T) {
	page := func(back, text string) *model.Page {
		return Page(E("header", "top", "background-color: "+back, E("div", "in", "background-color: rgb(20, 20, 20)", E("p", "", "color: "+text, T("Menu")))))
	}
	o := run(t, page("rgb(255, 255, 255)", "rgb(255, 255, 255)"), page("rgb(200, 0, 0)", "rgb(120, 120, 120)"))
	if f := only(t, o); !strings.HasPrefix(f.Title, "Text colour") {
		t.Errorf("%s", titles(o))
	}
}

func TestOutlineWithoutStyleIsNotACause(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(E("a", "b", "display: inline-block; outline-style: none; "+css, T("Go")))
	}
	o := run(t, page("outline-width: 3px; color: rgb(0, 0, 0)"), page("outline-width: 0px; color: rgb(0, 0, 200)"))
	if f := only(t, o); f.Cause.Property != "color" || len(f.Fix.Declarations) != 1 {
		t.Errorf("%s", titles(o))
	}
}

// The order of the map entries and the number of runs do not change a report.
func TestReproducible(t *testing.T) {
	page := func(x int) *model.Page {
		css := []string{"color: rgb(0, 0, 0)", "color: rgb(90, 90, 90); letter-spacing: 1px"}[x]
		var kids []*El
		for _, s := range []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon"} {
			kids = append(kids, E("div", "card", []string{"padding: 10px", "padding: 14px"}[x], E("h3", "", css, T(s)), p("Text of "+s)))
		}
		return Page(append(kids, E("div", "tail", "margin-top: 8px", p("End")))...)
	}
	ref, tgt := page(0), page(1)
	regions := Regions(ref, tgt)
	var first *Output
	for n := range 25 {
		m := match.Within(ref, tgt, match.Scope{Regions: regions})
		// New maps, filled in another order.
		for _, x := range []*map[int]int{&m.RefTo, &m.TgtTo} {
			var keys []int
			for k := range *x {
				keys = append(keys, k)
			}
			rand.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
			fresh := map[int]int{}
			for _, k := range keys {
				fresh[k] = (*x)[k]
			}
			*x = fresh
		}
		o := Run(Input{Ref: ref, Tgt: tgt, Match: m, Regions: regions})
		if first == nil {
			first = o
		} else if !reflect.DeepEqual(first, o) {
			t.Fatalf("run %d differs:%s\n---%s", n, titles(first), titles(o))
		}
	}
}

func TestMissingBlockThatIsMostlyBlank(t *testing.T) {
	more := E("section", "more", "padding: 120px 0px", E("h2", "", "", T("Visit us")))
	ref, tgt := Page(p("Before"), more), Page(p("Before"))
	for i := range ref.Nodes {
		if ref.Nodes[i].Text == "Visit us" {
			o := runWith(t, ref, tgt, []model.Region{region("r1", ref.Nodes[i].Rect)}, nil)
			if f := only(t, o); f.Category != model.CategoryMissing {
				t.Errorf("%s", titles(o))
			}
		}
	}
}

func TestAnotherIconInTheSamePlace(t *testing.T) {
	page := func(icon *El) *model.Page { return Page(E("div", "row", "display: flex", icon, p("Call us"))) }
	box := "width: 24px; height: 24px; background-color: "
	ref, tgt := page(E("i", "x", box+"rgb(0, 0, 0)")), page(E("span", "y", box+"rgb(200, 0, 0)", E("b", "z", "")))
	o := run(t, ref, tgt)
	if find(o, "Missing in the target") != nil && find(o, "Only in the target") != nil {
		t.Errorf("one picture is reported twice:%s", titles(o))
	}
}

func TestTransparentOutlineIsNotACause(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(E("a", "b", "display: inline-block; outline-style: solid; outline-color: rgba(0, 0, 0, 0); "+css, T("Go")))
	}
	o := run(t, page("outline-width: 2px; color: rgb(0, 0, 0)"), page("outline-width: 0px; color: rgb(0, 0, 200)"))
	if f := only(t, o); f.Cause.Property != "color" || len(f.Fix.Declarations) != 1 {
		t.Errorf("%s", titles(o))
	}
}

func TestPromote(t *testing.T) {
	fix := func(sel, prop, v string) model.Fix {
		return model.Fix{Selector: sel, CSS: sel + " { " + prop + ": " + v + "; }", Declarations: []model.Declaration{{Property: prop, Value: v, Previous: "0px"}}, Verification: &model.Verification{Status: "improved"}}
	}
	old := fix(".a", "row-gap", "8px")
	f := model.Finding{Title: "Vertical gap differs at 'Price' (4 places)", Category: model.CategoryLayout, Fix: &old,
		Cause:        model.Cause{Status: model.CauseProbable, Property: "row-gap", Declaration: "x", Evidence: []string{"old"}, Rules: []model.Rule{{Property: "row-gap"}, {Property: "margin-bottom"}}},
		Alternatives: []model.Fix{fix(".b", "top", "1px"), fix(".c", "margin-bottom", "8px")}}
	Promote(&f, 7) // nothing there
	Promote(&f, 1)
	c := f.Cause
	if f.Title != "Bottom margin differs at 'Price' (4 places)" || f.Category != model.CategorySpacing || f.Fix.Selector != ".c" || f.Fix.Verification != nil {
		t.Errorf("%q %s %+v", f.Title, f.Category, f.Fix)
	}
	if c.Property != "margin-bottom" || c.Selector != ".c" || c.Declaration != "" || !reflect.DeepEqual(c.Evidence, []string{"margin-bottom is 0px instead of 8px"}) || len(c.Rules) != 1 {
		t.Errorf("%+v", c)
	}
	if len(f.Alternatives) != 2 || f.Alternatives[0].Selector != ".a" || f.Alternatives[1].Selector != ".b" {
		t.Errorf("%+v", f.Alternatives)
	}
}

func TestRestyledElementLeavesUnrelatedGroups(t *testing.T) {
	page := func(more, weight, colour, size string) *model.Page {
		return Page(E("a", "more", "display: inline-block; "+more, T("See all")), E("p", "x", weight, T("Bold")), E("p", "y", colour, T("Red")), E("p", "z", size, T("Large")))
	}
	ref := page("font-weight: 400; color: rgb(0, 0, 0); letter-spacing: 0px; background-color: rgb(255, 255, 255)", "font-weight: 400", "color: rgb(0, 0, 0)", "letter-spacing: 0px")
	tgt := page("font-weight: 700; color: rgb(200, 0, 0); letter-spacing: 2px; background-color: rgb(250, 230, 230)", "font-weight: 700", "color: rgb(200, 0, 0)", "letter-spacing: 2px")
	o, n := run(t, ref, tgt), 0
	for _, f := range o.Findings {
		if f.Fix != nil && strings.Contains(f.Fix.Selector, ".more") {
			n++
		}
	}
	for _, f := range o.Findings {
		seen := map[string]bool{}
		for _, r := range f.Regions {
			if seen[r] {
				t.Errorf("%s has %s twice", f.Title, r)
			}
			seen[r] = true
		}
	}
	if n != 1 {
		t.Errorf("the link is in %d findings:%s", n, titles(o))
	}
}

func TestBorderDrawnOnTheParentIsNotACause(t *testing.T) {
	const line = "border-top-width: 1px; border-top-style: solid; border-top-color: rgb(0, 0, 0)"
	page := func(out, in, text string) *model.Page {
		return Page(E("div", "out", out, E("div", "in", in, E("p", "", "color: "+text, T("Map")))))
	}
	o := run(t, page(line, "", "rgb(0, 0, 0)"), page("", line, "rgb(0, 0, 200)"))
	if f := find(o, "Border"); f != nil || find(o, "Text colour") == nil {
		t.Errorf("%s", titles(o))
	}
}
