package analyze

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// styles finds the elements that touch a region and paint differently because
// of their own computed style. The same change on several elements is one issue.
func (a *analysis) styles() {
	texts, boxes := newTally(), newTally()
	for i := range a.Match.Pairs {
		r, t := a.nodes(i)
		if !r.Visible || !t.Visible {
			continue
		}
		if hit, _ := a.touched([]model.Rect{r.Rect}, []model.Rect{t.Rect}); len(hit) == 0 && !a.halo(i) {
			continue
		}
		p := a.Match.Pairs[i]
		switch {
		case r.Kind == model.KindText && t.Kind == model.KindText:
			diffs := cssdiff.Compare(decorated(a.Ref, p.Ref), decorated(a.Tgt, p.Tgt))
			var keep []change
			for _, d := range diffs {
				if d.Visual {
					keep = append(keep, a.styleChange(d, r, t))
				}
			}
			if a.partial[i] {
				keep = a.wholeText(i, keep)
			}
			for _, c := range keep {
				texts.add(c, i)
				if !paintOnly[c.prop] {
					a.typed[i] = true
				}
			}
		case r.Kind == model.KindText || t.Kind == model.KindText:
		default:
			field := showsOwnText(r) && showsOwnText(t)
			for _, d := range cssdiff.Compare(r, t) {
				if !d.Visual {
					continue
				}
				if d.Category == cssdiff.Typography {
					if field && d.Property != "text-align" {
						texts.add(a.styleChange(d, r, t), i)
						if !paintOnly[d.Property] {
							a.typed[i] = true
						}
					}
					continue
				}
				if d.Category == cssdiff.Appearance && a.paintsHere(d.Property, p, r, t) {
					c := a.styleChange(d, r, t)
					if (c.prop == "fill" || c.prop == "stroke") && c.ref == normal(r.Style["color"]) && c.tgt == normal(t.Style["color"]) {
						// It is drawn in the colour of the text around it.
						c.prop = "color"
						texts.add(c, i)
						continue
					}
					boxes.add(c, i)
				}
			}
			a.wrapperBackground(i, boxes)
		}
	}
	for _, g := range texts.groups() {
		a.addStyle("text", g)
	}
	for _, g := range boxes.groups() {
		for _, same := range a.sameBorder(g) {
			a.addStyle("box", same)
		}
	}
	a.wrappers()
}

// wholeText keeps the changes that hold for every piece of a text that is cut
// differently on the two pages, and reports the others: they style a part.
func (a *analysis) wholeText(k int, changes []change) (keep []change) {
	up := a.rel[k].parent
	if up < 0 {
		return nil
	}
	uniform := func(p *model.Page, top int, prop string) bool {
		first, same := "", true
		for j := top + 1; j < len(p.Nodes) && inside(p, top, j); j++ {
			if n := &p.Nodes[j]; n.Kind == model.KindText && n.Visible && strings.TrimSpace(n.Text) != "" {
				v := normal(n.Style[prop])
				same = same && (first == "" || v == first)
				first = v
			}
		}
		return same
	}
	p, q := a.Match.Pairs[k], a.Match.Pairs[up]
	var part []change
	for _, c := range changes {
		if uniform(a.Ref, q.Ref, c.prop) && uniform(a.Tgt, q.Tgt, c.prop) {
			keep = append(keep, c)
		} else {
			c.fix = ""
			part = append(part, c)
		}
	}
	if len(part) > 0 {
		r, t := a.nodes(k)
		_, category := describe(part)
		i := &issue{
			kind: "part", category: category, title: "Part of the text has another style", where: "in", changes: part, ownerRef: -1, score: p.Score,
			places: []place{{q.Ref, q.Tgt}}, confidence: 0.75, signature: signature(a.Tgt, q.Tgt),
			summary: "The two pages do not emphasise the same part of the text.",
			noFix:   "The markup has to change: the part needs an element of its own, or lose the one it has.",
		}
		i.evidence = []string{fmt.Sprintf("%s in the reference corresponds to %s in the target", label(a.Ref, p.Ref), label(a.Tgt, p.Tgt))}
		i.regions, i.pixels = a.touched([]model.Rect{r.Rect}, []model.Rect{t.Rect})
		a.add(i)
	}
	return keep
}

