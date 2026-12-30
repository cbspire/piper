package analyze

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// Differences under eps come from sub-pixel layout.
const eps = 0.75

// geometry looks for what displaces or resizes elements. Each matched element
// is compared with its closest matched ancestor and the sibling before it, so
// a displacement is found once, where it starts.
func (a *analysis) geometry() {
	for k := range a.Match.Pairs {
		a.nudged(k)
	}
	for p := range a.Match.Pairs {
		if a.rel[p].parent < 0 && len(a.kids[p]) == 0 {
			continue
		}
		if a.arranged(p) {
			continue
		}
		a.tracks(p)
		for _, k := range a.kids[p] {
			if a.outOfFlow(k) {
				a.positioned(k)
				continue
			}
			a.along(p, k, horizontal)
			a.along(p, k, vertical)
		}
		if a.rel[p].parent >= 0 && !a.outOfFlow(p) {
			a.sized(p)
		}
	}
}

// nudged handles elements moved without moving anything else: relative offsets
// and transforms. Their displacement says nothing about the space around them.
func (a *analysis) nudged(k int) {
	r, t := a.nodes(k)
	if r.Kind != model.KindElement || t.Kind != model.KindElement || a.outOfFlow(k) {
		return
	}
	if (r.Style["transform"] != t.Style["transform"] || r.Style["translate"] != t.Style["translate"]) &&
		len(cssdiff.Compare(withOnly(r, "transform", "translate"), withOnly(t, "transform", "translate"))) > 0 {
		a.shifted[k] = true // reported with the styles
	}
	offset := func(n *model.Node, x axis) float64 {
		if n.Style["position"] != "relative" {
			return 0
		}
		if v, ok := cssdiff.Px(n.Style[x.start]); ok {
			return v
		}
		v, _ := cssdiff.Px(n.Style[x.end])
		return -v
	}
	var changes []change
	for _, x := range [...]axis{horizontal, vertical} {
		u, v := offset(r, x), offset(t, x)
		if math.Abs(u-v) >= eps {
			changes = append(changes, change{prop: x.start, ref: px(u), tgt: px(v), fix: px(u), visual: true})
		}
	}
	if len(changes) > 0 {
		a.shifted[k] = true
		if t.Style["position"] != "relative" {
			changes = append(changes, change{prop: "position", ref: r.Style["position"], tgt: t.Style["position"], fix: r.Style["position"]})
		}
		a.addAlignment(place{a.Match.Pairs[k].Ref, a.Match.Pairs[k].Tgt}, []int{k}, changes, 0.88, nil)
	}
}

// withOnly is a node with some of its properties.
func withOnly(n *model.Node, props ...string) *model.Node {
	c := model.Node{Kind: n.Kind, Tag: n.Tag, Rect: model.Rect{}, Style: map[string]string{}}
	for _, p := range props {
		if v, ok := n.Style[p]; ok {
			c.Style[p] = v
		}
	}
	return &c
}

// axis abstracts over the two directions.
type axis struct {
	start, end string // physical sides
	size, gap  string
	pos, dim   func(model.Rect) float64
	vertical   bool
}

var (
	horizontal = axis{"left", "right", "width", "column-gap", func(r model.Rect) float64 { return r.X }, func(r model.Rect) float64 { return r.W }, false}
	vertical   = axis{"top", "bottom", "height", "row-gap", func(r model.Rect) float64 { return r.Y }, func(r model.Rect) float64 { return r.H }, true}
)

func (x axis) far(r model.Rect) float64 { return x.pos(r) + x.dim(r) }

func (x axis) delta(r relation) (pos, dim float64) {
	if x.vertical {
		return r.dy, r.dh
	}
	return r.dx, r.dw
}

func (a *analysis) outOfFlow(k int) bool {
	r, t := a.nodes(k)
	out := func(n *model.Node) bool {
		return n.Kind != model.KindText && (n.Style["position"] == "absolute" || n.Style["position"] == "fixed")
	}
	return out(r) || out(t)
}

func overlap(a0, a1, b0, b1 float64) float64 { return min(a1, b1) - max(a0, b0) }

// sameRow tells whether two boxes share the other axis: side by side for the
// horizontal one, stacked for the vertical one.
func sameRow(x axis, p, q model.Rect) bool {
	if x.vertical {
		return overlap(p.X, p.X+p.W, q.X, q.X+q.W) > 0
	}
	return overlap(p.Y, p.Y+p.H, q.Y, q.Y+q.H) > 0.5*min(p.H, q.H)
}

// before is the sibling right before a pair along an axis, in the reference
// and still before it in the target.
func (a *analysis) before(p, k int, x axis) int {
	r, t := a.nodes(k)
	best, at := -1, math.Inf(-1)
	for _, s := range a.kids[p] {
		if s == k || a.outOfFlow(s) || a.shifted[s] || a.partial[s] {
			continue
		}
		sr, st := a.nodes(s)
		if e := x.far(sr.Rect); e <= x.pos(r.Rect)+1 && x.far(st.Rect) <= x.pos(t.Rect)+1 && e > at && sameRow(x, sr.Rect, r.Rect) {
			best, at = s, e
		}
	}
	return best
}

// contribution is a part of the space between two edges.
type contribution struct {
	node int
	prop string
	v    float64
}

func sum(c []contribution) float64 {
	s := 0.0
	for _, x := range c {
		s += x.v
	}
	return s
}

func inlineBox(n *model.Node) bool {
	return n.Kind != model.KindElement || (n.Style["display"] == "inline" && n.Tag != "img" && n.Tag != "svg" && n.Tag != "input")
}

func length(n *model.Node, prop string) float64 {
	if w, ok := strings.CutSuffix(prop, "-width"); ok && strings.HasPrefix(prop, "border-") {
		return cssdiff.EdgeWidth(n, w)
	}
	v, _ := cssdiff.Px(n.Style[prop])
	return v
}

// outward lists what separates the edge of a node from the inner edge of an
// ancestor: its margin, then margin, border and padding of the elements in
// between, then padding and border of the ancestor.
func outward(p *model.Page, i, top int, side string) []contribution {
	var out []contribution
	add := func(n int, prop string) {
		if v := length(&p.Nodes[n], prop); v != 0 {
			out = append(out, contribution{n, prop, v})
		}
	}
	upright := side == "top" || side == "bottom"
	n := &p.Nodes[i]
	if upright && inlineBox(n) && !inlineBox(&p.Nodes[top]) {
		// The box of a text or of an inline element is centred in its line.
		h := n.Rect.H - length(n, "padding-top") - length(n, "padding-bottom")
		if n.Kind == model.KindText && len(n.LineRects) > 0 {
			h = n.LineRects[0].H
		}
		if lh, ok := cssdiff.LineHeight(n); ok && math.Abs(lh-h) > 0.1 && (n.Kind == model.KindText || h < 1.5*lh) {
			out = append(out, contribution{element(p, i), "line-height", (lh - h) / 2})
		}
	}
	if n.Kind != model.KindText && !upright {
		add(i, "margin-"+side)
	} else if n.Kind == model.KindText {
		// A text has no margin.
	} else if !upright || !inlineBox(n) {
		add(i, "margin-"+side)
	}
	for q := n.Parent; q >= 0; q = p.Nodes[q].Parent {
		if q == top || !upright || !inlineBox(&p.Nodes[q]) {
			add(q, "padding-"+side)
			add(q, "border-"+side+"-width")
		}
		if q == top {
			break
		}
		if !upright || !inlineBox(&p.Nodes[q]) {
			add(q, "margin-"+side)
		}
	}
	return out
}

