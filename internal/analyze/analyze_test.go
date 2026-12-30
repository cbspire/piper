package analyze

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/match"
	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

func run(t testing.TB, ref, tgt *model.Page) *Output {
	t.Helper()
	return runWith(t, ref, tgt, Regions(ref, tgt), nil)
}

func runWith(t testing.TB, ref, tgt *model.Page, regions []model.Region, bands []model.Band) *Output {
	t.Helper()
	m := match.Within(ref, tgt, match.Scope{Regions: regions, Bands: bands})
	out := Run(Input{Ref: ref, Tgt: tgt, Match: m, Regions: regions, Bands: bands})
	covered := map[string]bool{}
	for i, f := range out.Findings {
		if f.ID != fmt.Sprintf("f%d", i+1) || f.Title == "" || f.Severity == "" || f.Cause.Summary == "" {
			t.Errorf("incomplete finding %+v", f)
		}
		if f.Cause.Status == model.CauseConfirmed {
			t.Errorf("%s is confirmed without a verification", f.Title)
		}
		if len(f.Regions) == 0 {
			t.Errorf("%s has no region", f.Title)
		}
		for _, r := range f.Regions {
			covered[r] = true
		}
	}
	for _, r := range regions {
		if !covered[r.ID] {
			t.Errorf("region %s %+v is in no finding", r.ID, r.Reference)
		}
	}
	return out
}

func titles(o *Output) string {
	var b strings.Builder
	for _, f := range o.Findings {
		fmt.Fprintf(&b, "\n%s [%s %s %.2f] cascaded %d, prop %s\n   %s", f.Title, f.Severity, f.Category, f.Cause.Confidence, f.Cascaded, f.Cause.Property, strings.Join(f.Cause.Evidence, "\n   "))
		if f.Fix != nil {
			fmt.Fprintf(&b, "\n   %s", strings.ReplaceAll(f.Fix.CSS, "\n", " "))
		}
	}
	return b.String()
}

// only expects exactly one finding.
func only(t *testing.T, o *Output) *model.Finding {
	t.Helper()
	if len(o.Findings) != 1 {
		t.Fatalf("%d findings, want 1:%s", len(o.Findings), titles(o))
	}
	return &o.Findings[0]
}

func fixes(t *testing.T, f *model.Finding, want ...string) {
	t.Helper()
	if f.Fix == nil {
		t.Fatalf("no fix for %q: %+v", f.Title, f.Cause)
	}
	var got []string
	for _, d := range f.Fix.Declarations {
		got = append(got, d.Property+": "+d.Value)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("declarations %q, want %q\n%+v", got, want, f.Cause)
	}
	for _, w := range want {
		if !strings.Contains(f.Fix.CSS, w+";") {
			t.Errorf("%q is not in the CSS %q", w, f.Fix.CSS)
		}
	}
}

func evidence(t *testing.T, f *model.Finding, want string) {
	t.Helper()
	if s := strings.Join(f.Cause.Evidence, "\n"); !strings.Contains(s, want) {
		t.Errorf("%q is not in the evidence:\n%s", want, s)
	}
}

func p(s string) *El { return E("p", "", "", T(s)) }

func TestIdenticalRenderingWithOtherMarkup(t *testing.T) {
	ref := Page(E("section", "hero", "padding: 20px; background-color: rgb(9, 9, 9)", E("h1", "", "color: rgb(255, 255, 255)", T("Hello")), E("button", "", "display: inline-block; padding: 8px; background-color: rgb(200, 0, 0)", T("Buy"))))
	tgt := Page(E("div", "a", "background-color: rgba(9, 9, 9, 1); color: rgb(255, 255, 255)", E("div", "b", "padding: 20px", E("div", "c", "", T("Hello")), E("a", "", "color: rgb(0, 0, 0); display: inline-block; padding: 8px; background-color: rgb(200, 0, 0)", T("Buy")))))
	if r := Regions(ref, tgt); len(r) != 0 {
		t.Fatalf("the test pages differ: %+v", r)
	}
	if o := run(t, ref, tgt); len(o.Findings)+len(o.Implementation)+len(o.Unmatched)+len(o.Wanted) != 0 {
		t.Fatalf("not empty: %+v", o)
	}
	// Even when some pixels differ there, the markup is not to blame.
	all := model.Rect{W: 1200, H: ref.Height}
	o := runWith(t, ref, tgt, []model.Region{{ID: "r1", Reference: &all, Target: &all, ChangedPixels: 50, MeanDelta: 0.2}}, nil)
	if f := only(t, o); f.Cause.Status != model.CauseUnexplained || f.Fix != nil || f.Category != model.CategoryUnknown {
		t.Fatalf("%+v", f)
	}
	kinds := map[string]int{}
	for _, n := range o.Implementation {
		kinds[n.Kind]++
	}
	if kinds["tag"] == 0 || kinds["ancestor-style"] == 0 || kinds["structure"] == 0 {
		t.Errorf("notes: %v", kinds)
	}
}

