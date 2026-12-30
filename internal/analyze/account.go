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

const (
	still        = 0.3  // smaller displacements are not told from rounding
	movedOnly    = 0.15 // residual under which a region only moved
	mostlyMoved  = 0.35 // residual under which the measured shift is trusted
	alternatives = 3
)

// leaf is something visible that was matched, with the displacement to
// explain. Containers that paint nothing are not leaves: nobody sees them move.
type leaf struct {
	pair    int
	v       [2]float64 // seen displacement, x and y; what is explained is subtracted
	seen    [2]float64 // the same, untouched
	dom     float64    // vertical, in the page
	after   float64    // vertical, after the alignment of the screenshots
	regions []int
	main    int // region that is mostly this leaf, -1 when there is none
	pixels  float64
	banded  bool // it did not move, the content next to it did
}

// visibleLeaf tells whether a node shows something of its own.
func (a *analysis) visibleLeaf(p match.Pair) bool {
	r, t := &a.Ref.Nodes[p.Ref], &a.Tgt.Nodes[p.Tgt]
	if !r.Visible || !t.Visible || r.Tag == "html" || r.Tag == "body" {
		return false
	}
	return r.Kind == model.KindText || r.Image != "" || t.Image != "" || showsOwnText(r) || stands(a.Ref, p.Ref) && stands(a.Tgt, p.Tgt)
}

// share is the part of a region that the two boxes of a pair cover.
func (a *analysis) share(g *model.Region, k int) float64 {
	r, t := a.nodes(k)
	s := 0.0
	if g.Reference != nil {
		s = covered(*g.Reference, []model.Rect{r.Rect})
	}
	if g.Target != nil {
		s = max(s, covered(*g.Target, []model.Rect{t.Rect}))
	}
	return s
}

// observe measures how far each visible element moved: from its boxes, and
// from the pixels where they say something more precise.
func (a *analysis) observe() {
	a.leafOf = map[int]int{}
	for k := range a.Match.Pairs {
		r, t := a.nodes(k)
		p := a.Match.Pairs[k]
		if !a.visibleLeaf(p) || buried(a.Ref, a.over[0], p.Ref) && buried(a.Tgt, a.over[1], p.Tgt) {
			continue
		}
		l := leaf{pair: k, main: -1}
		best := 0.0
		for n := range a.Regions {
			g := &a.Regions[n]
			s := a.share(g, k)
			if s <= 0 {
				continue
			}
			l.regions = append(l.regions, n)
			l.pixels += s * float64(g.ChangedPixels)
			if s >= 0.5 && s > best && (showsOwnText(r) || a.fits(g, r.Rect)) {
				l.main, best = n, s
			}
		}
		u, w := r.Rect, t.Rect
		if len(r.LineRects) != len(t.LineRects) && len(r.LineRects) > 0 && len(t.LineRects) > 0 {
			u, w = r.LineRects[0], t.LineRects[0]
			u.X, w.X = r.Rect.X, t.Rect.X
		}
		dx, dy := w.X-u.X, w.Y-u.Y
		seen := w.Y - match.TargetY(a.Bands, u.Y) // after the alignment of the screenshots
		if a.partial[k] {
			dx, dy, seen = 0, 0, 0
		}
		if l.main >= 0 {
			if s := a.Regions[l.main].Shift; s != nil && s.Residual <= mostlyMoved {
				// Half a pixel is the precision of the measure.
				// A field says nothing about where the text is inside it.
				field := showsOwnText(r) && s.Residual <= movedOnly
				if math.Abs(dx-s.X) > 0.6 || field {
					dx = s.X
				}
				if math.Abs(seen-s.Y) > 0.6 || field {
					dy, seen = dy+s.Y-seen, s.Y
				}
			}
		}
		if math.Abs(dx) >= still {
			l.v[0] = dx
		}
		if math.Abs(seen) >= still {
			l.v[1] = dy
			l.banded = math.Abs(dy) < still
		}
		if a.partial[k] {
			l.v = [2]float64{} // see respaced
		}
		l.seen, l.after, l.dom = l.v, seen, w.Y-u.Y
		a.leafOf[k] = len(a.leaves)
		a.leaves = append(a.leaves, l)
	}
}

// fits tells whether a region is about an element rather than about something
// small on top of it, or a large area around it.
func (a *analysis) fits(g *model.Region, r model.Rect) bool {
	q := g.Reference
	if q == nil {
		q = g.Target
	}
	return r.W*r.H <= 4*q.W*q.H+16
}

// effect is the displacement that an issue gives to a pair.
func (a *analysis) effect(i *issue, pair int) (e [2]float64) { return a.movement(i, pair, false) }

// movement is effect; whole counts the vertical movements also where the
// alignment of the screenshots takes them away.
func (a *analysis) movement(i *issue, pair int, whole bool) (e [2]float64) {
	for q := pair; q >= 0; q = a.rel[q].parent {
		if m, ok := i.moves[q]; ok {
			e[0] += m[0]
			if whole || a.reaches(q, pair) {
				e[1] += m[1]
			}
		}
	}
	return e
}

func positional(i *issue) bool {
	switch i.kind {
	case "spacing", "alignment", "size", "offset":
		return true
	}
	return false
}