// between lists what separates two siblings: everything from the first one out
// to their common ancestor, its gap, and in again to the second one. In normal
// flow only the larger of two adjacent margins counts.
func between(p *model.Page, first, second int, x axis) []contribution {
	top := first
	for top >= 0 && !inside(p, top, second) {
		top = p.Nodes[top].Parent
	}
	if top < 0 {
		return nil
	}
	n := &p.Nodes[top]
	trim := func(c []contribution) []contribution {
		return slices.DeleteFunc(c, func(c contribution) bool { return c.node == top })
	}
	one, two := trim(outward(p, first, top, x.end)), trim(outward(p, second, top, x.start))
	d := n.Style["display"]
	if strings.HasSuffix(d, "flex") || strings.HasSuffix(d, "grid") {
		if v, ok := cssdiff.Px(n.Style[x.gap]); ok && v != 0 {
			one = append([]contribution{{top, x.gap, v}}, one...)
		}
		return append(one, two...)
	}
	if !x.vertical {
		return append(one, two...)
	}
	largest := func(c []contribution) (best int) {
		best = -1
		for i, m := range c {
			if strings.HasPrefix(m.prop, "margin-") && (best < 0 || m.v > c[best].v) {
				best = i
			}
		}
		return best
	}
	i, j := largest(one), largest(two)
	if i >= 0 && j >= 0 && one[i].v > 0 && two[j].v > 0 {
		if one[i].v >= two[j].v {
			two = slices.Delete(two, j, j+1)
		} else {
			one = slices.Delete(one, i, i+1)
		}
	}
	return append(one, two...)
}

// along explains the distance between an element and what is before it on an
// axis: the previous sibling, or the edge of the ancestor.
func (a *analysis) along(p, k int, x axis) {
	if a.shifted[k] || a.partial[k] || a.typed[k] && x.vertical {
		return
	}
	r, t := a.nodes(k)
	if r.Kind == model.KindText && t.Kind == model.KindText && (len(r.LineRects) > 1 || len(t.LineRects) > 1) && !x.vertical {
		return // the box of a wrapped text depends on its words
	}
	pr, pt := a.nodes(p)
	pos, dim := x.delta(a.rel[k])
	_, pdim := x.delta(a.rel[p])
	prev := a.before(p, k, x)
	if x.vertical && a.onBaseline(p, k) {
		return
	}
	from := pos
	if prev >= 0 {
		q, d := x.delta(a.rel[prev])
		from = pos - q - d
	}
	pair, top := a.Match.Pairs[k], a.Match.Pairs[p]
	gap := func(outer, inner model.Rect, end bool) float64 {
		if end {
			return x.far(outer) - x.far(inner)
		}
		return x.pos(inner) - x.pos(outer)
	}
	r0, r1 := gap(pr.Rect, r.Rect, false), gap(pr.Rect, r.Rect, true)
	t0, t1 := gap(pt.Rect, t.Rect, false), gap(pt.Rect, t.Rect, true)
	refStart, tgtStart := outward(a.Ref, pair.Ref, top.Ref, x.start), outward(a.Tgt, pair.Tgt, top.Tgt, x.start)
	refEnd, tgtEnd := outward(a.Ref, pair.Ref, top.Ref, x.end), outward(a.Tgt, pair.Tgt, top.Tgt, x.end)
	hug := func(gap float64, c []contribution) bool { return math.Abs(gap-sum(c)) <= 1.5 }
	centred := func(g0, g1 float64, c0, c1 []contribution) bool {
		free0, free1 := g0-inset(c0), g1-inset(c1)
		return free0 > 2 && free1 > 2 && math.Abs(free0-free1) <= 2
	}
	rc, tc := centred(r0, r1, refStart, refEnd), centred(t0, t1, tgtStart, tgtEnd)

	if math.Abs(from) >= eps && !a.interrupted(k, prev, p, x) {
		switch {
		case prev >= 0:
			if a.realigned(p, k, x) {
				break
			}
			refGap, tgtGap := between(a.Ref, a.Match.Pairs[prev].Ref, pair.Ref, x), between(a.Tgt, a.Match.Pairs[prev].Tgt, pair.Tgt, x)
			br, bt := a.nodes(prev)
			if hug(r1, refEnd) && hug(t1, tgtEnd) && (x.pos(r.Rect)-x.far(br.Rect) > sum(refGap)+2 || x.pos(t.Rect)-x.far(bt.Rect) > sum(tgtGap)+2) {
				break // pushed to the end: the free space is what changed
			}
			i := a.solve(k, from, refGap, tgtGap, x, x.start)
			if i != nil {
				g := func(n, m *model.Node) model.Rect {
					u := union(&n.Rect, &m.Rect)
					return *u
				}
				a.addSpacing(i, k, p, x, from, []model.Rect{g(br, r)}, []model.Rect{g(bt, t)}, afterSibling)
			}
		case rc && tc:
			// Centred on both pages: the size of one of the two changed.
		case hug(r0, refStart) && hug(t0, tgtStart) && rc == tc:
			if i := a.solve(k, from, refStart, tgtStart, x, x.start); i != nil {
				a.addSpacing(i, k, p, x, from, []model.Rect{strip(pr.Rect, r.Rect, x, false)}, []model.Rect{strip(pt.Rect, t.Rect, x, false)}, atStart)
			}
		case hug(r1, refEnd) && hug(t1, tgtEnd):
			// Attached to the end on both pages: see below.
		default:
			a.misaligned(p, k, x, alignment(rc, hug(r0, refStart), hug(r1, refEnd)), alignment(tc, hug(t0, tgtStart), hug(t1, tgtEnd)), from)
		}
	}

	// The end only matters when the content reaches it on both pages.
	if to := pos + dim - pdim; math.Abs(to) >= eps && !rc && !tc && hug(r1, refEnd) && hug(t1, tgtEnd) && !a.interrupted(k, -2, p, x) {
		if i := a.solve(k, -to, refEnd, tgtEnd, x, x.end); i != nil {
			a.addSpacing(i, k, p, x, -to, []model.Rect{strip(pr.Rect, r.Rect, x, true)}, []model.Rect{strip(pt.Rect, t.Rect, x, true)}, atEnd)
		}
	}
}