// paintOnly properties do not change the size of a text.
var paintOnly = map[string]bool{
	"color": true, "text-shadow": true, "text-decoration-line": true, "text-decoration-color": true,
	"text-decoration-style": true, "text-decoration-thickness": true, "-webkit-text-fill-color": true,
}

func showsOwnText(n *model.Node) bool {
	switch n.Tag {
	case "input", "textarea", "select":
		return true
	}
	return n.Kind == model.KindPseudo && n.Text != ""
}

// decorated returns the text with the decoration that its ancestors draw on
// it, which is not inherited as a computed value.
func decorated(p *model.Page, i int) *model.Node {
	n := &p.Nodes[i]
	bare := func(m *model.Node) bool {
		l := m.Style["text-decoration-line"]
		return l == "" || l == "none"
	}
	if !bare(n) {
		return n
	}
	for q := element(p, i); q >= 0; q = p.Nodes[q].Parent {
		m := &p.Nodes[q]
		if !bare(m) {
			c := *n
			c.Style = maps.Clone(n.Style)
			for k, v := range m.Style {
				if strings.HasPrefix(k, "text-decoration-") {
					c.Style[k] = v
				}
			}
			return &c
		}
		if d := m.Style["display"]; strings.HasPrefix(d, "inline-") || m.Style["position"] == "absolute" || m.Style["position"] == "fixed" || (m.Style["float"] != "none" && m.Style["float"] != "") {
			break
		}
	}
	return n
}

func (a *analysis) styleChange(d model.StyleDiff, r, t *model.Node) change {
	c := change{prop: d.Property, ref: normal(d.Reference), tgt: normal(d.Target), visual: true}
	c.fix = c.ref
	switch {
	case strings.HasSuffix(c.prop, "-radius"):
		if x, ok := cssdiff.Px(c.ref); ok && x > cssdiff.Radius(r, c.prop)+0.5 {
			c.fix = "9999px" // a pill, whatever its height
		}
	case c.prop == "background-image" && strings.Contains(c.ref, "url("):
		c.fix = "" // the address belongs to the reference
	}
	return c
}

func grow(r model.Rect, d float64) model.Rect {
	return model.Rect{X: r.X - d, Y: r.Y - d, W: r.W + 2*d, H: r.H + 2*d}
}

const haloSize = 32 // how far shadows and outlines are looked for

// halo tells whether a region touches the shadow or the outline of a pair.
func (a *analysis) halo(i int) bool {
	r, t := a.nodes(i)
	outside := func(n *model.Node) bool {
		return cssdiff.Shadow(n.Style["box-shadow"]) != "none" || cssdiff.EdgeWidth(n, "outline") > 0
	}
	if !outside(r) && !outside(t) {
		return false
	}
	hit, _ := a.touched([]model.Rect{grow(r.Rect, haloSize)}, []model.Rect{grow(t.Rect, haloSize)})
	return len(hit) > 0
}