func TestTextColourOnSeveralPlaces(t *testing.T) {
	list := func(css string) *model.Page {
		return Page(E("ul", "facts", "", E("li", "fact", css, T("Consumption")), E("li", "fact", css, T("Power")), E("li", "fact", css, T("Range")), E("li", "fact", css, T("Weight"))), p("After"))
	}
	f := only(t, run(t, list("color: rgb(34, 34, 34)"), list("color: rgb(120, 120, 120)")))
	if f.Title != "Text colour differs in 'Consumption' (4 places)" || len(f.Occurrences) != 3 || f.Category != model.CategoryColor {
		t.Errorf("%s, %d occurrences, %s", f.Title, len(f.Occurrences), f.Category)
	}
	fixes(t, f, "color: #222222")
	if f.Fix.Selector != ".fact" {
		t.Errorf("selector %q", f.Fix.Selector)
	}
	if f.Cause.Status != model.CauseProbable || f.Cause.Confidence < 0.7 || f.Cause.Confidence > 0.9 {
		t.Errorf("%s %v", f.Cause.Status, f.Cause.Confidence)
	}
	evidence(t, f, "color is #787878 instead of #222222")
}

func TestInheritedColour(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(E("div", "box", css, p("One"), p("Two"), E("div", "", "", p("Three")), E("p", "", "color: rgb(1, 2, 3)", T("Other"))))
	}
	o := run(t, page("color: rgb(0, 0, 0)"), page("color: rgb(200, 0, 0)"))
	f := only(t, o)
	if f.Fix.Selector != ".box" || len(f.Occurrences) != 2 {
		t.Errorf("%q, %d occurrences", f.Fix.Selector, len(f.Occurrences))
	}
	if w := o.Wanted; len(w) != 1 || w[0].Tgt != 2 || w[0].Ref != 2 || w[0].Properties[0] != "color" {
		t.Errorf("wanted %+v", w)
	}
}

func TestSharedClassIsNotUsedWhenOthersAreRight(t *testing.T) {
	ref := Page(E("p", "t", "", T("One")), E("p", "t", "", T("Two")), E("p", "t", "", T("Three")))
	tgt := Page(E("p", "t", "color: rgb(200, 0, 0)", T("One")), E("p", "t", "", T("Two")), E("p", "t", "", T("Three")))
	f := only(t, run(t, ref, tgt))
	if strings.Contains(f.Fix.Selector, ".t") || f.Fix.Note != noteNarrow {
		t.Errorf("%q %q", f.Fix.Selector, f.Fix.Note)
	}
	AttachRules(f, nil, []model.Rule{{Selector: ".t", Property: "color", Value: "red", Active: true}})
	if f.Fix.Selector == ".t" {
		t.Error("the fix would break the elements that are right")
	}
}

func TestFontSizeAndLineHeightAreOneFinding(t *testing.T) {
	page := func(css string) *model.Page { return Page(E("h1", "t", css, T("Title")), p("One"), p("Two")) }
	f := only(t, run(t, page("font-size: 40px; line-height: 48px"), page("font-size: 30px; line-height: 36px")))
	if f.Category != model.CategoryTypography || !strings.HasPrefix(f.Title, "Typography differs in 'Title'") {
		t.Errorf("%s %s", f.Title, f.Category)
	}
	fixes(t, f, "font-size: 40px", "line-height: 1.2")
	if f.Cascaded != 2 {
		t.Errorf("cascaded %d", f.Cascaded)
	}
}