// onBaseline tells whether an element sits in a line of text next to something
// that changed height: the alignment of the line then moves it a little.
func (a *analysis) onBaseline(p, k int) bool {
	r, t := a.nodes(k)
	if !strings.HasPrefix(r.Style["display"], "inline") || !strings.HasPrefix(t.Style["display"], "inline") {
		return false
	}
	return slices.ContainsFunc(a.kids[p], func(s int) bool {
		sr, _ := a.nodes(s)
		d := math.Abs(a.rel[s].dh)
		return d >= eps && math.Abs(a.rel[k].dy) <= d+eps && (s == k || sameRow(horizontal, sr.Rect, r.Rect))
	})
}

// inset is the part of a distance that is not an automatic margin.
func inset(c []contribution) float64 {
	s := 0.0
	for _, x := range c {
		if !strings.HasPrefix(x.prop, "margin-") {
			s += x.v
		}
	}
	return s
}

// strip is the space between the edge of a box and its content.
func strip(outer, inner model.Rect, x axis, end bool) model.Rect {
	out := outer
	switch {
	case x.vertical && end:
		out.Y, out.H = inner.Y+inner.H, outer.Y+outer.H-inner.Y-inner.H
	case x.vertical:
		out.H = inner.Y - outer.Y
	case end:
		out.X, out.W = inner.X+inner.W, outer.X+outer.W-inner.X-inner.W
	default:
		out.W = inner.X - outer.X
	}
	return out
}

func alignment(centred, start, end bool) string {
	switch {
	case centred:
		return "center"
	case start:
		return "start"
	case end:
		return "end"
	}
	return ""
}

// interrupted tells whether an element of one page only sits between a pair
// and the one before it (prev -1: the start of the parent, -2: the end).
func (a *analysis) interrupted(k, prev, p int, x axis) bool {
	r, t := a.nodes(k)
	pr, pt := a.nodes(p)
	check := func(page *model.Page, list []int, to map[int]int, n, parent *model.Node, before *model.Node) bool {
		lo, hi := x.pos(parent.Rect), x.pos(n.Rect)
		if prev == -2 {
			lo, hi = x.far(n.Rect), x.far(parent.Rect)
		} else if before != nil {
			lo = x.far(before.Rect)
		}
		for _, i := range list {
			q := page.Nodes[i].Rect
			if x.pos(q) >= lo-1 && x.far(q) <= hi+1 && x.dim(q) > 1 && contains(parent.Rect, q) &&
				sameRow(x, q, n.Rect) && firstMatched(page, to, i) < 0 {
				return true
			}
		}
		return false
	}
	var br, bt *model.Node
	if prev >= 0 {
		br, bt = a.nodes(prev)
	}
	return check(a.Ref, a.Match.OnlyRef, a.Match.RefTo, r, pr, br) || check(a.Tgt, a.Match.OnlyTgt, a.Match.TgtTo, t, pt, bt)
}

// solve finds the declarations of the target that account for a distance that
// is v larger than in the reference.
func (a *analysis) solve(k int, v float64, ref, tgt []contribution, x axis, side string) *issue {
	type key struct {
		pair int
		prop string
	}
	refAt := map[key]float64{}
	loose := 0.0 // contributed by elements without counterpart
	for _, c := range ref {
		if m, ok := a.Match.RefTo[c.node]; ok {
			refAt[key{m, c.prop}] += c.v
		} else {
			loose -= c.v
		}
	}
	type diff struct {
		node     int
		prop     string
		ref, tgt float64
	}
	var diffs []diff
	seen := map[key]bool{}
	for _, c := range tgt {
		m, ok := a.Match.TgtTo[c.node]
		if !ok {
			loose += c.v
			continue
		}
		q := key{m, c.prop}
		seen[q] = true
		if math.Abs(c.v-refAt[q]) > 0.4 {
			diffs = append(diffs, diff{c.node, c.prop, refAt[q], c.v})
		}
	}
	for _, c := range ref {
		if m, ok := a.Match.RefTo[c.node]; ok && !seen[key{m, c.prop}] {
			diffs = append(diffs, diff{a.Match.Pairs[m].Tgt, c.prop, c.v, 0})
		}
	}
	i := &issue{kind: "spacing", category: model.CategorySpacing, where: "on", ownerRef: -1}
	use := func(confidence float64, list ...diff) *issue {
		i.confidence = confidence
		// One declaration block has one owner: the largest difference decides.
		main := slices.MaxFunc(list, func(x, y diff) int {
			return cmp.Compare(math.Abs(x.tgt-x.ref), math.Abs(y.tgt-y.ref))
		})
		if main.prop == "line-height" {
			return nil // reported with the text
		}
		i.owners = []int{main.node}
		for _, d := range list {
			if d.node == main.node && d.prop != "line-height" {
				i.changes = append(i.changes, change{prop: d.prop, ref: px(d.ref), tgt: px(d.tgt), fix: px(d.ref), visual: true})
			} else if d.prop != "line-height" {
				i.evidence = append(i.evidence, fmt.Sprintf("%s also differs on %s: %s instead of %s", d.prop, shortName(&a.Tgt.Nodes[d.node]), px(d.tgt), px(d.ref)))
				i.confidence = min(i.confidence, 0.55)
			}
		}
		if m, ok := a.Match.TgtTo[main.node]; ok {
			i.ownerRef = a.Match.Pairs[m].Ref
		}
		return i
	}
	for _, d := range diffs {
		if math.Abs(d.tgt-d.ref-v) <= 1 {
			if len(diffs) == 1 && math.Abs(loose) < 1 {
				return use(0.88, d)
			}
			return use(0.72, d)
		}
	}
	total := 0.0
	for _, d := range diffs {
		total += d.tgt - d.ref
	}
	if len(diffs) > 0 && math.Abs(total-v) <= 1.5 {
		return use(0.72, diffs...)
	}
	// The markup is different: compare the accumulated space and correct the
	// element of the target that contributes most of it.
	if math.Abs(sum(tgt)-sum(ref)-v) > 1.5 {
		return a.unsolved(k, v, side)
	}
	best := contribution{node: -1}
	for _, c := range tgt {
		if strings.HasPrefix(c.prop, "border-") || c.prop == "line-height" || c.v-v < -0.1 && !strings.HasPrefix(c.prop, "margin-") {
			continue
		}
		if best.node < 0 || c.v > best.v {
			best = c
		}
	}
	if best.node < 0 {
		node := element(a.Tgt, a.Match.Pairs[k].Tgt)
		if node < 0 {
			return nil
		}
		best = contribution{node: node, prop: "margin-" + side}
		if a.Tgt.Nodes[a.Match.Pairs[k].Tgt].Kind != model.KindElement {
			best.prop = "padding-" + side
		}
	}
	if left := best.v - v; left < 0 && !strings.HasPrefix(best.prop, "margin-") {
		if left < -0.5 {
			return a.unsolved(k, v, side) // a padding or a gap cannot be negative
		}
		v = best.v
	}
	i.confidence = 0.6
	i.owners = []int{best.node}
	i.changes = []change{{prop: best.prop, ref: px(best.v - v), tgt: px(best.v), fix: px(best.v - v), visual: true}}
	list := func(p *model.Page, c []contribution) string {
		var s []string
		for _, q := range c {
			s = append(s, fmt.Sprintf("%s %s on %s", q.prop, px(q.v), shortName(&p.Nodes[q.node])))
		}
		if len(s) == 0 {
			return "none"
		}
		return strings.Join(s, ", ")
	}
	i.evidence = append(i.evidence,
		fmt.Sprintf("the markup differs: %s of space at the %s in the target, %s in the reference", px(sum(tgt)), side, px(sum(ref))),
		"in the target it comes from: "+list(a.Tgt, tgt), "in the reference it comes from: "+list(a.Ref, ref))
	return i
}