// account decides which causes explain which pixels. Content and paint are
// facts read at a place that changed, so they only have to be possible there.
// Displacements are inferred, so they compete: at each step the candidate that
// accounts for most of what was seen is taken, and what it explains is no
// longer available to the others, which become its alternatives.
func (a *analysis) account() {
	a.observe()
	narrower := a.pageWidth()
	var facts, rivals, weak []*issue
	for _, i := range a.issues {
		switch {
		case i.kind == "offset":
			weak = append(weak, i)
		case i.kind == "box" && onlyFit(i):
			if a.unfit(i); len(i.places) > 0 {
				facts = append(facts, i)
			}
		case positional(i):
			rivals = append(rivals, i)
		case a.possible(i):
			facts = append(facts, i)
		}
	}
	a.issues = facts
	strips := map[int]bool{}
	for n, g := range a.Regions {
		if (g.Reference == nil) != (g.Target == nil) {
			strips[n] = true
		}
	}
	for _, i := range facts {
		a.take(i, strips)
	}
	lost := append(a.compete(a.cancelled(rivals), strips), weak...)
	for n := range a.leaves {
		if a.typed[a.leaves[n].pair] && !a.partial[a.leaves[n].pair] {
			a.leaves[n].v = [2]float64{} // its own typography places it
		}
	}
	for n := range a.leaves {
		// What no cause explains is as large as it is seen, not as it was before
		// the alignment of the screenshots.
		l := &a.leaves[n]
		if math.Abs(l.v[1]) < still {
			continue
		}
		if len(a.Bands) > 1 && a.follows(l.pair) {
			l.v[1] = 0
			continue
		}
		// The alignment is not exact: the causes above may explain the place in
		// the page where it does not.
		rest := l.dom
		for _, i := range a.issues {
			rest -= a.movement(i, l.pair, true)[1]
		}
		for _, v := range [...]float64{l.after, rest} {
			if math.Abs(l.v[1]) > math.Abs(v) {
				l.v[1] = v
			}
		}
		if math.Abs(l.v[1]) < still {
			l.v[1] = 0
		}
	}
	a.respaced()
	a.residual()
	a.resized()
	a.edged()
	if narrower != nil {
		a.issues = append(a.issues, narrower)
	}
	a.assignAlternatives(lost)
}

// compete takes displacements in order of how much they explain and returns
// the ones left out.
func (a *analysis) compete(rivals []*issue, strips map[int]bool) (lost []*issue) {
	left := slices.Clone(rivals)
	for len(left) > 0 {
		best, value := -1, 0.0
		for n, i := range left {
			if v := a.gain(i, strips) * i.confidence * i.confidence; v > value+1e-9 {
				best, value = n, v
			}
		}
		if best < 0 {
			break
		}
		i := left[best]
		left = slices.Delete(left, best, best+1)
		a.take(i, strips)
		a.issues = append(a.issues, i)
	}
	return left
}

// gain is the number of changed pixels that a displacement accounts for.
func (a *analysis) gain(i *issue, strips map[int]bool) float64 {
	total := 0.0
	for n := range a.leaves {
		l := &a.leaves[n]
		if len(l.regions) == 0 {
			continue
		}
		e := a.effect(i, l.pair)
		for x := range 2 {
			before := math.Abs(l.v[x])
			switch less := before - math.Abs(l.v[x]-e[x]); {
			case x == 1 && before < still && math.Abs(l.dom-e[1]) < eps:
				// It did move in the page, by as much; the screenshots are aligned.
			case before < still && math.Abs(e[x]) >= eps && math.Abs(l.seen[x]) < still && !l.banded:
				total -= l.pixels / 4 // it would move something that did not
			case less >= max(0.5, before/2-0.01):
				total += l.pixels*less/before + 1
			}
		}
	}
	for n := range strips {
		if strips[n] && i.vertical && slices.Contains(i.regions, n) {
			total += float64(a.Regions[n].ChangedPixels) + 1
		}
	}
	if i.kind == "size" {
		total += a.edges(i)
	}
	return total
}

// edges is the changed pixels on a box that is painted and has another size.
func (a *analysis) edges(i *issue) float64 {
	k, ok := a.Match.TgtTo[i.owners[0]]
	if !ok {
		return 0
	}
	if r, t := a.nodes(k); r.Image == "" && t.Image == "" && !(stands(a.Ref, a.Match.Pairs[k].Ref) && stands(a.Tgt, a.Match.Pairs[k].Tgt)) {
		return 0 // nobody sees where it ends
	}
	n, ok := a.leafOf[k]
	if !ok || len(a.leaves[n].regions) == 0 {
		return 0
	}
	return a.leaves[n].pixels + 1
}

// take accepts an issue: what it explains is subtracted, and its regions are
// the ones where that was seen.
func (a *analysis) take(i *issue, strips map[int]bool) {
	var regions []int
	pixels := 0.0
	for n := range a.leaves {
		l := &a.leaves[n]
		if len(l.regions) == 0 {
			continue
		}
		e, helped := a.effect(i, l.pair), false
		for x := range 2 {
			before := math.Abs(l.v[x])
			if before-math.Abs(l.v[x]-e[x]) >= max(0.5, before/2-0.01) {
				l.v[x] -= e[x]
				helped = true
				i.travel = max(i.travel, math.Abs(l.seen[x]))
			}
		}
		if helped {
			regions = append(regions, l.regions...)
			pixels += l.pixels
			i.leaves = append(i.leaves, n)
		}
	}
	for n := range a.Regions {
		if strips[n] && i.vertical && slices.Contains(i.regions, n) {
			regions = append(regions, n)
			pixels += float64(a.Regions[n].ChangedPixels)
		}
	}
	if !positional(i) {
		// What it paints itself, then what it moves.
		var refs, tgts []model.Rect
		for _, p := range i.places {
			if p.ref >= 0 {
				refs = append(refs, a.Ref.Nodes[p.ref].Rect)
			}
			if p.tgt >= 0 {
				tgts = append(tgts, a.Tgt.Nodes[p.tgt].Rect)
			}
		}
		own, amount := a.touched(refs, tgts)
		if i.moves != nil && len(own) > 0 {
			i.regions, i.pixels = append(own, regions...), amount
		}
		return
	}
	if i.kind == "size" && a.edges(i) > 0 {
		l := a.leaves[a.leafOf[a.Match.TgtTo[i.owners[0]]]]
		regions = append(regions, l.regions...)
		pixels += l.pixels
	}
	i.regions, i.pixels = regions, max(1, int(pixels))
}