func TestPaddingMovesDescendants(t *testing.T) {
	page := func(pad string) *model.Page {
		kids := []*El{}
		for i := range 20 {
			kids = append(kids, p(fmt.Sprintf("Line %d", i)))
		}
		return Page(E("div", "panel", "padding-left: "+pad, kids...))
	}
	f := only(t, run(t, page("16px"), page("24px")))
	fixes(t, f, "padding-left: 16px")
	evidence(t, f, "padding-left is 24px instead of 16px")
	evidence(t, f, "20 descendants move by +8px horizontally")
	if f.Cascaded != 20 || f.Category != model.CategorySpacing || f.Title != "Left padding differs on the block of 'Line 0'" || f.Fix.Selector != ".panel" {
		t.Errorf("%s: cascaded %d, %s", f.Title, f.Cascaded, f.Category)
	}
}

func TestMarginMovesWhatFollows(t *testing.T) {
	page := func(m string) *model.Page {
		return Page(E("h2", "head", "margin-bottom: "+m, T("Head")), p("One"), p("Two"), E("div", "", "", p("Three")))
	}
	f := only(t, run(t, page("16px"), page("40px")))
	fixes(t, f, "margin-bottom: 16px")
	if f.Cascaded != 4 {
		t.Errorf("cascaded %d", f.Cascaded)
	}
}

func TestBandJump(t *testing.T) {
	page := func(m string) *model.Page {
		return Page(E("h2", "head", "margin-bottom: "+m, T("Head")), p("One"), p("Two"))
	}
	ref, tgt := page("16px"), page("40px")
	strip := model.Rect{Y: 40, W: 1200, H: 24}
	bands := []model.Band{{ReferenceY: 0, TargetY: 0, H: 40}, {ReferenceY: -1, TargetY: 40, H: 24}, {ReferenceY: 40, TargetY: 64, H: 48}}
	f := only(t, runWith(t, ref, tgt, []model.Region{{ID: "r1", Target: &strip, ChangedPixels: 24}}, bands))
	fixes(t, f, "margin-bottom: 16px")
	if f.Cascaded != 2 {
		t.Errorf("cascaded %d", f.Cascaded)
	}
}

func TestBandJumpFromHeight(t *testing.T) {
	page := func(h string) *model.Page {
		return Page(E("div", "hero", "background-color: rgb(9, 9, 9); min-height: "+h, E("h1", "", "", T("Hi"))), p("One"), p("Two"))
	}
	ref, tgt := page("300px"), page("400px")
	strip := model.Rect{Y: 250, W: 1200, H: 100}
	bands := []model.Band{{ReferenceY: 0, TargetY: 0, H: 250}, {ReferenceY: -1, TargetY: 250, H: 100}, {ReferenceY: 250, TargetY: 350, H: 98}}
	f := only(t, runWith(t, ref, tgt, []model.Region{{ID: "r1", Target: &strip, ChangedPixels: 100}}, bands))
	fixes(t, f, "min-height: 300px")
	if f.Cascaded != 2 || f.Category != model.CategoryLayout {
		t.Errorf("cascaded %d, %s", f.Cascaded, f.Category)
	}
}

func cards(css string, n int) *El {
	var kids []*El
	for i := range n {
		kids = append(kids, E("div", "card", "padding: 10px; flex-grow: 1; background-color: rgb(240, 240, 240)", p(fmt.Sprintf("Card %d", i)), p("Read more")))
	}
	return E("div", "row", "display: flex; "+css, kids...)
}

func TestGap(t *testing.T) {
	f := only(t, run(t, Page(cards("gap: 16px", 4)), Page(cards("gap: 28px", 4))))
	fixes(t, f, "column-gap: 16px")
	if f.Cause.Selector == "" || !strings.Contains(f.Title, "the block of 'Card 0'") || f.Fix.Selector != ".row" {
		t.Errorf("%s on %q", f.Title, f.Cause.Selector)
	}
}

func TestJustify(t *testing.T) {
	page := func(j string) *model.Page {
		return Page(E("div", "bar", "display: flex; justify-content: "+j, E("span", "", "", T("Aaa")), E("span", "", "", T("Bbb"))))
	}
	for _, c := range [][2]string{{"space-between", "flex-start"}, {"center", "flex-start"}, {"flex-end", "center"}} {
		f := only(t, run(t, page(c[0]), page(c[1])))
		fixes(t, f, "justify-content: "+c[0])
	}
}

func TestTextAlign(t *testing.T) {
	page := func(j string) *model.Page { return Page(E("div", "bar", "text-align: "+j, p("Centred words"))) }
	f := only(t, run(t, page("center"), page("start")))
	fixes(t, f, "text-align: center")
}