// unsolved reports a displacement that computed spacing does not account for.
func (a *analysis) unsolved(k int, v float64, side string) *issue {
	return &issue{
		kind: "offset", category: model.CategoryLayout, title: "Position differs", where: "on", ownerRef: -1, confidence: 0.3,
		summary:  fmt.Sprintf("The element is displaced by %s from the %s and no margin, padding or gap accounts for it.", signed(v), side),
		noFix:    "The computed spacing does not explain the displacement.",
		evidence: []string{fmt.Sprintf("the space at the %s is %s than in the reference", side, moreOrLess(v))},
	}
}

func moreOrLess(v float64) string {
	if v > 0 {
		return px(v) + " larger"
	}
	return px(-v) + " smaller"
}

// Where a space is, which decides what it displaces.
type spot int

const (
	afterSibling spot = iota // before an element: it moves with what follows
	atStart                  // before the content: all of it moves
	atEnd                    // after the content: only what follows the container moves
)

// addSpacing completes an issue about space with what it displaces.
// amount is how much larger the space is in the target.
func (a *analysis) addSpacing(i *issue, k, p int, x axis, amount float64, refs, tgts []model.Rect, where spot) {
	pair, top := a.Match.Pairs[k], a.Match.Pairs[p]
	moved, _ := x.delta(a.rel[k])
	i.places, i.score = []place{{pair.Ref, pair.Tgt}}, min(pair.Score, top.Score)
	if len(i.owners) > 0 {
		o := i.owners[0]
		if m, ok := a.Match.TgtTo[o]; ok {
			i.places = []place{{a.Match.Pairs[m].Ref, o}}
		} else {
			i.places = []place{{top.Ref, o}}
		}
		// Several children of one element show the same cause.
		for _, old := range a.issues {
			if old.kind == i.kind && slices.Equal(old.owners, i.owners) && slices.EqualFunc(old.changes, i.changes, func(x, y change) bool { return x.prop == y.prop }) {
				regions, _ := a.touched(append(refs, a.Ref.Nodes[pair.Ref].Rect), append(tgts, a.Tgt.Nodes[pair.Tgt].Rect))
				old.regions = append(old.regions, regions...)
				if where == afterSibling {
					a.pushAround(old, p, k, x, amount)
				}
				return
			}
		}
		i.signature = signature(a.Tgt, o)
	}
	n, noun := 0, "element"
	switch where {
	case atStart:
		noun = "descendant"
		for _, s := range a.kids[p] {
			if d, _ := x.delta(a.rel[s]); math.Abs(d) >= eps && math.Abs(d-moved) < 1 {
				n += a.count(a.Match.Pairs[s].Tgt)
				i.push(s, x, d)
				a.displaced(s, &refs, &tgts)
			}
		}
	case afterSibling:
		n = a.count(pair.Tgt)
		a.pushAround(i, p, k, x, amount)
		a.displaced(k, &refs, &tgts)
	}
	after := k
	if where != afterSibling {
		after = p
	}
	m, r, t := a.cascade(i, after, x.vertical, amount)
	refs, tgts = append(refs, r...), append(tgts, t...)
	i.vertical = x.vertical
	i.cascaded = n + m
	dir := "horizontally"
	if x.vertical {
		dir = "vertically"
	}
	switch {
	case n == 0 && m > 0:
		i.evidence = append(i.evidence, move(m, "element")+" "+dir+", after this one")
	case where == atStart && math.Abs(moved) >= eps:
		i.evidence = append(i.evidence, fmt.Sprintf("%s by %s %s", move(n, noun), signed(moved), dir))
		if m > 0 {
			i.evidence = append(i.evidence, move(m, "element")+" "+dir+", after this one")
		}
	case math.Abs(moved) >= eps:
		i.evidence = append(i.evidence, fmt.Sprintf("%s %s, the first by %s", move(n+m, noun), dir, signed(moved)))
	}
	if i.title == "" {
		i.title, i.category = describe(i.changes)
	}
	i.confidence *= 0.7 + 0.15*(pair.Score+top.Score)
	i.regions, i.pixels = a.touched(refs, tgts)
	a.add(i)
}

func move(n int, noun string) string {
	if n == 1 {
		return "1 " + noun + " moves"
	}
	return fmt.Sprintf("%d %ss move", n, noun)
}

// displaced adds the rectangles of a moved pair, unless the alignment of the
// screenshots already absorbed the move: then its pixels are elsewhere.
func (a *analysis) displaced(k int, refs, tgts *[]model.Rect) {
	r, t := a.nodes(k)
	if math.Abs(t.Rect.X-r.Rect.X) < eps && math.Abs(t.Rect.Y-match.TargetY(a.Bands, r.Rect.Y)) < 1 {
		return
	}
	*refs, *tgts = append(*refs, r.Rect), append(*tgts, t.Rect)
}

// count is the number of visible elements in a subtree of the target, at least
// one: what a displacement carries along.
func (a *analysis) count(i int) int {
	n := 0
	for j := i; j < len(a.Tgt.Nodes) && inside(a.Tgt, i, j); j++ {
		if a.Tgt.Nodes[j].Kind == model.KindElement && a.Tgt.Nodes[j].Visible {
			n++
		}
	}
	return max(n, 1)
}

// cascade lists what comes after a pair and moved because of its size. It
// continues after each ancestor that changed size with it.
//
// Each of them is recorded in the issue as moved by amount at most: the rest
// has another cause. 0 stands for no limit.
func (a *analysis) cascade(i *issue, k int, down bool, amount float64) (n int, refs, tgts []model.Rect) {
	x := horizontal
	if down {
		x = vertical
	}
	pos, _ := x.delta(a.rel[k])
	from := math.Abs(pos) >= eps // the start itself may have moved, not grown
	r, _ := a.nodes(k)
	inText := r.Kind == model.KindText // a line height shows on the element around
	for p := a.rel[k].parent; p >= 0; k, p = p, a.rel[p].parent {
		d, dim := x.delta(a.rel[k])
		if i != nil && math.Abs(dim) >= eps && math.Abs(d) >= eps && (math.Abs(d+dim/2) <= 1 || math.Abs(d+dim) <= 1) {
			// Centred, or attached to its end, it moves by growing.
			if _, done := i.moves[k]; !done {
				i.push(k, x, limit(d, -amount))
			}
		}
		if math.Abs(dim) < eps && !from && !inText {
			break
		}
		inText = false
		if math.Abs(dim) >= eps || from {
			from = false
			_, t := a.nodes(k)
			for _, s := range a.kids[p] {
				_, st := a.nodes(s)
				if d, _ := x.delta(a.rel[s]); s != k && x.pos(st.Rect) >= x.far(t.Rect)-1 && math.Abs(d) >= eps && (down || sameRow(x, t.Rect, st.Rect)) {
					n += a.count(a.Match.Pairs[s].Tgt)
					if i != nil {
						i.push(s, x, limit(d, amount))
					}
					a.displaced(s, &refs, &tgts)
				}
			}
		}
	}
	return n, refs, tgts
}