// paintsHere asks for changed pixels where the property paints: the edge for a
// border, the corners for a radius, a good part of the box for a background.
func (a *analysis) paintsHere(prop string, p match.Pair, r, t *model.Node) bool {
	rr, tr := r.Rect, t.Rect
	at := func(f func(model.Rect) []model.Rect) bool {
		hit, _ := a.touched(f(rr), f(tr))
		return len(hit) > 0
	}
	switch {
	case prop == "background-color":
		x, y := backdrop(a.Ref, p.Ref), backdrop(a.Tgt, p.Tgt)
		return !x.Equal(y) && a.covers(rr, tr) >= 0.2 && backgroundSeen(a.Ref, a.over[0], p.Ref) && backgroundSeen(a.Tgt, a.over[1], p.Tgt)
	case strings.HasPrefix(prop, "background-") || prop == "mask-image":
		rr, tr = imageBox(r), imageBox(t)
		return a.covers(rr, tr) > 0.02
	case strings.HasSuffix(prop, "-radius"):
		size := math.Max(4, math.Max(cssdiff.Radius(r, prop), cssdiff.Radius(t, prop)))
		return at(func(q model.Rect) []model.Rect {
			c := model.Rect{X: q.X, Y: q.Y, W: size, H: size}
			if strings.Contains(prop, "right") {
				c.X += q.W - size
			}
			if strings.Contains(prop, "bottom") {
				c.Y += q.H - size
			}
			return []model.Rect{c}
		})
	case strings.HasPrefix(prop, "border-"):
		side := strings.Split(prop, "-")[1]
		return at(func(q model.Rect) []model.Rect { return []model.Rect{edgeBand(q, side)} })
	case prop == "box-shadow" || strings.HasPrefix(prop, "outline-"):
		return a.aroundBox(r, t)
	case prop == "transform" && r.Image != "" && t.Image != "" && !sameImage(r, t) && turned(r.Style[prop], t.Style[prop]):
		return false // another drawing, turned to look the same
	case (prop == "fill" || prop == "stroke") && !sameImage(r, t) && ink(r) == ink(t):
		return false // drawn with a line on one page and with an area on the other
	case wholeElement[prop]:
		return a.covers(rr, tr) >= 0.2
	}
	return at(func(q model.Rect) []model.Rect { return []model.Rect{q} })
}

// wholeElement properties change all of an element or nothing.
var wholeElement = map[string]bool{
	"opacity": true, "mix-blend-mode": true, "filter": true, "backdrop-filter": true, "object-fit": true, "object-position": true, "clip-path": true,
}

func edgeBand(q model.Rect, side string) model.Rect {
	const d = 3
	switch side {
	case "top":
		q.H = d
	case "bottom":
		q.Y, q.H = q.Y+q.H-d, d
	case "left":
		q.W = d
	case "right":
		q.X, q.W = q.X+q.W-d, d
	}
	return q
}

// coverage is the share of a box that changed on one page.
func (a *analysis) coverage(side int, box model.Rect) float64 {
	var list []model.Rect
	for _, g := range a.Regions {
		if q := [2]*model.Rect{g.Reference, g.Target}[side]; q != nil {
			list = append(list, *q)
		}
	}
	return covered(box, list)
}

// covers is the coverage of a pair, on the side where it is larger.
func (a *analysis) covers(r, t model.Rect) float64 {
	return max(a.coverage(0, r), a.coverage(1, t))
}

// backdrop is the colour behind the content of an element, through translucent
// and transparent layers.
func backdrop(p *model.Page, i int) cssdiff.Color {
	out := cssdiff.Color{}
	for ; i >= 0; i = p.Nodes[i].Parent {
		if p.Nodes[i].Kind != model.KindElement {
			continue
		}
		if c, ok := cssdiff.ParseColor(p.Nodes[i].Style["background-color"]); ok {
			out = out.Over(c)
			if out.A > 0.996 {
				return out
			}
		}
	}
	return out.Over(cssdiff.Color{R: 255, G: 255, B: 255, A: 1})
}

// wrapperBackground handles a background that is on a wrapper without
// counterpart, between the element and its closest matched ancestor.
func (a *analysis) wrapperBackground(i int, boxes *tally) {
	p := a.Match.Pairs[i]
	r, t := a.nodes(i)
	up := a.rel[i].parent
	if up < 0 || r.Kind != model.KindElement || t.Kind != model.KindElement {
		return
	}
	own := func(n *model.Node) string { return normal(n.Style["background-color"]) }
	if own(r) != own(t) {
		return
	}
	x, y := backdrop(a.Ref, p.Ref), backdrop(a.Tgt, p.Tgt)
	q := a.Match.Pairs[up]
	if x.Equal(y) || !backdrop(a.Ref, q.Ref).Equal(backdrop(a.Tgt, q.Tgt)) || a.covers(r.Rect, t.Rect) < 0.2 ||
		!backgroundSeen(a.Ref, a.over[0], p.Ref) || !backgroundSeen(a.Tgt, a.over[1], p.Tgt) {
		return
	}
	boxes.add(change{prop: "background-color", ref: x.String(), tgt: y.String(), fix: x.String(), visual: true}, i)
}