// possible tells whether a difference of content or paint can produce what the
// pixels show, and drops the places where it cannot.
func (a *analysis) possible(i *issue) bool {
	if i.kind == "one-sided" || i.kind == "arrangement" || i.kind == "tracks" || i.kind == "wrapper" || i.kind == "part" {
		if i.kind == "arrangement" || i.kind == "tracks" {
			a.settled(i)
		}
		return true
	}
	places := slices.DeleteFunc(slices.Clone(i.places), func(p place) bool {
		k, ok := a.Match.TgtTo[p.tgt]
		if !ok {
			return false
		}
		n, ok := a.leafOf[k]
		if !ok || a.leaves[n].main < 0 {
			return false
		}
		s := a.Regions[a.leaves[n].main].Shift
		return s != nil && s.Residual <= movedOnly && !slices.ContainsFunc(i.changes, func(c change) bool {
			return displaces[c.prop] && !(c.prop == "transform" && turned(c.ref, c.tgt))
		})
	})
	if len(places) == 0 {
		return false
	}
	a.narrow(i, places)
	return len(i.regions) > 0
}

// displaces lists the style properties whose only effect can be a movement.
var displaces = map[string]bool{
	"line-height": true, "text-align": true, "text-indent": true, "transform": true, "translate": true, "vertical-align": true, "white-space": true,
}

// settled marks everything in a container that lays its content out in
// another way as explained by that.
func (a *analysis) settled(i *issue) {
	for n := range a.leaves {
		if l := &a.leaves[n]; inside(a.Tgt, i.places[0].tgt, a.Match.Pairs[l.pair].Tgt) {
			l.v = [2]float64{}
		}
	}
}

// assignAlternatives keeps the candidates that lost next to the cause that won
// their pixels.
func (a *analysis) assignAlternatives(lost []*issue) {
	for _, i := range a.issues {
		if i.kind == "size" {
			for _, c := range a.fitted {
				if c.places[0] == i.places[0] && len(i.alternatives) < alternatives {
					i.alternatives = append(i.alternatives, c)
				}
			}
		}
	}
	slices.SortStableFunc(lost, func(x, y *issue) int { return cmp.Compare(y.confidence, x.confidence) })
	for _, c := range lost {
		if !slices.ContainsFunc(c.changes, func(c change) bool { return c.fix != "" }) || len(c.owners) == 0 {
			continue
		}
		var winner *issue
		most := 0.0
		for _, i := range a.issues {
			if !positional(i) || len(i.alternatives) >= alternatives || len(i.owners) > 0 && i.owners[0] == c.owners[0] && sameChanges(i, c) {
				continue
			}
			common := 0.0
			for _, n := range i.leaves {
				l := &a.leaves[n]
				e := a.effect(c, l.pair)
				// The same direction as what was seen, or it cannot be the cause.
				if e[0]*l.seen[0] >= eps*eps/2 || e[1]*l.seen[1] >= eps*eps/2 {
					common += l.pixels + 1
				}
			}
			if common > most {
				winner, most = i, common
			}
		}
		if winner != nil {
			winner.alternatives = append(winner.alternatives, c)
		}
	}
}

func sameChanges(x, y *issue) bool {
	return slices.EqualFunc(x.changes, y.changes, func(c, d change) bool { return c.prop == d.prop && c.fix == d.fix })
}