// push records that an issue moves a pair and everything in it.
func (i *issue) push(pair int, x axis, v float64) {
	if i.moves == nil {
		i.moves = map[int][2]float64{}
	}
	m := i.moves[pair]
	if x.vertical {
		m[1] = v
	} else {
		m[0] = v
	}
	i.moves[pair] = m
}

// pushAround records what a larger space before a pair displaces: the pair, or
// what is before it when the row is attached to its end, or both.
func (a *analysis) pushAround(i *issue, p, k int, x axis, amount float64) {
	d, _ := x.delta(a.rel[k])
	i.push(k, x, limit(d, amount))
	r, _ := a.nodes(k)
	for _, s := range a.kids[p] {
		sr, _ := a.nodes(s)
		if d, _ := x.delta(a.rel[s]); s != k && d*amount < 0 && x.far(sr.Rect) <= x.pos(r.Rect)+1 {
			if _, done := i.moves[s]; !done {
				i.push(s, x, limit(d, -amount))
			}
		}
	}
}

// limit keeps the part of a movement that a cause of the given size produces.
func limit(d, amount float64) float64 {
	switch {
	case amount == 0 || amount*d > 0 && math.Abs(d) <= math.Abs(amount):
		return d
	case amount*d < 0:
		return 0
	}
	return amount
}

// layout is the flex or grid container of a node, up to an ancestor; the
// ancestor itself when there is none.
func layout(p *model.Page, i, top int) int {
	for q := p.Nodes[i].Parent; q >= 0 && q != top; q = p.Nodes[q].Parent {
		if !blockLike(&p.Nodes[q]) {
			return q
		}
	}
	return top
}

// holders returns the containers that lay a pair out on the two pages.
func (a *analysis) holders(p, k int) (at place, r, t *model.Node, flex bool) {
	pair, top := a.Match.Pairs[k], a.Match.Pairs[p]
	at = place{layout(a.Ref, pair.Ref, top.Ref), layout(a.Tgt, pair.Tgt, top.Tgt)}
	r, t = &a.Ref.Nodes[at.ref], &a.Tgt.Nodes[at.tgt]
	return at, r, t, strings.HasSuffix(r.Style["display"], "flex") && strings.HasSuffix(t.Style["display"], "flex")
}

// realigned reports a flex container that distributes its items differently,
// when the distance between two items is not a matter of gaps.
func (a *analysis) realigned(p, k int, x axis) bool {
	at, r, t, flex := a.holders(p, k)
	if !flex || strings.HasPrefix(r.Style["flex-direction"], "column") != x.vertical {
		return false
	}
	u, v := cssdiff.Alignment("justify-content", r.Style["justify-content"]), cssdiff.Alignment("justify-content", t.Style["justify-content"])
	if u == v {
		return false
	}
	a.addAlignment(at, a.kids[p], []change{{prop: "justify-content", ref: r.Style["justify-content"], tgt: t.Style["justify-content"], fix: r.Style["justify-content"], visual: true}}, 0.85, nil)
	return true
}

// misaligned explains an element that is not at the same end of its container.
func (a *analysis) misaligned(p, k int, x axis, want, got string, moved float64) {
	at, r, t, both := a.holders(p, k)
	own := place{a.Match.Pairs[k].Ref, a.Match.Pairs[k].Tgt}
	er, et := a.nodes(k)
	facts := []string{fmt.Sprintf("%s is displaced by %s inside %s", label(a.Tgt, a.Match.Pairs[k].Tgt), signed(moved), shortName(&a.Tgt.Nodes[a.Match.Pairs[p].Tgt]))}
	if want != "" && got != "" && want != got {
		name := map[string]string{"center": "centred", "start": "at the start", "end": "at the end"}
		facts = append(facts, fmt.Sprintf("it is %s in the target and %s in the reference", name[got], name[want]))
	}
	pick := func(n, m *model.Node, prop string) bool {
		if cssdiff.Alignment(prop, n.Style[prop]) == cssdiff.Alignment(prop, m.Style[prop]) {
			return false
		}
		a.addAlignment(at, a.kids[p], []change{{prop: prop, ref: n.Style[prop], tgt: m.Style[prop], fix: n.Style[prop], visual: true}}, 0.8, facts)
		return true
	}
	if both {
		if v := er.Style["align-self"]; v != et.Style["align-self"] && et.Kind == model.KindElement && v != "" {
			a.addAlignment(own, []int{k}, []change{{prop: "align-self", ref: v, tgt: et.Style["align-self"], fix: v, visual: true}}, 0.7, facts)
			return
		}
		prop := "justify-content"
		if strings.HasPrefix(r.Style["flex-direction"], "column") != x.vertical {
			prop = "align-items"
		}
		if pick(r, t, prop) {
			return
		}
	}
	if !x.vertical {
		if u, v := cssdiff.TextAlign(r), cssdiff.TextAlign(t); u != v && (inlineBox(er) || strings.HasPrefix(er.Style["display"], "inline")) {
			a.addAlignment(at, a.kids[p], []change{{prop: "text-align", ref: u, tgt: v, fix: u, visual: true}}, 0.85, facts)
			return
		}
		if et.Kind == model.KindElement && !inlineBox(et) && !both && want == "center" {
			c := []change{}
			for _, prop := range [...]string{"margin-left", "margin-right"} {
				c = append(c, change{prop: prop, ref: er.Style[prop], tgt: et.Style[prop], fix: "auto", visual: true})
			}
			a.addAlignment(own, []int{k}, c, 0.65, facts)
			return
		}
	}
	// The mechanism is not the same on the two pages: say what was measured.
	i := &issue{
		kind: "offset", category: model.CategoryLayout, title: "Alignment differs", where: "on", confidence: 0.35, ownerRef: -1, evidence: facts,
		summary: "The element is not at the same place in its container; the two pages align it in different ways.",
		noFix:   "The computed styles do not show a single property to change.",
	}
	a.addSpacing(i, k, p, x, moved, []model.Rect{er.Rect}, []model.Rect{et.Rect}, afterSibling)
}