// tally collects which pairs show each change.
type tally struct {
	order []change
	pairs map[string][]int
}

func newTally() *tally { return &tally{pairs: map[string][]int{}} }

func (c change) key() string { return c.prop + "|" + c.ref + "|" + c.tgt }

func (t *tally) add(c change, pair int) {
	k := c.key()
	if t.pairs[k] == nil {
		t.order = append(t.order, c)
	}
	if !slices.Contains(t.pairs[k], pair) {
		t.pairs[k] = append(t.pairs[k], pair)
	}
}

type styleGroup struct {
	changes []change
	pairs   []int
}

// groups puts together the changes that show on exactly the same elements.
func (t *tally) groups() []styleGroup {
	var out []styleGroup
	index := map[string]int{}
	for _, c := range t.order {
		k := fmt.Sprint(t.pairs[c.key()])
		n, ok := index[k]
		if !ok {
			n = len(out)
			index[k] = n
			out = append(out, styleGroup{pairs: t.pairs[c.key()]})
		}
		out[n].changes = append(out[n].changes, c)
	}
	return out
}

func (a *analysis) addStyle(kind string, g styleGroup) {
	i := &issue{kind: kind, where: "in", changes: g.changes, ownerRef: -1, confidence: 0.85}
	if kind == "box" {
		i.where = "on"
	}
	var refs, tgts []model.Rect
	score := 0.0
	seen := map[int]bool{}
	for _, k := range g.pairs {
		p := a.Match.Pairs[k]
		r, t := a.nodes(k)
		i.places = append(i.places, place{p.Ref, p.Tgt})
		if o := element(a.Tgt, p.Tgt); !seen[o] {
			seen[o] = true
			i.owners = append(i.owners, o)
		}
		score += p.Score / float64(len(g.pairs))
		rr, tr := r.Rect, t.Rect
		if kind == "text" && a.typed[k] {
			// The element around the text grows with it.
			if o := element(a.Ref, p.Ref); o >= 0 && len(a.refKid[o]) == 1 {
				rr = a.Ref.Nodes[o].Rect
			}
			if o := element(a.Tgt, p.Tgt); o >= 0 && len(a.tgtKid[o]) == 1 {
				tr = a.Tgt.Nodes[o].Rect
			}
			up := a.rel[k].parent
			i.vertical = i.vertical || math.Abs(a.rel[k].dh) >= eps || up >= 0 && math.Abs(a.rel[up].dh) >= eps
			for _, down := range [...]bool{false, true} {
				amount := a.rel[k].dw
				if down {
					if amount = a.rel[k].dh; up >= 0 && math.Abs(a.rel[up].dh) > math.Abs(amount) {
						amount = a.rel[up].dh
					}
				}
				n, x, y := a.cascade(i, k, down, amount)
				i.cascaded += n
				refs, tgts = append(refs, x...), append(tgts, y...)
			}
		}
		if slices.ContainsFunc(g.changes, func(c change) bool { return c.prop == "box-shadow" || strings.HasPrefix(c.prop, "outline") }) {
			rr, tr = grow(rr, haloSize), grow(tr, haloSize)
		}
		refs, tgts = append(refs, rr), append(tgts, tr)
	}
	i.ownerRef = element(a.Ref, i.places[0].ref)
	i.confidence *= 0.7 + 0.3*score
	i.regions, i.pixels = a.touched(refs, tgts)

	p := a.Match.Pairs[g.pairs[0]]
	if slices.ContainsFunc(g.changes, func(c change) bool {
		return c.prop == "border-top-width" || strings.HasSuffix(c.prop, "-width") && strings.HasPrefix(c.prop, "border-")
	}) {
		i.changes = append(i.changes, a.borderRest(p, g.changes)...)
	}
	a.dropDerived(i)
	if kind == "text" && len(g.changes) == 1 && g.changes[0].prop == "font-family" && math.Abs(a.rel[g.pairs[0]].dw) < 0.1 {
		i.confidence *= 0.6
		i.evidence = append(i.evidence, "the text has the same width with both fonts, so one of them may not be in use")
	}
	for _, c := range g.changes {
		x, ok1 := cssdiff.ParseColor(c.ref)
		y, ok2 := cssdiff.ParseColor(c.tgt)
		if ok1 && ok2 {
			i.contrast = max(i.contrast, x.Distance(y), 0.01)
		}
	}
	if kind == "text" {
		var from []place
		for _, q := range i.places {
			if a.Tgt.Nodes[q.tgt].Kind == model.KindText {
				from = append(from, q)
			}
		}
		if len(from) == len(i.places) {
			if top := a.inheritedFrom(from, g.changes); top >= 0 {
				i.owners, i.ownerRef = []int{top}, -1
				if k, ok := a.Match.TgtTo[top]; ok {
					i.ownerRef = a.Match.Pairs[k].Ref
				}
				i.evidence = append(i.evidence, fmt.Sprintf("the %d texts take the value from %s, and no text there has the right one", len(from), shortName(&a.Tgt.Nodes[top])))
			}
		}
	}
	i.title, i.category = describe(g.changes)
	a.add(i)
}

