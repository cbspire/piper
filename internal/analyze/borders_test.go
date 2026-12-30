package analyze

import (
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/match"
	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

// Two kinds of cards lost borders of the same width and of other colours: one
// rule for all of them would paint half of them in the wrong colour.
func TestBordersOfOtherColoursAreOtherFixes(t *testing.T) {
	page := func(light, dark string) *model.Page {
		return Page(
			E("div", "light", "background-color: rgb(250, 250, 250); "+light, p("First card")), p("Between the cards"),
			E("div", "dark", "background-color: rgb(20, 20, 20); "+dark, p("Second card")), p("After the cards"))
	}
	none := "border: 0px none rgb(0, 0, 0); padding: 1px"
	o := run(t, page("border: 1px solid rgb(200, 200, 200)", "border: 1px solid rgb(90, 90, 90)"), page(none, none))
	found := map[string]bool{}
	for _, f := range o.Findings {
		if f.Fix == nil || !strings.Contains(f.Fix.CSS, "border-") {
			continue
		}
		for sel, colour := range map[string]string{"light": "#c8c8c8", "dark": "#5a5a5a"} {
			if strings.Contains(f.Fix.Selector, sel) {
				found[sel] = strings.Contains(f.Fix.CSS, colour)
			}
		}
	}
	if !found["light"] || !found["dark"] {
		t.Errorf("each kind of card needs its colour:%s", titles(o))
	}
}

// The line height makes the space, so nothing else can be made smaller: the
// text would need a negative padding, which is not valid.
func TestNoNegativePadding(t *testing.T) {
	page := Page(E("div", "box", "", p("Some words")))
	m := match.Within(page, page, match.Scope{Regions: []model.Region{{ID: "r1", Reference: &model.Rect{W: 900, H: 900}, Target: &model.Rect{W: 900, H: 900}}}})
	a := &analysis{Input: Input{Ref: page, Tgt: page, Match: m}}
	tried := 0
	for k, q := range m.Pairs {
		if page.Nodes[q.Tgt].Kind != model.KindText {
			continue
		}
		tried++
		i := a.solve(k, 6, nil, []contribution{{node: len(page.Nodes) + 1, prop: "line-height", v: 6}}, axis{}, "top")
		if i == nil || len(i.changes) != 0 || i.noFix == "" {
			t.Errorf("%+v", i)
		}
	}
	if tried == 0 {
		t.Fatal("no text")
	}
}