func TestCentredContentFollowsTheWidth(t *testing.T) {
	page := func(w string) *model.Page {
		return Page(E("div", "wrap", "max-width: "+w+"; margin-left: auto; margin-right: auto", p("One"), p("Two")))
	}
	f := only(t, run(t, page("1000px"), page("900px")))
	fixes(t, f, "max-width: 1000px")
}

func TestLetterSpacingPushesSiblings(t *testing.T) {
	page := func(s string) *model.Page {
		return Page(E("nav", "", "display: flex; gap: 10px", E("a", "x", "letter-spacing: "+s, T("First item")), E("a", "", "", T("Second")), E("a", "", "", T("Third"))))
	}
	f := only(t, run(t, page("normal"), page("2px")))
	fixes(t, f, "letter-spacing: normal")
	if f.Cascaded != 2 || !strings.Contains(f.Title, "'First item'") {
		t.Errorf("%s, cascaded %d", f.Title, f.Cascaded)
	}
}

func TestWrapperOnOneSide(t *testing.T) {
	ref := Page(E("section", "", "padding-left: 40px", p("One"), p("Two")))
	tgt := Page(E("div", "outer", "padding-left: 20px", E("div", "inner", "padding-left: 32px", p("One"), p("Two"))))
	f := only(t, run(t, ref, tgt))
	fixes(t, f, "padding-left: 20px")
	evidence(t, f, "52px of space")
	if f.Cause.Confidence > 0.7 {
		t.Errorf("confidence %v", f.Cause.Confidence)
	}
}

func TestBoxStyles(t *testing.T) {
	page := func(css string) *model.Page {
		return Page(E("div", "box", "padding: 20px; "+css, p("Text")), p("After"))
	}
	base := "background-color: rgb(250, 250, 250); border: 1px solid rgb(200, 200, 200); radius: 8px"
	for name, c := range map[string]struct {
		css  string
		want []string
	}{
		"background": {strings.Replace(base, "250, 250, 250", "220, 230, 250", 1), []string{"background-color: #fafafa"}},
		"border":     {strings.Replace(base, "200, 200, 200", "0, 0, 0", 1), []string{"border-color: #c8c8c8"}},
		"radius":     {strings.Replace(base, "8px", "0px", 1), []string{"border-radius: 8px"}},
		"shadow":     {base + "; box-shadow: rgba(0, 0, 0, 0.5) 0px 2px 4px 0px", []string{"box-shadow: none"}},
	} {
		t.Run(name, func(t *testing.T) { fixes(t, only(t, run(t, page(base), page(c.css))), c.want...) })
	}
	t.Run("missing border", func(t *testing.T) {
		ref, tgt := page("background-color: rgb(250, 250, 250); border: 1px solid rgb(200, 200, 200)"), page("background-color: rgb(250, 250, 250); border: 0px none rgb(0, 0, 0); padding: 21px")
		o := run(t, ref, tgt)
		found := false
		for _, f := range o.Findings {
			if strings.HasPrefix(f.Title, "Border differs") {
				found = true
				fixes(t, &f, "border-width: 1px", "border-style: solid", "border-color: #c8c8c8")
			}
		}
		if !found {
			t.Error(titles(o))
		}
	})
}

func TestContentMissingAndExtra(t *testing.T) {
	ref := Page(p("Same"), p("Price from 100"), p("Middle"), E("div", "promo", "padding: 10px; background-color: rgb(255, 200, 0)", p("Only here")), p("End"))
	tgt := Page(p("Same"), p("Price from 200"), p("Middle"), p("End"), E("div", "", "margin-top: 30px", Img("https://a.test/new.png", 90, 60)))
	o := run(t, ref, tgt)
	seen := map[model.Category]int{}
	for _, f := range o.Findings {
		seen[f.Category]++
		if f.Fix != nil {
			t.Errorf("a fix for %s: %s", f.Title, f.Fix.CSS)
		}
	}
	if seen[model.CategoryContent] != 1 || seen[model.CategoryMissing] != 1 || seen[model.CategoryExtra] != 1 {
		t.Errorf("%v%s", seen, titles(o))
	}
	if len(o.Unmatched) == 0 {
		t.Error("nothing in Unmatched")
	}
}

