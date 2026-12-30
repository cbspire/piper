package match

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

func find(t *testing.T, p *model.Page, ok func(*model.Node) bool, nth int) int {
	t.Helper()
	for i := range p.Nodes {
		if ok(&p.Nodes[i]) {
			if nth == 0 {
				return i
			}
			nth--
		}
	}
	t.Fatal("node not found")
	return -1
}

func text(s string) func(*model.Node) bool { return func(n *model.Node) bool { return n.Text == s } }
func class(s string) func(*model.Node) bool {
	return func(n *model.Node) bool { return n.Attrs["class"] == s }
}

// everywhere is a region as large as the pages.
func everywhere(ref, tgt *model.Page) Scope {
	r, t := model.Rect{W: ref.Width, H: ref.Height}, model.Rect{W: tgt.Width, H: tgt.Height}
	return Scope{Regions: []model.Region{{ID: "r1", Reference: &r, Target: &t, ChangedPixels: 100}}}
}

func check(t *testing.T, r *Result, ref, tgt int) Pair {
	t.Helper()
	k, ok := r.RefTo[ref]
	if !ok {
		t.Fatalf("reference node %d is not matched", ref)
	}
	if r.Pairs[k].Tgt != tgt {
		t.Fatalf("reference node %d matched with %d, want %d", ref, r.Pairs[k].Tgt, tgt)
	}
	if r.TgtTo[tgt] != k {
		t.Fatal("the indexes disagree")
	}
	return r.Pairs[k]
}

func card(n int, tag, cls, css string) *El {
	return E(tag, cls, "background-color: rgb(250, 250, 250); padding: 16px; margin-bottom: 10px; "+css,
		E("h3", "", "", T(fmt.Sprintf("Model %d", n))),
		E("p", "", "", T("From today")),
		E("a", "more", "", T("Read more")))
}

func TestDifferentMarkup(t *testing.T) {
	ref := Page(E("section", "hero", "padding: 20px; background-color: rgb(240, 240, 240)", E("h1", "", "", T("Welcome")), E("button", "cta", "display: inline-block; padding: 10px; background-color: rgb(0, 0, 200)", T("Buy"))))
	tgt := Page(E("div", "x1", "", E("div", "x2", "padding: 20px; background-color: rgb(240, 240, 240)", E("div", "x3", "", E("h2", "", "", T("Welcome"))), E("div", "x4", "", E("a", "x5", "display: inline-block; padding: 10px; background-color: rgb(0, 0, 200)", E("span", "", "", T("Buy")))))))
	r := Within(ref, tgt, everywhere(ref, tgt))
	check(t, r, find(t, ref, text("Welcome"), 0), find(t, tgt, text("Welcome"), 0))
	check(t, r, find(t, ref, class("hero"), 0), find(t, tgt, class("x2"), 0))
	p := check(t, r, find(t, ref, class("cta"), 0), find(t, tgt, class("x5"), 0))
	if !slices.Contains(p.Reasons, ReasonRole) || p.Score < 0.8 {
		t.Errorf("button and link: %+v", p)
	}
	if len(r.OnlyRef)+len(r.OnlyTgt) > 0 {
		t.Errorf("unmatched: %v %v", r.OnlyRef, r.OnlyTgt)
	}
}

func TestRepeatedCards(t *testing.T) {
	var a, b []*El
	order := []int{}
	for i := range 40 {
		a = append(a, card(i, "div", "card", ""))
		order = append(order, i)
	}
	slices.Reverse(order[10:20]) // some moved
	order = slices.Delete(order, 30, 31)
	for _, i := range order {
		b = append(b, E("li", "", "", card(i, "article", "tile", "")))
	}
	ref, tgt := Page(E("div", "list", "", a...)), Page(E("ul", "list", "", b...))
	r := Within(ref, tgt, everywhere(ref, tgt))
	for at, i := range order {
		for _, s := range [...]string{"Read more", "From today"} {
			check(t, r, find(t, ref, text(s), i), find(t, tgt, text(s), at))
		}
		check(t, r, find(t, ref, class("card"), i), find(t, tgt, class("tile"), at))
	}
	missing := find(t, ref, text("Model 30"), 0)
	if !slices.Contains(r.OnlyRef, missing) || len(r.OnlyTgt) != 0 {
		t.Errorf("OnlyRef %v OnlyTgt %v", r.OnlyRef, r.OnlyTgt)
	}
}