// residual explains the displacements that no single candidate produces. The
// markup of the two pages can add up space in different ways and end within a
// pixel or two; then what counts is the net movement of what is visible, and
// the correction is computed for the space right before it in the target.
func (a *analysis) residual() {
	type block struct {
		node   int // topmost target element that moved as one
		axis   int
		v      float64
		leaves []int
	}
	var blocks []*block
	for n := range a.leaves {
		l := &a.leaves[n]
		if len(l.regions) == 0 || l.banded || a.partial[l.pair] {
			continue
		}
		for x := range 2 {
			if math.Abs(l.v[x]) < still {
				continue
			}
			top := a.together(n, x)
			if top < 0 {
				continue
			}
			old := slices.IndexFunc(blocks, func(b *block) bool { return b.node == top && b.axis == x && math.Abs(b.v-l.v[x]) <= 0.6 })
			if old < 0 {
				blocks = append(blocks, &block{node: top, axis: x, v: l.v[x]})
				old = len(blocks) - 1
			}
			blocks[old].leaves = append(blocks[old].leaves, n)
		}
	}
	// Where something moved away from what is before it, the space between the
	// two is to blame, and everything else on that line follows.
	axes := [...]axis{horizontal, vertical}
	parted := func(b *block) int {
		if _, moved, ok := a.neighbour(b.node, axes[b.axis], false); ok && math.Abs(b.v-moved) >= eps {
			return 0
		}
		return 1
	}
	order := map[*block]int{}
	for _, b := range blocks {
		order[b] = parted(b)
	}
	slices.SortStableFunc(blocks, func(x, y *block) int { return cmp.Compare(order[x], order[y]) })
	var small *issue
	first := map[string]*issue{}
	line := map[string]*issue{}
	for _, b := range blocks {
		i := &issue{kind: "spacing", category: model.CategorySpacing, where: "at", ownerRef: -1, confidence: 0.55, leaves: b.leaves}
		seen := map[int]bool{}
		for _, n := range b.leaves {
			l := &a.leaves[n]
			p := a.Match.Pairs[l.pair]
			if len(i.places) == 0 {
				i.places, i.score = []place{{p.Ref, p.Tgt}}, p.Score
			}
			for _, r := range l.regions {
				if !seen[r] {
					seen[r] = true
					i.regions = append(i.regions, r)
				}
			}
			i.pixels += max(1, int(l.pixels))
		}
		i.travel = math.Abs(b.v)
		if a.attach(b.leaves[0], i) {
			continue
		}
		if i.travel < eps {
			if small == nil {
				small = i
				i.kind, i.category, i.title = "subpixel", model.CategoryLayout, "Position differs by less than a pixel"
				i.summary = "The element is displaced by a fraction of a pixel, which changes how its edges are smoothed."
				i.noFix = "Nothing to correct unless the pages must match to the pixel."
				a.issues = append(a.issues, i)
			} else {
				a.absorb(small, i)
			}
			continue
		}
		on := fmt.Sprint(a.Tgt.Nodes[b.node].Parent, b.axis)
		if old := line[on]; old != nil && order[b] == 1 {
			a.absorb(old, i)
			continue
		}
		if l := &a.leaves[b.leaves[0]]; b.axis == 1 {
			if r, t := a.nodes(l.pair); showsOwnText(t) && math.Abs(t.Rect.Y-match.TargetY(a.Bands, r.Rect.Y)) < still {
				b.node = a.Match.Pairs[l.pair].Tgt // moved inside its field
			}
		}
		fixed := a.correct(i, b.node, axes[b.axis], b.v)
		if fixed && len(i.changes) > 0 {
			// A value far larger than the movement answers another question.
			now, ok1 := cssdiff.Px(i.changes[0].tgt)
			then, ok2 := cssdiff.Px(i.changes[0].fix)
			if ok1 && ok2 && (math.Abs(then-now) > 3*math.Abs(b.v)+4 || !a.measured(i)) {
				fixed = false
				i.kind, i.category, i.title, i.confidence = "offset", model.CategoryLayout, "Position differs", 0.3
				i.changes, i.owners, i.alternatives, i.evidence, i.ownerRef = nil, nil, nil, nil, -1
				i.summary, i.noFix = "The element is in another place, and no single space around it explains by how much.", "No fix is proposed."
			}
		}
		if fixed && order[b] == 0 && !axes[b.axis].vertical {
			line[on] = i
		}
		dir := [...]string{"horizontally", "vertically"}[b.axis]
		i.evidence = append([]string{fmt.Sprintf("%s is seen %s %s from its place in the reference", label(a.Tgt, i.places[0].tgt), signed(math.Round(b.v*10)/10), dir)}, i.evidence...)
		if !fixed {
			twin := slices.IndexFunc(a.issues, func(o *issue) bool {
				return o.kind == "offset" && o.axis == b.axis+1 && math.Abs(o.travel-i.travel) < still && a.alikeLeaves(o.leaves[0], b.leaves[0])
			})
			if i.axis = b.axis + 1; twin >= 0 {
				a.absorb(a.issues[twin], i)
				continue
			}
		}
		// A gap moves everything after it: say it once.
		if len(i.owners) > 0 {
			key := fmt.Sprint(i.owners[0], i.changes[0].prop)
			if old := first[key]; old != nil {
				a.absorb(old, i)
				continue
			}
			first[key] = i
		}
		a.issues = append(a.issues, i)
	}
}

// resized gives the regions where a painted box only has another size to the
// accepted cause that changed the space around it.
func (a *analysis) resized() {
	known := map[int]bool{}
	for _, i := range a.issues {
		for _, r := range i.regions {
			known[r] = true
		}
	}
	for n := range a.leaves {
		l := &a.leaves[n]
		if v := a.rel[l.pair]; v.parent < 0 || math.Abs(v.dw) < eps && math.Abs(v.dh) < eps {
			continue
		}
		open := slices.DeleteFunc(slices.Clone(l.regions), func(r int) bool { return known[r] })
		if len(open) == 0 {
			continue
		}
		for _, i := range a.issues {
			if len(i.leaves) == 0 && !slices.Contains(i.owners, a.Match.Pairs[l.pair].Tgt) {
				continue
			}
			up := a.Match.Pairs[a.rel[l.pair].parent].Tgt
			if slices.ContainsFunc(i.leaves, func(m int) bool { return inside(a.Tgt, up, a.Match.Pairs[a.leaves[m].pair].Tgt) }) ||
				slices.ContainsFunc(i.owners, func(o int) bool { return inside(a.Tgt, a.Match.Pairs[l.pair].Tgt, o) }) {
				i.regions = append(i.regions, open...)
				for _, r := range open {
					known[r] = true
					i.pixels += a.Regions[r].ChangedPixels
				}
				break
			}
		}
	}
}

// absorb adds the pixels and the places of an issue to one with the same cause.
func (a *analysis) absorb(to, i *issue) {
	for _, p := range i.places {
		if !slices.Contains(to.places, p) {
			to.places = append(to.places, p)
		}
	}
	to.regions, to.leaves = append(to.regions, i.regions...), append(to.leaves, i.leaves...)
	to.pixels += i.pixels
	to.travel = max(to.travel, i.travel)
}