// addAlignment reports a property that moves the given pairs without changing
// the space between them. at is the element that has the property.
func (a *analysis) addAlignment(at place, moved []int, c []change, confidence float64, facts []string) {
	for _, old := range a.issues {
		if old.kind == "alignment" && old.owners[0] == at.tgt && old.changes[0].prop == c[0].prop {
			return
		}
	}
	switch v := c[0]; v.prop {
	case "justify-content":
		// Without distribution of the space, the items of a line move as one.
		if !strings.Contains(v.ref+v.tgt, "space-") && !a.asOne(moved, horizontal) && !a.asOne(moved, vertical) {
			return
		}
	}
	i := &issue{kind: "alignment", where: "on", changes: c, places: []place{at}, owners: []int{at.tgt}, ownerRef: at.ref, confidence: confidence, evidence: facts, signature: signature(a.Tgt, at.tgt)}
	i.title, i.category = describe(c)
	var refs, tgts []model.Rect
	for _, s := range moved {
		if math.Abs(a.rel[s].dx) >= eps || math.Abs(a.rel[s].dy) >= eps {
			a.displaced(s, &refs, &tgts)
			i.push(s, horizontal, a.rel[s].dx)
			i.push(s, vertical, a.rel[s].dy)
			i.cascaded += a.count(a.Match.Pairs[s].Tgt)
			i.score = max(i.score, a.Match.Pairs[s].Score)
			if a.Match.Pairs[s].Tgt == at.tgt {
				i.cascaded-- // it is the cause, not a consequence
			}
		}
	}
	i.regions, i.pixels = a.touched(refs, tgts)
	a.add(i)
}

// asOne tells whether pairs moved by the same amount along an axis.
func (a *analysis) asOne(pairs []int, x axis) bool {
	for _, k := range pairs {
		d, _ := x.delta(a.rel[k])
		if first, _ := x.delta(a.rel[pairs[0]]); math.Abs(d-first) > 1 || math.Abs(d) < still {
			return false
		}
	}
	return len(pairs) > 0
}

// positioned compares the offsets of an element out of the flow.
func (a *analysis) positioned(k int) {
	r, t := a.nodes(k)
	if r.Style["position"] != t.Style["position"] || r.Style["transform"] != t.Style["transform"] {
		return
	}
	var changes []change
	for _, x := range [...]axis{horizontal, vertical} {
		pos, _ := x.delta(a.rel[k])
		if math.Abs(pos) < eps {
			continue
		}
		u0, ok0 := cssdiff.Px(r.Style[x.start])
		v0, ok1 := cssdiff.Px(t.Style[x.start])
		u1, ok2 := cssdiff.Px(r.Style[x.end])
		v1, ok3 := cssdiff.Px(t.Style[x.end])
		if !ok0 || !ok1 || !ok2 || !ok3 || math.Abs(u0-v0) < eps || math.Abs(u1-v1) < eps {
			continue // it follows one of the two edges
		}
		prop, u, v := x.start, u0, v0
		if math.Abs(u1) < math.Abs(u0) {
			prop, u, v = x.end, u1, v1
		}
		changes = append(changes, change{prop: prop, ref: px(u), tgt: px(v), fix: px(u), visual: true})
	}
	if len(changes) > 0 {
		a.addAlignment(place{a.Match.Pairs[k].Ref, a.Match.Pairs[k].Tgt}, []int{k}, changes, 0.75, nil)
	}
}

// beside tells whether a sibling is next to an element on a page, where the
// width of the element could push it.
func (a *analysis) beside(k int) bool {
	r, t := a.nodes(k)
	level := func(u, v model.Rect) bool { return u.Y < v.Y+v.H && v.Y < u.Y+u.H }
	return a.rel[k].parent >= 0 && slices.ContainsFunc(a.kids[a.rel[k].parent], func(o int) bool {
		x, y := a.nodes(o)
		return o != k && (level(r.Rect, x.Rect) || level(t.Rect, y.Rect))
	})
}

// sameInside tells whether all that an element holds has the same size and the
// same place in it on both pages.
func (a *analysis) sameInside(k int) bool {
	r, t := a.nodes(k)
	if r.Image != "" || t.Image != "" || len(a.kids[k]) == 0 {
		return false
	}
	return !slices.ContainsFunc(a.kids[k], func(c int) bool {
		x, y := a.nodes(c)
		return math.Abs((y.Rect.X-t.Rect.X)-(x.Rect.X-r.Rect.X)) >= eps || math.Abs((y.Rect.Y-t.Rect.Y)-(x.Rect.Y-r.Rect.Y)) >= eps ||
			math.Abs(y.Rect.W-x.Rect.W) >= eps || math.Abs(y.Rect.H-x.Rect.H) >= eps
	})
}

// sized explains the size of an element that neither its container nor its
// content accounts for.
func (a *analysis) sized(k int) {
	r, t := a.nodes(k)
	if r.Kind != model.KindElement || t.Kind != model.KindElement || a.typed[k] {
		return
	}
	p := a.rel[k].parent
	pair := a.Match.Pairs[k]
	var changes []change
	for _, x := range [...]axis{horizontal, vertical} {
		_, dim := x.delta(a.rel[k])
		if math.Abs(dim) < eps || inlineBox(r) || inlineBox(t) {
			continue
		}
		if picture := r.Tag == t.Tag && (r.Tag == "img" || r.Tag == "svg" || r.Tag == "video"); !(picture && x.vertical) && (a.stretched(p, k, x) || a.wraps(k, x)) {
			continue
		}
		margins := r.Style["margin-left"] == t.Style["margin-left"] && r.Style["margin-right"] == t.Style["margin-right"]
		if fromContent(a.Ref, a.refKid, pair.Ref, x, margins) && fromContent(a.Tgt, a.tgtKid, pair.Tgt, x, margins) {
			continue
		}
		c := a.sizeChange(r, t, x)
		changes = append(changes, c)
	}
	if len(changes) == 0 {
		return
	}
	i := &issue{kind: "size", where: "on", changes: changes, places: []place{{pair.Ref, pair.Tgt}}, owners: []int{pair.Tgt}, ownerRef: pair.Ref, signature: signature(a.Tgt, pair.Tgt), vertical: math.Abs(a.rel[k].dh) >= eps}
	i.confidence = 0.6 * (0.7 + 0.3*pair.Score)
	if !slices.ContainsFunc(changes, func(c change) bool { return c.prop == "width" || c.prop == "height" }) {
		i.confidence = 0.82 * (0.7 + 0.3*pair.Score)
	}
	i.evidence = append(i.evidence, fmt.Sprintf("it measures %s × %s instead of %s × %s", px(t.Rect.W), px(t.Rect.H), px(r.Rect.W), px(r.Rect.H)))
	refs, tgts := []model.Rect{r.Rect}, []model.Rect{t.Rect}
	for _, down := range [...]bool{false, true} {
		if (down && math.Abs(a.rel[k].dh) >= eps) || (!down && math.Abs(a.rel[k].dw) >= eps) {
			amount := a.rel[k].dw
			if down {
				amount = a.rel[k].dh
			}
			n, rr, tt := a.cascade(i, k, down, amount)
			i.cascaded += n
			refs, tgts = append(refs, rr...), append(tgts, tt...)
		}
	}
	if (i.cascaded == 0 || math.Abs(a.rel[k].dh) < eps && !a.beside(k)) && !cssdiff.PaintsBox(r) && !cssdiff.PaintsBox(t) && a.sameInside(k) {
		return // nobody sees the size of a box without a background or a border
	}
	if i.cascaded > 0 {
		i.evidence = append(i.evidence, fmt.Sprintf("%d elements after it move as a consequence", i.cascaded))
	}
	i.title, i.category = describe(changes)
	i.regions, i.pixels = a.touched(refs, tgts)
	a.add(i)
}