func TestHiddenInTarget(t *testing.T) {
	hidden := E("div", "note", "display: none", p("Important note"))
	hidden.Hidden = true
	ref, tgt := Page(p("One"), E("div", "note", "", p("Important note"))), Page(p("One"), hidden)
	for i := range tgt.Nodes {
		if !tgt.Nodes[i].Visible {
			tgt.Nodes[i].Rect = model.Rect{}
		}
	}
	f := only(t, run(t, ref, tgt))
	fixes(t, f, "display: block")
	if f.Category != model.CategoryMissing {
		t.Error(f.Category)
	}
}

func TestOrderAndDirection(t *testing.T) {
	page := func(css string) *model.Page { return Page(cards("gap: 16px; "+css, 3)) }
	f := only(t, run(t, page(""), page("flex-direction: column")))
	fixes(t, f, "flex-direction: row")

	ref := Page(E("div", "l", "", E("div", "", "", p("One")), E("div", "", "", p("Two")), E("div", "", "", p("Three"))))
	tgt := Page(E("div", "l", "", E("div", "", "", p("Three")), E("div", "", "", p("One")), E("div", "", "", p("Two"))))
	f = only(t, run(t, ref, tgt))
	if !strings.HasPrefix(f.Title, "Order of the items differs") || f.Fix != nil {
		t.Errorf("%s %+v", f.Title, f.Fix)
	}
}

func TestRecurringSpacing(t *testing.T) {
	page := func(pad string) *model.Page {
		var kids []*El
		for i := range 5 {
			kids = append(kids, E("div", "item", "padding-left: "+pad+"; background-color: rgb(230, 230, 230)", p(fmt.Sprintf("Item %d", i))))
		}
		return Page(kids...)
	}
	f := only(t, run(t, page("10px"), page("18px")))
	if !strings.HasSuffix(f.Title, "(5 places)") || f.Fix.Selector != ".item" {
		t.Errorf("%s %s", f.Title, f.Fix.Selector)
	}
}

func TestPositioned(t *testing.T) {
	page := func(l string) *model.Page {
		return Page(E("div", "box", "height: 100px; position: relative", E("div", "badge", "position: absolute; top: 10px; right: 500px; background-color: rgb(200, 0, 0); left: "+l, p("New"))))
	}
	ref, tgt := page("10px"), page("30px")
	tgt.Nodes[3].Style["right"] = "480px"
	fixes(t, only(t, run(t, ref, tgt)), "left: 10px")
}

func TestUnknownRegionsAreGrouped(t *testing.T) {
	page := func() *model.Page { return Page(Img("https://a.test/photo.jpg", 600, 400)) }
	at := func(id string, x, y float64) model.Region {
		r := model.Rect{X: x, Y: y, W: 20, H: 20}
		return model.Region{ID: id, Reference: &r, Target: &r, ChangedPixels: 200, MeanDelta: 0.3}
	}
	f := only(t, runWith(t, page(), page(), []model.Region{at("r1", 10, 10), at("r2", 60, 20), at("r3", 400, 300)}, nil))
	evidence(t, f, "both pages use photo.jpg")
	evidence(t, f, "600 changed pixels in 3 regions")
	if strings.Contains(f.Title, "places") {
		t.Error(f.Title)
	}
}

func TestPartOfAText(t *testing.T) {
	ref := Page(E("p", "price", "", T("From "), E("b", "", "font-weight: 700", T("20 000"))))
	tgt := Page(E("p", "price", "", T("From 20 000")))
	f := only(t, run(t, ref, tgt))
	if !strings.HasPrefix(f.Title, "Part of the text") || f.Fix != nil {
		t.Errorf("%s %+v", f.Title, f.Fix)
	}
	// A colour that all the pieces share is a difference of the whole text.
	ref = Page(E("p", "price", "color: rgb(200, 0, 0)", T("From "), E("b", "", "", T("20 000"))))
	fixes(t, only(t, run(t, ref, tgt)), "color: #c80000")
}