// attach gives the displacement of an element to an accepted issue that
// resizes something beside it: a centred or aligned group moves as a whole.
func (a *analysis) attach(n int, moved *issue) bool {
	up := a.leaves[n].pair
	for range 3 {
		if up < 0 {
			return false
		}
		for _, i := range a.issues {
			if i.kind != "text" && i.kind != "size" && i.kind != "one-sided" && i.kind != "content" {
				continue
			}
			for _, p := range i.places {
				resized := false
				if k, ok := a.Match.TgtTo[p.tgt]; ok && p.ref >= 0 {
					resized = math.Abs(a.rel[k].dw) >= eps || math.Abs(a.rel[k].dh) >= eps
				} else {
					resized = i.kind == "one-sided"
				}
				q := a.Match.Pairs[up]
				if resized && (p.tgt >= 0 && inside(a.Tgt, q.Tgt, p.tgt) || p.tgt < 0 && inside(a.Ref, q.Ref, p.ref)) {
					i.regions, i.leaves = append(i.regions, moved.regions...), append(i.leaves, moved.leaves...)
					return true
				}
			}
		}
		up = a.rel[up].parent
		if up >= 0 && a.Match.Pairs[up].Tgt <= 1 {
			return false
		}
	}
	return false
}

// together climbs from a leaf to the topmost element of the target whose
// visible content all moved by the same amount.
func (a *analysis) together(n, x int) int {
	v := a.leaves[n].v[x]
	top := element(a.Tgt, a.Match.Pairs[a.leaves[n].pair].Tgt)
	for top >= 0 {
		q := a.Tgt.Nodes[top].Parent
		if q < 0 || a.Tgt.Nodes[q].Tag == "body" || a.Tgt.Nodes[q].Tag == "html" {
			break
		}
		same := true
		for m := range a.leaves {
			o := &a.leaves[m]
			if t := a.Match.Pairs[o.pair].Tgt; inside(a.Tgt, q, t) && !a.partial[o.pair] && (math.Abs(o.v[x]-v) > 0.6 || math.Abs(o.seen[x]-a.leaves[n].seen[x]) > 0.6) {
				same = false
				break
			}
		}
		if !same {
			break
		}
		top = q
	}
	return top
}

// neighbour is the visible sibling next to an element of the target on an
// axis, and how much it moved.
func (a *analysis) neighbour(i int, x axis, after bool) (node int, v float64, ok bool) {
	me := a.Tgt.Nodes[i].Rect
	best := math.Inf(1)
	node = -1
	for _, s := range a.tgtKid[max(a.Tgt.Nodes[i].Parent, 0)] {
		n := &a.Tgt.Nodes[s]
		if s == i || !n.Visible || n.Rect.W*n.Rect.H == 0 || !sameRow(x, n.Rect, me) {
			continue
		}
		d := x.pos(me) - x.far(n.Rect)
		if after {
			d = x.pos(n.Rect) - x.far(me)
		}
		if d >= -1 && d < best {
			node, best = s, d
		}
	}
	if node < 0 {
		return -1, 0, false
	}
	at := 0
	if x.vertical {
		at = 1
	}
	near := math.Inf(1)
	for m := range a.leaves {
		l := &a.leaves[m]
		if t := a.Match.Pairs[l.pair].Tgt; inside(a.Tgt, node, t) && !a.partial[l.pair] {
			d := x.pos(me) - x.far(a.Tgt.Nodes[t].Rect)
			if after {
				d = x.pos(a.Tgt.Nodes[t].Rect) - x.far(me)
			}
			if d < near {
				near, v = d, l.seen[at]
			}
		}
	}
	return node, v, true
}

// correct finds the declarations of the target that put a displaced element
// back, given that it is v too far along an axis. The first one goes in the
// issue, the others become its alternatives. It returns false when nothing
// before the element can be told to be at fault.
func (a *analysis) correct(i *issue, node int, x axis, v float64) bool {
	nodes := a.Tgt.Nodes
	up := nodes[node].Parent
	var found []*issue
	propose := func(owner int, prop string, now, want float64) {
		want = math.Round(want*10) / 10
		if want < 0 || len(found) > alternatives {
			return
		}
		c := &issue{kind: "spacing", owners: []int{owner}, ownerRef: -1, confidence: 0.55, signature: signature(a.Tgt, owner)}
		c.changes = []change{{prop: prop, ref: px(want), tgt: px(now), fix: px(want), visual: true}}
		if k, ok := a.Match.TgtTo[owner]; ok {
			c.ownerRef = a.Match.Pairs[k].Ref
		}
		c.title, c.category = describe(c.changes)
		c.summary = fmt.Sprintf("The spaces around the element add up to another distance than in the reference: with %s of %s instead of %s on %s it is in the same place.", px(want), prop, px(now), shortName(&nodes[owner]))
		found = append(found, c)
	}
	take := func(c *issue) {
		i.kind, i.owners, i.ownerRef, i.changes, i.title, i.category, i.summary, i.signature = c.kind, c.owners, c.ownerRef, c.changes, c.title, c.category, c.summary, c.signature
	}
	// A control places its text with its own padding.
	if n := &nodes[node]; showsOwnText(n) {
		if k, ok := a.Match.TgtTo[node]; ok && a.insideControl(i, k, x) {
			return true
		}
	}
	if up < 0 {
		return false
	}
	// Out of the flow, its own offsets place it.
	for q, steps := node, 0; q >= 0 && steps < 3; q, steps = nodes[q].Parent, steps+1 {
		if s := nodes[q].Style; s["position"] == "absolute" || s["position"] == "fixed" {
			if now, ok := cssdiff.Px(s[x.start]); ok {
				propose(q, x.start, now, now-v)
			}
			break
		}
	}
	block := !inlineBox(&nodes[node])
	margin := func(side string) float64 { return length(&nodes[node], "margin-"+side) }
	_, moved, before := a.neighbour(node, x, false)
	_, after, behind := a.neighbour(node, x, true)
	box := &nodes[up]
	flex := strings.HasSuffix(box.Style["display"], "flex") && strings.HasPrefix(box.Style["flex-direction"], "column") == x.vertical
	gap, _ := cssdiff.Px(box.Style[x.gap])
	end := x.far(box.Rect) - length(box, "padding-"+x.end) - length(box, "border-"+x.end+"-width")
	last := !behind && math.Abs(end-x.far(nodes[node].Rect)-margin(x.end)) <= 1
	fixed := a.stays(up, x)
	if last && fixed && block && v > 0 {
		// It rests on the end of its container, which did not move.
		propose(node, "margin-"+x.end, margin(x.end), margin(x.end)+v)
		p := length(box, "padding-"+x.end)
		propose(up, "padding-"+x.end, p, p+v)
	}
	if before && math.Abs(v-moved) >= still {
		if flex && gap > 0 {
			propose(up, x.gap, gap, gap-(v-moved))
		}
		if block {
			propose(node, "margin-"+x.start, margin(x.start), margin(x.start)-(v-moved))
		}
	} else if behind && math.Abs(after-v) >= still {
		// Attached to what follows: the space between them is off.
		if flex && gap > 0 {
			propose(up, x.gap, gap, gap+v-after)
		}
		if block {
			propose(node, "margin-"+x.end, margin(x.end), margin(x.end)+v-after)
		}
	}
	if x.vertical && a.centred(i, node, up, v) {
		i.alternatives = found[:min(len(found), alternatives)]
		return true
	}
	if !before {
		if block {
			propose(node, "margin-"+x.start, margin(x.start), margin(x.start)-v)
		}
		p := length(box, "padding-"+x.start)
		if p > 0 {
			propose(up, "padding-"+x.start, p, p-v)
		}
	}
	if len(found) == 0 {
		i.kind, i.category, i.title, i.confidence, i.where = "offset", model.CategoryLayout, "Position differs", 0.3, "on"
		i.summary = fmt.Sprintf("The element is displaced by %s and no single property of the target accounts for it.", signed(math.Round(v*10)/10))
		i.noFix = "The computed styles do not show what to change."
		return false
	}
	take(found[0])
	i.alternatives = found[1:min(len(found), alternatives+1)]
	return true
}