func TestIdenticalItemsKeepOrder(t *testing.T) {
	item := func() *El { return E("div", "i", "padding: 8px", E("a", "", "", T("Read more"))) }
	var a, b []*El
	for range 30 {
		a, b = append(a, item()), append(b, E("div", "", "", item()))
	}
	ref, tgt := Page(a...), Page(append([]*El{E("h1", "", "margin-bottom: 90px", T("New"))}, b...)...)
	r := Within(ref, tgt, everywhere(ref, tgt))
	for i := range 30 {
		check(t, r, find(t, ref, text("Read more"), i), find(t, tgt, text("Read more"), i))
	}
}

func TestSplitText(t *testing.T) {
	ref := Page(E("p", "price", "", T("From 19.900 euro")), E("p", "", "", T("Other")))
	tgt := Page(E("p", "price", "", E("span", "", "", T("From ")), E("span", "", "", T("19.900 ")), E("span", "", "", T("euro"))), E("p", "", "", T("Other")))
	r := Within(ref, tgt, everywhere(ref, tgt))
	check(t, r, find(t, ref, class("price"), 0), find(t, tgt, class("price"), 0))
	p := check(t, r, find(t, ref, text("From 19.900 euro"), 0), find(t, tgt, text("19.900 "), 0))
	if p.Reasons[0] != ReasonTextPart || len(r.OnlyTgt)+len(r.OnlyRef) != 0 {
		t.Errorf("%+v, unmatched %v %v", p, r.OnlyRef, r.OnlyTgt)
	}
}

func TestChangedText(t *testing.T) {
	ref := Page(E("h1", "", "", T("Range")), E("p", "a", "", T("Consumption 5.4 l")), E("p", "", "", T("End")))
	tgt := Page(E("h1", "", "", T("Range")), E("p", "a", "", T("Totally other words")), E("p", "", "", T("End")))
	r := Within(ref, tgt, everywhere(ref, tgt))
	p := check(t, r, find(t, ref, text("Consumption 5.4 l"), 0), find(t, tgt, text("Totally other words"), 0))
	if p.Reasons[0] != ReasonTextChanged || p.Score > 0.75 || p.Score < 0.45 {
		t.Errorf("%+v", p)
	}
}

func TestImages(t *testing.T) {
	ref := Page(Img("https://a.test/uploads/car-front-800x600.jpg?v=1", 100, 80), Img("https://a.test/logo.svg", 50, 50))
	tgt := Page(Img("https://cdn.test/x/logo.3fa9c21b7e.svg", 50, 50), Img("https://cdn.test/_img?url=%2Fmedia%2Fcar-front@2x.webp&w=640", 100, 80))
	r := Within(ref, tgt, everywhere(ref, tgt))
	check(t, r, 2, 3)
	check(t, r, 3, 2)
}

func TestScopeIsLocal(t *testing.T) {
	ref, tgt := big(1000, ""), big(1000, "color: rgb(200, 0, 0)")
	at := ref.Nodes[find(t, ref, text("Title 100"), 0)].Rect
	r := Within(ref, tgt, Scope{Regions: []model.Region{{ID: "r1", Reference: &at, Target: &at, ChangedPixels: 9}}})
	check(t, r, find(t, ref, text("Title 100"), 0), find(t, tgt, text("Title 100"), 0))
	if len(r.Pairs) > 250 {
		t.Errorf("%d pairs for one region of %d nodes", len(r.Pairs), len(ref.Nodes))
	}
	if n := len(Within(ref, tgt, Scope{}).Pairs); n != 0 {
		t.Errorf("%d pairs without regions", n)
	}
	// Hit-testing alone is enough to bring an element in.
	hits := map[string][]int{"r1": {find(t, ref, text("Title 5"), 0)}}
	r = Within(ref, tgt, Scope{Regions: []model.Region{{ID: "r1"}}, RefHits: hits})
	check(t, r, find(t, ref, text("Title 5"), 0), find(t, tgt, text("Title 5"), 0))
}