// sizeChange picks the property that sets a dimension.
func (a *analysis) sizeChange(r, t *model.Node, x axis) change {
	want := x.dim(r.Rect)
	outer := func(n *model.Node, v float64) float64 {
		if n.Style["box-sizing"] == "border-box" {
			return v
		}
		for _, s := range [...]string{x.start, x.end} {
			v += length(n, "padding-"+s) + length(n, "border-"+s+"-width")
		}
		return v
	}
	inner := func(v float64) string { return px(max(0, v-(outer(t, 0)))) }
	for _, prop := range [...]string{"max-" + x.size, "min-" + x.size, "flex-basis"} {
		u, v := r.Style[prop], t.Style[prop]
		if u == v {
			continue
		}
		if prop == "flex-basis" && x.vertical {
			continue
		}
		// The property must be the one at work: its value is the size.
		if n, ok := cssdiff.Px(u); ok && n > 0 && math.Abs(outer(r, n)-want) <= 1 {
			return change{prop: prop, ref: u, tgt: v, fix: inner(want), visual: true}
		}
		if n, ok := cssdiff.Px(v); ok && n > 0 && math.Abs(outer(t, n)-x.dim(t.Rect)) <= 1 && (u == "none" || u == "auto" || u == "0px") {
			return change{prop: prop, ref: u, tgt: v, fix: u, visual: true}
		}
	}
	return change{prop: x.size, ref: px(want), tgt: px(x.dim(t.Rect)), fix: inner(want), visual: true}
}

// stretched tells whether an element fills its container on both pages, or is
// a constant share of it, so that its size is not its own.
func (a *analysis) stretched(p, k int, x axis) bool {
	r, t := a.nodes(k)
	pr, pt := a.nodes(p)
	pair, top := a.Match.Pairs[k], a.Match.Pairs[p]
	fills := func(page *model.Page, i, up int, n, m *model.Node) bool {
		s, e := outward(page, i, up, x.start), outward(page, i, up, x.end)
		return math.Abs(x.pos(n.Rect)-x.pos(m.Rect)-sum(s)) <= 1.5 && math.Abs(x.far(m.Rect)-x.far(n.Rect)-sum(e)) <= 1.5
	}
	if fills(a.Ref, pair.Ref, top.Ref, r, pr) && fills(a.Tgt, pair.Tgt, top.Tgt, t, pt) {
		if !x.vertical {
			// Automatic margins fill any container: the width is then its own.
			auto := func(n *model.Node) bool {
				l, r := length(n, "margin-left"), length(n, "margin-right")
				return l > 0 && math.Abs(l-r) < 1.5
			}
			return !auto(r) && !auto(t)
		}
		// Filling the height is normal for the only child of a block; it is a
		// consequence only next to siblings that set the height.
		for _, s := range a.kids[p] {
			if sr, _ := a.nodes(s); s != k && sameRow(horizontal, sr.Rect, r.Rect) {
				return true
			}
		}
		return false
	}
	_, pdim := x.delta(a.rel[p])
	if !x.vertical {
		if math.Abs(pdim) >= eps && x.dim(pr.Rect) > 0 && x.dim(pt.Rect) > 0 &&
			math.Abs(x.dim(r.Rect)/x.dim(pr.Rect)-x.dim(t.Rect)/x.dim(pt.Rect)) < 0.01 {
			return true
		}
		// Items of a row share what the gaps leave.
		return slices.ContainsFunc(a.issues, func(i *issue) bool {
			return len(i.owners) > 0 && i.owners[0] == top.Tgt && len(i.changes) > 0 &&
				(i.changes[0].prop == "column-gap" || strings.HasPrefix(i.changes[0].prop, "grid-"))
		})
	}
	return false
}

// wraps tells whether the size of an element follows from its content on both
// pages: the last child is as far from the end as the computed styles say.
func (a *analysis) wraps(k int, x axis) bool {
	r, t := a.nodes(k)
	pair := a.Match.Pairs[k]
	if up := a.rel[k].parent; !x.vertical && !strings.HasPrefix(t.Style["display"], "inline") && up >= 0 {
		// A block is as wide as its container allows, not as its content.
		if pr, pt := a.nodes(up); blockLike(pr) && blockLike(pt) {
			return false
		}
	}
	for _, list := range [...]struct {
		page *model.Page
		only []int
		in   model.Rect
	}{{a.Ref, a.Match.OnlyRef, r.Rect}, {a.Tgt, a.Match.OnlyTgt, t.Rect}} {
		for _, i := range list.only {
			if contains(list.in, list.page.Nodes[i].Rect) && x.dim(list.page.Nodes[i].Rect) > 1 {
				return true // something inside exists on one page only
			}
		}
	}
	last, at := -1, math.Inf(-1)
	for _, c := range a.kids[k] {
		cr, _ := a.nodes(c)
		if a.outOfFlow(c) {
			continue
		}
		if a.typed[c] || a.shifted[c] {
			return true
		}
		if e := x.far(cr.Rect); e > at {
			last, at = c, e
		}
	}
	if last < 0 {
		return false
	}
	cr, ct := a.nodes(last)
	c := a.Match.Pairs[last]
	hug := func(page *model.Page, i, up int, n, m *model.Node) bool {
		return math.Abs(x.far(m.Rect)-x.far(n.Rect)-sum(outward(page, i, up, x.end))) <= 1.5
	}
	if hug(a.Ref, c.Ref, pair.Ref, cr, r) && hug(a.Tgt, c.Tgt, pair.Tgt, ct, t) {
		return true
	}
	// Same distance to the end: whatever moved the last child moved the edge.
	pos, dim := x.delta(a.rel[last])
	_, own := x.delta(a.rel[k])
	return x.vertical && math.Abs(pos+dim-own) < eps
}