// stays tells whether the end of a container of the target is where it is in
// the reference.
func (a *analysis) stays(i int, x axis) bool {
	k, ok := a.Match.TgtTo[i]
	if !ok {
		return false
	}
	r, t := a.nodes(k)
	if x.vertical {
		return math.Abs(t.Rect.Y+t.Rect.H-match.TargetY(a.Bands, r.Rect.Y+r.Rect.H)) < still
	}
	return math.Abs(x.far(t.Rect)-x.far(r.Rect)) < still
}

// centred proposes to centre an item of a row, when that is where it should be.
func (a *analysis) centred(i *issue, node, up int, v float64) bool {
	n, p := &a.Tgt.Nodes[node], &a.Tgt.Nodes[up]
	if !strings.HasSuffix(p.Style["display"], "flex") || strings.HasPrefix(p.Style["flex-direction"], "column") || inlineBox(p) {
		return false
	}
	top, bottom := p.Rect.Y+length(p, "padding-top")+length(p, "border-top-width"), p.Rect.Y+p.Rect.H-length(p, "padding-bottom")-length(p, "border-bottom-width")
	if math.Abs(top+(bottom-top-n.Rect.H)/2-(n.Rect.Y-v)) > 0.6 {
		return false
	}
	was := n.Style["align-self"]
	i.kind = "alignment"
	i.owners = []int{node}
	i.changes = []change{{prop: "align-self", ref: "center", tgt: was, fix: "center", visual: true}}
	i.title, i.category = describe(i.changes)
	i.signature = signature(a.Tgt, node)
	i.summary = "In the reference the element is in the middle of its line; in the target it is not."
	return true
}

// insideControl explains the text of a field that is displaced inside its box.
func (a *analysis) insideControl(i *issue, k int, x axis) bool {
	r, t := a.nodes(k)
	if math.Abs(x.pos(t.Rect)-x.pos(r.Rect)) >= still && !x.vertical {
		return false
	}
	for _, prop := range [...]string{"padding-" + x.start, "padding-" + x.end, "line-height"} {
		if u, v := r.Style[prop], t.Style[prop]; u != v && (x.vertical || prop != "line-height") {
			i.changes = append(i.changes, change{prop: prop, ref: u, tgt: v, fix: u, visual: true})
		}
	}
	if len(i.changes) == 0 {
		return false
	}
	p := a.Match.Pairs[k]
	i.owners, i.ownerRef, i.signature = []int{p.Tgt}, p.Ref, signature(a.Tgt, p.Tgt)
	i.title, i.category = "Text is placed differently inside the field", model.CategorySpacing
	i.summary = "The text inside the field is not at the same height: the space inside its box differs."
	return true
}

func onlyFit(i *issue) bool {
	return !slices.ContainsFunc(i.changes, func(c change) bool { return c.visual && !strings.HasPrefix(c.prop, "object-") })
}

// unfit sets apart the images whose fit is not needed to explain the pixels:
// the box has another size, or the picture is just encoded again.
func (a *analysis) unfit(i *issue) {
	var keep []place
	for _, p := range i.places {
		k := a.Match.TgtTo[p.tgt]
		v := a.rel[k]
		if math.Abs(v.dw) >= eps || math.Abs(v.dh) >= eps {
			c := *i
			c.places, c.owners = []place{p}, []int{element(a.Tgt, p.tgt)}
			a.fitted = append(a.fitted, &c)
		} else if !slices.ContainsFunc(a.Regions, func(g model.Region) bool { return g.Soft && a.share(&g, k) >= 0.5 }) &&
			slices.ContainsFunc(a.Regions, func(g model.Region) bool { return a.share(&g, k) >= 0.5 && a.fits(&g, a.Tgt.Nodes[p.tgt].Rect) }) {
			keep = append(keep, p)
		}
	}
	a.narrow(i, keep)
}