// sameBorder splits a group whose places need a border of another style or
// colour: the width alone is the same on all of them.
func (a *analysis) sameBorder(g styleGroup) []styleGroup {
	var out []styleGroup
	index := map[string]int{}
	for _, k := range g.pairs {
		rest := fmt.Sprint(a.borderRest(a.Match.Pairs[k], g.changes))
		n, ok := index[rest]
		if !ok {
			n = len(out)
			index[rest] = n
			out = append(out, styleGroup{changes: g.changes})
		}
		out[n].pairs = append(out[n].pairs, k)
	}
	return out
}

// borderRest adds style and colour for the sides that have no border yet.
func (a *analysis) borderRest(p match.Pair, changes []change) (out []change) {
	r, t := &a.Ref.Nodes[p.Ref], &a.Tgt.Nodes[p.Tgt]
	for _, c := range changes {
		side, ok := strings.CutSuffix(c.prop, "-width")
		if !ok || !strings.HasPrefix(c.prop, "border-") || cssdiff.EdgeWidth(t, side) > 0 {
			continue
		}
		for _, what := range [...]string{"-style", "-color"} {
			v := normal(r.Style[side+what])
			out = append(out, change{prop: side + what, ref: v, tgt: normal(t.Style[side+what]), fix: v})
		}
	}
	return out
}

// dropDerived leaves out of the fix what follows from another property: a
// line height or a letter spacing with the same ratio to the font size.
func (a *analysis) dropDerived(i *issue) {
	size := slices.IndexFunc(i.changes, func(c change) bool { return c.prop == "font-size" })
	if size < 0 {
		return
	}
	r, _ := cssdiff.Px(i.changes[size].ref)
	t, _ := cssdiff.Px(i.changes[size].tgt)
	if r <= 0 || t <= 0 {
		return
	}
	for k := range i.changes {
		c := &i.changes[k]
		if c.prop != "line-height" && c.prop != "letter-spacing" {
			continue
		}
		x, ok1 := cssdiff.Px(c.ref)
		y, ok2 := cssdiff.Px(c.tgt)
		if ok1 && ok2 && math.Abs(x/r-y/t) < 0.004 {
			if c.prop == "line-height" {
				// As a ratio it is right whether or not the site already uses one.
				c.fix = trimNumber(math.Round(x/r*1000) / 1000)
			} else {
				c.fix = trimNumber(math.Round(x/r*1000)/1000) + "em"
			}
		}
	}
}

func trimNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// wrappers reports boxes drawn by an element without counterpart around
// content that exists on both sides: a card with a border on one page only.
func (a *analysis) wrappers() {
	for side, list := range [...][]int{a.Match.OnlyRef, a.Match.OnlyTgt} {
		page, to := a.Ref, a.Match.RefTo
		if side == 1 {
			page, to = a.Tgt, a.Match.TgtTo
		}
		for _, w := range list {
			n := &page.Nodes[w]
			if n.Kind != model.KindElement {
				continue
			}
			inner := firstMatched(page, to, w)
			if inner < 0 {
				continue
			}
			q := a.Match.Pairs[inner]
			i := &issue{kind: "wrapper", where: "around", category: model.CategoryColor, confidence: 0.6, places: []place{{q.Ref, q.Tgt}}, ownerRef: -1}
			blank := model.Node{Kind: n.Kind, Tag: n.Tag, Rect: n.Rect, Style: map[string]string{}}
			for k := range n.Style {
				blank.Style[k] = ""
			}
			blank.Style["background-color"] = "transparent"
			for _, d := range cssdiff.Compare(&blank, n) {
				if d.Category != cssdiff.Appearance || !d.Visual || strings.HasSuffix(d.Property, "-radius") ||
					!(strings.HasPrefix(d.Property, "border-") || d.Property == "box-shadow" || d.Property == "background-color") {
					continue
				}
				if d.Property == "background-color" && !backgroundSeen(page, a.over[side], w) {
					continue
				}
				if d.Property == "background-color" && (a.hasIssue("background-color", q) || backdrop(a.Ref, q.Ref).Equal(backdrop(a.Tgt, q.Tgt))) {
					continue
				}
				none := "none"
				if d.Property == "background-color" {
					none = "transparent"
				} else if d.Property != "box-shadow" {
					none = "0px"
				}
				c := change{prop: d.Property, ref: none, tgt: normal(d.Target), fix: none, visual: true}
				if side == 0 {
					c.ref, c.tgt = c.tgt, c.ref
					c.fix = c.ref
				}
				i.changes = append(i.changes, c)
				if side == 0 && strings.HasSuffix(d.Property, "-width") {
					for _, what := range [...]string{"-style", "-color"} {
						p := strings.TrimSuffix(d.Property, "-width") + what
						i.changes = append(i.changes, change{prop: p, ref: normal(n.Style[p]), tgt: "none", fix: normal(n.Style[p])})
					}
				}
			}
			if len(i.changes) == 0 {
				continue
			}
			i.title, i.category = describe(i.changes)
			if side == 0 {
				i.owners, i.ownerRef = []int{element(a.Tgt, q.Tgt)}, w
				i.confidence = 0.45
				i.evidence = append(i.evidence, fmt.Sprintf("in the reference it is painted by the wrapper %s, which has no counterpart", shortName(n)))
				i.regions, i.pixels = a.touched([]model.Rect{n.Rect}, []model.Rect{a.Tgt.Nodes[q.Tgt].Rect})
			} else {
				i.owners = []int{w}
				i.evidence = append(i.evidence, fmt.Sprintf("in the target it is painted by the wrapper %s, which has no counterpart", shortName(n)))
				i.regions, i.pixels = a.touched([]model.Rect{a.Ref.Nodes[q.Ref].Rect}, []model.Rect{n.Rect})
			}
			i.signature = signature(page, w)
			a.add(i)
		}
	}
}

func (a *analysis) hasIssue(prop string, p match.Pair) bool {
	return slices.ContainsFunc(a.issues, func(i *issue) bool {
		return slices.ContainsFunc(i.changes, func(c change) bool { return c.prop == prop }) &&
			slices.Contains(i.places, place{p.Ref, p.Tgt})
	})
}

// firstMatched is the first pair below a node, -1 when there is none.
func firstMatched(p *model.Page, to map[int]int, i int) int {
	for j := i + 1; j < len(p.Nodes) && inside(p, i, j); j++ {
		if k, ok := to[j]; ok {
			return k
		}
	}
	return -1
}