func TestMovedFarAway(t *testing.T) {
	ref, tgt := big(1200, ""), big(1200, "")
	i, j := find(t, ref, text("Title 3"), 0), find(t, tgt, text("Title 90"), 0)
	ref.Nodes[i].Text, tgt.Nodes[j].Text = "Unique words", "Unique words"
	at := ref.Nodes[i].Rect
	r := Within(ref, tgt, Scope{Regions: []model.Region{{ID: "r1", Reference: &at, Target: &at, ChangedPixels: 9}}})
	check(t, r, i, j)
}

func TestInvisibleWrappersAreNotUnmatched(t *testing.T) {
	ref := Page(E("p", "", "", T("One")))
	tgt := Page(E("div", "", "", E("div", "", "", E("p", "", "", T("One")), E("div", "empty", "height: 10px"))))
	r := Within(ref, tgt, everywhere(ref, tgt))
	if len(r.OnlyTgt) != 0 {
		t.Errorf("unmatched %v", r.OnlyTgt)
	}
}

func TestDeterministicAndOneToOne(t *testing.T) {
	ref, tgt := big(1500, ""), big(1400, "font-size: 18px")
	first := Within(ref, tgt, everywhere(ref, tgt))
	for range 3 {
		if again := Within(ref, tgt, everywhere(ref, tgt)); !reflect.DeepEqual(first, again) {
			t.Fatal("two runs differ")
		}
	}
	if len(first.RefTo) != len(first.Pairs) || len(first.TgtTo) != len(first.Pairs) {
		t.Fatal("a node has two partners")
	}
	for _, p := range first.Pairs {
		if p.Score <= 0 || p.Score > 1 || len(p.Reasons) == 0 {
			t.Fatalf("%+v", p)
		}
	}
}

func TestTargetY(t *testing.T) {
	bands := []model.Band{{ReferenceY: 0, TargetY: 0, H: 100}, {ReferenceY: -1, TargetY: 100, H: 40}, {ReferenceY: 100, TargetY: 140, H: 100}}
	for _, c := range [][2]float64{{0, 0}, {50, 50}, {100, 140}, {150, 190}} {
		if y := TargetY(bands, c[0]); y != c[1] {
			t.Errorf("TargetY(%v) = %v", c[0], y)
		}
		if y := ReferenceY(bands, c[1]); y != c[0] {
			t.Errorf("ReferenceY(%v) = %v", c[1], y)
		}
	}
	if y := ReferenceY(bands, 120); y != 100 {
		t.Errorf("a row of the inserted strip maps to %v", y)
	}
}

// big makes a page of about n nodes: sections of cards, half of whose texts
// are repeated.
func big(n int, css string) *model.Page {
	var sections []*El
	id := 0
	for id*8+10 < n {
		var cards []*El
		for range 12 {
			cards = append(cards, E("div", "card", "flex-grow: 1; padding: 12px; background-color: rgb(250, 250, 250)",
				E("h3", "title", css, T(fmt.Sprintf("Title %d", id))),
				E("p", "", "", T("From today")),
				E("a", "more", "", T("Read more"))))
			id++
		}
		sections = append(sections, E("section", "s", "padding: 20px", E("div", "row", "display: flex; gap: 16px", cards...)))
	}
	return Page(sections...)
}

func benchmark(b *testing.B, nodes, regions int) {
	ref, tgt := big(nodes, ""), big(nodes, "color: rgb(200, 0, 0)")
	all := Regions(ref, tgt)
	s := Scope{}
	for i := range regions {
		r := all[i*len(all)/regions]
		r.ID = fmt.Sprint(i)
		s.Regions = append(s.Regions, r)
	}
	b.ReportMetric(float64(len(ref.Nodes)), "nodes")
	for b.Loop() {
		Within(ref, tgt, s)
	}
}

func BenchmarkWithin1kNodes10Regions(b *testing.B)  { benchmark(b, 1000, 10) }
func BenchmarkWithin5kNodes10Regions(b *testing.B)  { benchmark(b, 5000, 10) }
func BenchmarkWithin5kNodes100Regions(b *testing.B) { benchmark(b, 5000, 100) }