// arranged reports a container that lays its children out in another way: in a
// row or a column, in another number of columns, or in another order.
func (a *analysis) arranged(p int) bool {
	kids := slices.DeleteFunc(slices.Clone(a.kids[p]), func(k int) bool {
		r, t := a.nodes(k)
		return a.outOfFlow(k) || inlineBox(r) || inlineBox(t)
	})
	if len(kids) < 2 {
		return false
	}
	r, t := a.nodes(p)
	differs, swapped := false, 0
	for n := 1; n < len(kids); n++ {
		ur, ut := a.nodes(kids[n-1])
		vr, vt := a.nodes(kids[n])
		if sameRow(horizontal, ur.Rect, vr.Rect) != sameRow(horizontal, ut.Rect, vt.Rect) {
			differs = true
		} else if follows(ur.Rect, vr.Rect) != follows(ut.Rect, vt.Rect) {
			swapped++
		}
	}
	if !differs && swapped == 0 {
		return false
	}
	var c []change
	take := func(prop string) {
		if r.Style[prop] != "" && r.Style[prop] != t.Style[prop] {
			c = append(c, change{prop: prop, ref: r.Style[prop], tgt: t.Style[prop], fix: r.Style[prop], visual: true})
		}
	}
	if !blockLike(r) || !blockLike(t) {
		take("display")
	}
	if strings.HasSuffix(r.Style["display"], "flex") {
		take("flex-direction")
		take("flex-wrap")
	}
	if columns(r) != columns(t) && strings.HasSuffix(r.Style["display"], "grid") {
		n := columns(r)
		c = append(c, change{prop: "grid-template-columns", ref: r.Style["grid-template-columns"], tgt: t.Style["grid-template-columns"], fix: equalColumns(r, n), visual: true})
	}
	i := &issue{kind: "arrangement", category: model.CategoryLayout, where: "in", changes: c, ownerRef: -1, signature: signature(a.Tgt, a.Match.Pairs[p].Tgt)}
	i.places = []place{{a.Match.Pairs[p].Ref, a.Match.Pairs[p].Tgt}}
	i.title = "Layout of the items differs"
	i.evidence = []string{fmt.Sprintf("%d items are in %s in the target and in %s in the reference", len(kids), a.rows(kids, true), a.rows(kids, false))}
	if !differs {
		i.title = "Order of the items differs"
		i.evidence = []string{"target order: " + a.sequence(kids, true), "reference order: " + a.sequence(kids, false)}
	}
	if len(c) > 0 {
		for _, prop := range [...]string{"column-gap", "row-gap", "align-items", "justify-content"} {
			if c[0].prop == "display" && r.Style[prop] != "normal" {
				take(prop)
			}
		}
		i.changes = c
		i.owners, i.ownerRef = []int{a.Match.Pairs[p].Tgt}, a.Match.Pairs[p].Ref
		i.confidence = 0.8 * (0.7 + 0.3*a.Match.Pairs[p].Score)
	} else {
		i.confidence = 0.4
		i.summary = "The items are laid out differently and the container has the same layout properties on both pages."
		i.noFix = "No property of the container explains the layout; the order or the size of the items does."
	}
	i.vertical = math.Abs(a.rel[p].dh) >= eps
	refs, tgts := []model.Rect{r.Rect}, []model.Rect{t.Rect}
	for _, k := range kids {
		i.cascaded += a.count(a.Match.Pairs[k].Tgt)
	}
	i.regions, i.pixels = a.touched(refs, tgts)
	a.add(i)
	return true
}

// tracks reports a grid whose columns share the same width differently.
func (a *analysis) tracks(p int) {
	r, t := a.nodes(p)
	n := columns(r)
	if n < 2 || n != columns(t) || math.Abs(a.rel[p].dw) >= eps || r.Style["column-gap"] != t.Style["column-gap"] {
		return
	}
	u, v := strings.Fields(r.Style["grid-template-columns"]), strings.Fields(t.Style["grid-template-columns"])
	if !slices.ContainsFunc(u, func(s string) bool {
		x, ok1 := cssdiff.Px(s)
		y, ok2 := cssdiff.Px(v[slices.Index(u, s)])
		return ok1 && ok2 && math.Abs(x-y) > 1
	}) {
		return
	}
	pair := a.Match.Pairs[p]
	c := change{prop: "grid-template-columns", ref: strings.Join(u, " "), tgt: strings.Join(v, " "), fix: equalColumns(r, n), visual: true}
	i := &issue{kind: "tracks", where: "on", changes: []change{c}, places: []place{{pair.Ref, pair.Tgt}}, owners: []int{pair.Tgt}, ownerRef: pair.Ref, confidence: 0.8, signature: signature(a.Tgt, pair.Tgt)}
	i.title, i.category = describe(i.changes)
	for _, k := range a.kids[p] {
		i.cascaded += a.count(a.Match.Pairs[k].Tgt)
	}
	i.regions, i.pixels = a.touched([]model.Rect{r.Rect}, []model.Rect{t.Rect})
	a.add(i)
}

func follows(p, q model.Rect) bool {
	if sameRow(horizontal, p, q) {
		return q.X >= p.X
	}
	return q.Y >= p.Y
}

func blockLike(n *model.Node) bool {
	d := n.Style["display"]
	return !strings.HasSuffix(d, "flex") && !strings.HasSuffix(d, "grid")
}

func columns(n *model.Node) int {
	if !strings.HasSuffix(n.Style["display"], "grid") || n.Style["grid-template-columns"] == "none" {
		return 0
	}
	return len(strings.Fields(n.Style["grid-template-columns"]))
}

// equalColumns writes tracks of the same size as fractions, which do not
// depend on the width of the reference.
func equalColumns(n *model.Node, count int) string {
	f := strings.Fields(n.Style["grid-template-columns"])
	for _, v := range f[1:] {
		x, ok1 := cssdiff.Px(f[0])
		y, ok2 := cssdiff.Px(v)
		if !ok1 || !ok2 || math.Abs(x-y) > 1 {
			return n.Style["grid-template-columns"]
		}
	}
	return fmt.Sprintf("repeat(%d, minmax(0, 1fr))", count)
}

// rows describes the arrangement of the children on one page.
func (a *analysis) rows(kids []int, target bool) string {
	n := 1
	for i := 1; i < len(kids); i++ {
		ur, ut := a.nodes(kids[i-1])
		vr, vt := a.nodes(kids[i])
		u, v := ur.Rect, vr.Rect
		if target {
			u, v = ut.Rect, vt.Rect
		}
		if !sameRow(horizontal, u, v) {
			n++
		}
	}
	if n == 1 {
		return "1 row"
	}
	return fmt.Sprintf("%d rows", n)
}

func (a *analysis) sequence(kids []int, target bool) string {
	at := func(k int) model.Rect {
		r, t := a.nodes(k)
		if target {
			return t.Rect
		}
		return r.Rect
	}
	list := slices.Clone(kids)
	slices.SortStableFunc(list, func(x, y int) int {
		p, q := at(x), at(y)
		if sameRow(horizontal, p, q) {
			return cmp.Compare(p.X, q.X)
		}
		return cmp.Compare(p.Y, q.Y)
	})
	var s []string
	for _, k := range list[:min(len(list), 6)] {
		s = append(s, label(a.Tgt, a.Match.Pairs[k].Tgt))
	}
	return strings.Join(s, ", ")
}