// narrow keeps some places of an issue about style.
func (a *analysis) narrow(i *issue, places []place) {
	if len(places) == len(i.places) {
		return
	}
	var refs, tgts []model.Rect
	i.places, i.owners = places, nil
	for _, p := range places {
		refs, tgts = append(refs, a.Ref.Nodes[p.ref].Rect), append(tgts, a.Tgt.Nodes[p.tgt].Rect)
		if o := element(a.Tgt, p.tgt); i.kind != "content" && !slices.Contains(i.owners, o) {
			i.owners = append(i.owners, o)
		}
	}
	i.regions, i.pixels = a.touched(refs, tgts)
}

// respaced explains a text cut into pieces on one page only: the pieces are
// kept apart by a gap where the other page has a space.
func (a *analysis) respaced() {
	done := map[int]bool{}
	first := map[string]*issue{}
	for k := range a.Match.Pairs {
		up := a.rel[k].parent
		if !a.partial[k] || up < 0 || done[up] {
			continue
		}
		done[up] = true
		q := a.Match.Pairs[up]
		if squeeze(textOf(a.Ref, q.Ref)) != squeeze(textOf(a.Tgt, q.Tgt)) {
			continue
		}
		var ref, tgt *model.Rect
		var pieces []int
		one := true
		collect := func(p *model.Page, top int, all **model.Rect, list *[]int) {
			for j := top + 1; j < len(p.Nodes) && inside(p, top, j); j++ {
				n := &p.Nodes[j]
				if n.Kind != model.KindText || !n.Visible || clean(n.Text) == "" {
					continue
				}
				one = one && len(n.LineRects) <= 1 && (*all == nil || sameRow(horizontal, **all, n.Rect))
				*all = union(*all, &n.Rect)
				if list != nil {
					*list = append(*list, j)
				}
			}
		}
		collect(a.Ref, q.Ref, &ref, nil)
		collect(a.Tgt, q.Tgt, &tgt, &pieces)
		if !one || ref == nil || tgt == nil || len(pieces) < 2 {
			continue
		}
		regions, pixels := a.touched([]model.Rect{*ref}, []model.Rect{*tgt})
		by := tgt.W - ref.W
		if len(regions) == 0 || math.Abs(by) < eps {
			continue
		}
		row := pieces[0]
		for !inside(a.Tgt, row, pieces[len(pieces)-1]) {
			row = a.Tgt.Nodes[row].Parent
		}
		n := &a.Tgt.Nodes[row]
		i := &issue{
			kind: "words", where: "in", category: model.CategorySpacing, title: "Space between the words differs", ownerRef: -1, confidence: 0.45,
			places: []place{{q.Ref, q.Tgt}}, regions: regions, pixels: pixels, travel: math.Abs(by), score: q.Score, signature: signature(a.Tgt, row),
			summary: "The text is made of several elements in the target and the distance between them is not that of a space.",
			evidence: []string{fmt.Sprintf("the text is %s wide in the target and %s in the reference", px(tgt.W), px(ref.W)),
				fmt.Sprintf("the target has it in %d pieces", len(pieces))},
		}
		if g, ok := cssdiff.Px(n.Style["column-gap"]); ok && g > 0 && strings.HasSuffix(n.Style["display"], "flex") && g-by/float64(len(pieces)-1) >= 0 {
			want := math.Round((g-by/float64(len(pieces)-1))*2) / 2
			i.confidence = 0.75
			i.owners = []int{row}
			i.changes = []change{{prop: "column-gap", ref: px(want), tgt: px(g), fix: px(want), visual: true}}
		} else {
			i.noFix = "Put a space between them, or remove the padding or the margin that stands for it."
		}
		key := fmt.Sprint(i.signature, i.changes)
		if old := first[key]; old != nil {
			a.absorb(old, i)
			old.owners = append(old.owners, i.owners...)
			continue
		}
		first[key] = i
		a.issues = append(a.issues, i)
	}
}

// squeeze removes every space, since pieces of a text have none between them.
func squeeze(s string) string { return strings.Join(strings.Fields(s), "") }

// alikeLeaves tells whether two leaves are of one kind and size.
func (a *analysis) alikeLeaves(n, m int) bool {
	_, x := a.nodes(a.leaves[n].pair)
	_, y := a.nodes(a.leaves[m].pair)
	return x.Kind == y.Kind && x.Tag == y.Tag && math.Abs(x.Rect.H-y.Rect.H) < 1 && (x.Kind == model.KindText || math.Abs(x.Rect.W-y.Rect.W) < 1)
}

// edged explains thin regions along the edge of boxes whose shadow is written
// in another way: a hairline is all that shows of it.
func (a *analysis) edged() {
	known := map[int]bool{}
	for _, i := range a.issues {
		for _, r := range i.regions {
			known[r] = true
		}
	}
	first := map[string]*issue{}
	for n := range a.Regions {
		g := &a.Regions[n]
		if known[n] || g.Reference == nil || g.Target == nil || math.Min(g.Target.W, g.Target.H) > 3 {
			continue
		}
		for k, p := range a.Match.Pairs {
			r, t := a.nodes(k)
			u, v := r.Style["box-shadow"], t.Style["box-shadow"]
			if r.Kind != model.KindElement || t.Kind != model.KindElement || u == v || u == "" || v == "" ||
				!contains(grow(t.Rect, 4), *g.Target) || contains(grow(t.Rect, -2), *g.Target) ||
				2*math.Max(g.Target.W, g.Target.H) < math.Min(t.Rect.W, t.Rect.H) {
				continue
			}
			i := &issue{
				kind: "box", where: "on", places: []place{{p.Ref, p.Tgt}}, owners: []int{p.Tgt}, ownerRef: p.Ref, score: p.Score, confidence: 0.5, regions: []int{n}, pixels: g.ChangedPixels,
				changes: []change{{prop: "box-shadow", ref: u, tgt: v, fix: u, visual: true}}, signature: signature(a.Tgt, p.Tgt), contrast: 0.01,
				evidence: []string{"a line " + px(math.Min(g.Target.W, g.Target.H)) + " thick differs along the edge of the box"},
			}
			i.title, i.category = describe(i.changes)
			key := i.changes[0].key()
			if old := first[key]; old != nil {
				a.absorb(old, i)
				old.owners = append(old.owners, p.Tgt)
			} else {
				first[key] = i
				a.issues = append(a.issues, i)
			}
			break
		}
	}
}