func TestLinksOfTwoKinds(t *testing.T) {
	// A flex item is a block, a link in a list item is not: its box is that of
	// the glyphs. Only the gap differs.
	link := func(css, s string) *El { return E("a", "", css, T(s)) }
	bar := "display: flex; justify-content: space-between; padding: 10px; background-color: rgb(250, 250, 250)"
	ref := Page(E("header", "", bar, p("Logo"), E("nav", "", "display: flex; gap: 20px", link("display: block", "Aaaa"), link("display: block", "Bbbb"))))
	tgt := Page(E("div", "x", "", E("div", "y", bar, p("Logo"), E("ul", "z", "display: flex; gap: 30px", E("li", "", "", link("", "Aaaa")), E("li", "", "", link("", "Bbbb"))))))
	for i := range tgt.Nodes {
		if n := &tgt.Nodes[i]; n.Tag == "a" {
			n.Rect.Y, n.Rect.H = n.Rect.Y+3, 18
		}
	}
	f := only(t, run(t, ref, tgt))
	fixes(t, f, "column-gap: 20px")
	if f.Fix.Selector != ".z" {
		t.Error(f.Title)
	}
}

func TestImageSize(t *testing.T) {
	page := func(w, h float64) *model.Page {
		return Page(E("div", "", "display: flex; gap: 10px", Img("https://a.test/x.png", w, h), p("Beside")), p("Below"))
	}
	f := only(t, run(t, page(300, 160), page(260, 139)))
	fixes(t, f, "width: 300px", "height: 160px")
	if f.Cascaded < 2 {
		t.Errorf("cascaded %d", f.Cascaded)
	}
}

func TestRelativeOffset(t *testing.T) {
	page := func(css string) *model.Page { return Page(p("One"), E("div", "b", css, p("Moved")), p("Two")) }
	ref, tgt := page("position: relative"), page("position: relative; top: 5px")
	for i := range tgt.Nodes {
		if n := &tgt.Nodes[i]; n.Attrs["class"] == "b" || n.Text == "Moved" || tgt.Nodes[max(n.Parent, 0)].Attrs["class"] == "b" {
			n.Rect.Y += 5
		}
	}
	fixes(t, only(t, run(t, ref, tgt)), "top: 0px")
}

func TestSecretsAreNotInTheReport(t *testing.T) {
	form := func(c string) *model.Page {
		return Page(E("form", "", "", E("p", "", "color: "+c, T("Sign in"),
			E("input", "", "display: inline-block; width: 100px").With("type", "password").With("value", "hunter2"),
			E("input", "", "display: inline-block; width: 100px").With("name", "csrf_token").With("value", "s3cr3t"),
			E("a", "", "", T("Go")).With("href", "/x?token=abcdef").With("data-nonce", "n0nce"))))
	}
	o := run(t, form("rgb(0, 0, 0)"), form("rgb(200, 0, 0)"))
	if s := fmt.Sprintf("%+v %+v", o.Findings[0].Reference, o.Findings[0].Target); strings.Contains(s, "hunter2") || strings.Contains(s, "s3cr3t") || strings.Contains(s, "abcdef") || strings.Contains(s, "n0nce") || !strings.Contains(s, "Sign in") {
		t.Error(s)
	}
}

func TestDeterministic(t *testing.T) {
	ref, tgt := Page(cards("gap: 16px", 6), p("x")), Page(cards("gap: 20px; color: rgb(9, 90, 9)", 6), p("y"))
	first := run(t, ref, tgt)
	for range 5 {
		if !reflect.DeepEqual(first, run(t, ref, tgt)) {
			t.Fatal("two runs differ")
		}
	}
}

func benchmark(b *testing.B, nodes, regions int) {
	page := func(css string) *model.Page {
		var rows []*El
		for i := 0; i*37 < nodes; i++ {
			rows = append(rows, cards("gap: 16px; margin-bottom: 10px; "+css, 6))
		}
		return Page(rows...)
	}
	ref, tgt := page(""), page("color: rgb(200, 0, 0)")
	all := Regions(ref, tgt)
	var some []model.Region
	for i := range regions {
		some = append(some, all[i*len(all)/regions])
	}
	m := match.Within(ref, tgt, match.Scope{Regions: some})
	b.ReportMetric(float64(len(ref.Nodes)), "nodes")
	for b.Loop() {
		Run(Input{Ref: ref, Tgt: tgt, Match: m, Regions: some})
	}
}

func BenchmarkRun1kNodes10Regions(b *testing.B)  { benchmark(b, 1000, 10) }
func BenchmarkRun5kNodes10Regions(b *testing.B)  { benchmark(b, 5000, 10) }
func BenchmarkRun5kNodes100Regions(b *testing.B) { benchmark(b, 5000, 100) }