// measured tells whether the values that an issue proposes are those of the
// reference. A value worked out from the place of things is only good for an
// element that the reference does not have, and when it looks written by hand.
func (a *analysis) measured(i *issue) bool {
	for _, o := range i.owners {
		k, ok := a.Match.TgtTo[o]
		for _, c := range i.changes {
			want, isPx := cssdiff.Px(c.fix)
			if !isPx {
				continue
			}
			if ok {
				if v, known := cssdiff.Px(a.Ref.Nodes[a.Match.Pairs[k].Ref].Style[c.prop]); !known || math.Abs(v-want) > 1 {
					return false
				}
			} else if math.Abs(want-math.Round(want)) > 0.1 {
				return false
			}
		}
	}
	return true
}

// cancelled leaves out the pairs of candidates, one inside the other, that
// undo each other: the same space written on another element.
func (a *analysis) cancelled(rivals []*issue) []*issue {
	gone := map[*issue]bool{}
	for n, x := range rivals {
		for _, y := range rivals[n+1:] {
			if gone[x] || gone[y] || len(x.places) != len(y.places) || !a.nested(x, y) {
				continue
			}
			some, all := false, true
			for m := range a.leaves {
				u, v := a.effect(x, a.leaves[m].pair), a.effect(y, a.leaves[m].pair)
				if all = math.Abs(u[0]+v[0]) < 0.5 && math.Abs(u[1]+v[1]) < 0.5; !all {
					break
				}
				some = some || math.Abs(u[0]) >= eps || math.Abs(u[1]) >= eps
			}
			if some && all {
				gone[x], gone[y] = true, true
			}
		}
	}
	return slices.DeleteFunc(rivals, func(i *issue) bool { return gone[i] })
}

// nested tells whether the first place of an issue is close above that of the
// other in the target.
func (a *analysis) nested(x, y *issue) bool {
	p, q := x.places[0].tgt, y.places[0].tgt
	if p < 0 || q < 0 {
		return false
	}
	if p > q {
		p, q = q, p
	}
	for n := 0; n < 4 && q >= 0; n, q = n+1, a.Tgt.Nodes[q].Parent {
		if p == q {
			return true
		}
	}
	return false
}

// pageWidth finds a page that is laid out in another width, as when only one of
// the two has a scroll bar that takes space. What is centred moves by half the
// difference and what is on the right by all of it: one cause for all of them.
func (a *analysis) pageWidth() *issue {
	for k, p := range a.Match.Pairs {
		r, t := a.nodes(k)
		if t.Tag != "body" && t.Tag != "html" || r.Tag != t.Tag {
			continue
		}
		d := (t.Rect.X + t.Rect.W) - (r.Rect.X + r.Rect.W)
		if math.Abs(d) < 2 || math.Abs(d) > 40 || math.Abs(t.Rect.X-r.Rect.X) >= eps {
			continue
		}
		i := &issue{
			kind: "page", category: model.CategoryLayout, title: "Width differs", where: "on", places: []place{{p.Ref, p.Tgt}}, ownerRef: -1,
			confidence: 0.8, summary: fmt.Sprintf("The target has %s of width and the reference %s.", px(t.Rect.W), px(r.Rect.W)),
			noFix: "Look for a scroll bar that takes space on one page only, or for a space at the side of the page.",
		}
		pixels := 0.0
		for n := range a.leaves {
			l := &a.leaves[n]
			for _, share := range [...]float64{1, 0.5} {
				if math.Abs(l.v[0]-d*share) <= 0.6 {
					l.v[0], i.travel = 0, math.Max(i.travel, math.Abs(d*share))
					i.leaves, i.regions = append(i.leaves, n), append(i.regions, l.regions...)
					pixels += l.pixels
					break
				}
			}
		}
		if len(i.leaves) < 3 {
			return nil
		}
		i.pixels = int(pixels)
		i.evidence = []string{
			fmt.Sprintf("the page is %s wide instead of %s", px(t.Rect.W), px(r.Rect.W)),
			fmt.Sprintf("%d visible elements move by %s or by half of it", len(i.leaves), signed(d)),
		}
		return i
	}
	return nil
}

// follows tells whether an element, with the ones around it, keeps its distance
// from what comes before it: then it only moved with the content above.
func (a *analysis) follows(k int) bool {
	some := false
	for q := k; q >= 0; q = a.rel[q].parent {
		v := a.rel[q]
		if math.Abs(v.dy) < eps {
			continue
		}
		if v.parent < 0 {
			return false
		}
		top, best, end := a.Ref.Nodes[a.Match.Pairs[q].Ref].Rect.Y, math.Inf(-1), 0.0
		for _, o := range a.kids[v.parent] {
			r, _ := a.nodes(o)
			if bottom := r.Rect.Y + r.Rect.H; o != q && r.Visible && bottom <= top+1 && bottom > best {
				best, end = bottom, a.rel[o].dy+a.rel[o].dh
			}
		}
		if math.IsInf(best, -1) || math.Abs(end-v.dy) >= eps {
			return false
		}
		some = true
	}
	return some
}
