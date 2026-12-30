package analyze

import (
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

const suppressedMax = 500

// suppressed is a difference that is not reported on its own.
type suppressed struct {
	regions []int
	at      place
	by      *issue // the cause that explains it, nil when there is none
	reason  string
}

// suppress leaves the causes. From the outside in, what follows from a cause is
// folded into it with its pixels, and what nothing explains becomes one group
// for each section of the page.
func (a *analysis) suppress() {
	a.states()
	gone := map[*issue]bool{}
	fold := func(i, by *issue, reason string) {
		gone[i] = true
		a.hushed = append(a.hushed, suppressed{slices.Clone(i.regions), i.places[0], by, reason})
		if by != nil {
			by.regions, by.leaves = append(by.regions, i.regions...), append(by.leaves, i.leaves...)
		}
	}
	depth := func(i *issue) int {
		n := 0
		for q := i.places[0].tgt; q >= 0; q = a.Tgt.Nodes[q].Parent {
			n++
		}
		return n
	}
	outer := slices.Clone(a.issues)
	slices.SortStableFunc(outer, func(x, y *issue) int { return depth(x) - depth(y) })

	for _, c := range outer {
		if gone[c] {
			continue
		}
		for _, i := range outer {
			if i == c || gone[i] || i.unknown || !a.moves(i) {
				continue
			}
			switch {
			case c.kind == "page" && a.byWidth(c, i):
				fold(i, c, "It follows from the width of the page.")
			case (c.kind == "arrangement" || c.kind == "tracks") && a.within(c, i):
				fold(i, c, "The content of this element is laid out in another way, which places everything in it.")
			case onlyPlace(i) && c.kind != "page" && !onlyPlace(c) && a.within(c, i) && a.moves(c):
				fold(i, c, "It is a consequence of a difference of the element around it.")
			}
		}
	}
	// A place that no space explains is a consequence of something that has
	// the same pixels, or it is not explained.
	for _, i := range outer {
		if gone[i] || !onlyPlace(i) || i.kind == "subpixel" {
			continue
		}
		var by *issue
		for _, c := range outer {
			if c != i && !gone[c] && !onlyPlace(c) && !c.unknown && c.vertical && a.above(c, i) && (by == nil || c.pixels > by.pixels) {
				by = c
			}
		}
		if by != nil {
			fold(i, by, "The content above it has another height.")
		}
	}
	for n, x := range outer {
		for _, y := range outer[n+1:] {
			if !gone[x] && !gone[y] && a.undone(x, y) {
				const why = "The same space is on another element, one inside the other: the two differences cancel out."
				fold(x, nil, why)
				fold(y, nil, why)
			}
		}
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool { return gone[i] })
	clear(a.explained)
	for _, i := range a.issues {
		for _, r := range i.regions {
			a.explained[r] = true
		}
	}
	a.unexplained()
	a.bySection()
	clear(a.explained)
	for _, i := range a.issues {
		slices.Sort(i.regions)
		i.regions = slices.Compact(i.regions)
		for _, r := range i.regions {
			a.explained[r] = true
		}
	}
}

// undone tells whether two issues are one space that went from an element to
// one at its edge, with nothing drawn between the two.
func (a *analysis) undone(outer, inner *issue) bool {
	if len(outer.changes) != 1 || len(inner.changes) != 1 || len(outer.places) != len(inner.places) || outer.kind != "spacing" || inner.kind != "spacing" {
		return false
	}
	split := func(i *issue) (what, side string, d float64, ok bool) {
		c := i.changes[0]
		what, side, ok = strings.Cut(c.prop, "-")
		u, ok1 := cssdiff.Px(c.ref)
		v, ok2 := cssdiff.Px(c.tgt)
		return what, side, v - u, ok && ok1 && ok2 && (what == "margin" || what == "padding")
	}
	what, side, d, ok1 := split(outer)
	_, other, e, ok2 := split(inner)
	if !ok1 || !ok2 || side != other || math.Abs(d+e) > 0.5 {
		return false
	}
	at := func(n *model.Node, prop string) float64 { v, _ := cssdiff.Px(n.Style[prop]); return v }
	return !slices.ContainsFunc(inner.places, func(q place) bool {
		return !slices.ContainsFunc(outer.places, func(p place) bool {
			if p.tgt < 0 || q.tgt < 0 || p.ref < 0 || q.ref < 0 || p.tgt == q.tgt || !inside(a.Tgt, p.tgt, q.tgt) || !inside(a.Ref, p.ref, q.ref) {
				return false
			}
			for _, s := range [...]struct {
				p    *model.Page
				o, i int
			}{{a.Ref, p.ref, q.ref}, {a.Tgt, p.tgt, q.tgt}} {
				o, n := &s.p.Nodes[s.o], &s.p.Nodes[s.i]
				if cssdiff.PaintsBox(n) || what == "margin" && cssdiff.PaintsBox(o) {
					return false
				}
				space := at(o, "padding-"+side) + cssdiff.EdgeWidth(o, "border-"+side) + at(n, "margin-"+side)
				gap := 0.0
				switch side {
				case "top":
					gap = n.Rect.Y - o.Rect.Y
				case "bottom":
					gap = o.Rect.Y + o.Rect.H - n.Rect.Y - n.Rect.H
				case "left":
					gap = n.Rect.X - o.Rect.X
				case "right":
					gap = o.Rect.X + o.Rect.W - n.Rect.X - n.Rect.W
				}
				if math.Abs(gap-space) > 1 {
					return false
				}
			}
			return true
		})
	})
}

// moves tells whether an issue is only about place, space or size.
func (a *analysis) moves(i *issue) bool {
	switch i.kind {
	case "spacing", "size", "alignment", "offset", "subpixel", "arrangement", "tracks":
		return true
	}
	return false
}

// onlyPlace tells whether an issue names no declaration.
func onlyPlace(i *issue) bool {
	return (i.kind == "offset" || i.kind == "subpixel") && len(i.changes) == 0
}

// within tells whether every place of an issue is inside a place of another.
func (a *analysis) within(c, i *issue) bool {
	return !slices.ContainsFunc(i.places, func(p place) bool {
		return !slices.ContainsFunc(c.places, func(q place) bool {
			return p.tgt >= 0 && q.tgt >= 0 && p.tgt != q.tgt && inside(a.Tgt, q.tgt, p.tgt) || p.ref >= 0 && q.ref >= 0 && p.ref != q.ref && inside(a.Ref, q.ref, p.ref)
		})
	})
}

// above tells whether a cause is before an issue in the page, in the same
// section or in one before it.
func (a *analysis) above(c, i *issue) bool {
	p, q := c.places[0], i.places[0]
	if p.tgt >= 0 && q.tgt >= 0 {
		return a.Tgt.Nodes[p.tgt].Rect.Y <= a.Tgt.Nodes[q.tgt].Rect.Y
	}
	return p.ref >= 0 && q.ref >= 0 && a.Ref.Nodes[p.ref].Rect.Y <= a.Ref.Nodes[q.ref].Rect.Y
}

var horizontalProps = map[string]bool{
	"width": true, "max-width": true, "min-width": true, "flex-basis": true, "left": true, "right": true,
	"margin-left": true, "margin-right": true, "column-gap": true,
}

// byWidth tells whether an issue is what a page of another width does to a
// box: it is narrower or further to the side by no more than that.
func (a *analysis) byWidth(page, i *issue) bool {
	d := math.Abs(a.Tgt.Nodes[page.places[0].tgt].Rect.W - a.Ref.Nodes[page.places[0].ref].Rect.W)
	if len(i.changes) == 0 {
		return onlyPlace(i) && i.axis == 1 && i.travel <= d+1
	}
	return !slices.ContainsFunc(i.changes, func(c change) bool {
		x, ok1 := cssdiff.Px(c.ref)
		y, ok2 := cssdiff.Px(c.tgt)
		return !horizontalProps[c.prop] || !ok1 || !ok2 || math.Abs(x-y) > d+1
	}) && slices.ContainsFunc(i.changes, func(c change) bool { return strings.Contains(c.prop, "width") || i.confidence < 0.6 })
}

// section returns the outermost section of a page that holds a node.
func section(p *model.Page, i int) int {
	top, child := -1, -1
	for q := i; q >= 0; q = p.Nodes[q].Parent {
		switch n := &p.Nodes[q]; n.Tag {
		case "header", "footer", "section", "nav", "aside", "article", "form":
			top = q
		case "body", "main":
			if child < 0 {
				child = -2
			}
		}
		if up := p.Nodes[q].Parent; up >= 0 && child == -1 && (p.Nodes[up].Tag == "body" || p.Nodes[up].Tag == "main") {
			child = q
		}
	}
	if top >= 0 {
		return top
	}
	return max(child, -1)
}

// bySection makes one group of what nothing explains in each section, and one
// of the contents of one kind that differ there.
func (a *analysis) bySection() {
	type key struct {
		title string
		side  bool
		at    int
	}
	first := map[key]*issue{}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		lost := i.unknown || onlyPlace(i) && i.kind != "subpixel" && i.signature == "" && i.axis > 0
		content := i.kind == "one-sided" || i.kind == "content"
		if !lost && !content || i.title == "Unexplained vertical space" {
			return false
		}
		p, n, side := a.Tgt, i.places[0].tgt, true
		if n < 0 {
			p, n, side = a.Ref, i.places[0].ref, false
		}
		if n < 0 {
			return false
		}
		k := key{i.title, side, section(p, n)}
		if k.at < 0 {
			return false
		}
		if lost {
			k.title = "?"
		}
		to := first[k]
		if to == nil {
			first[k] = i
			if lost && !i.unknown {
				i.kind, i.unknown, i.category, i.title, i.where, i.confidence = "unknown", true, model.CategoryUnknown, "Unexplained difference", "in", 0
				i.summary, i.noFix = "Something is in another place and no difference of style accounts for it.", "No cause was found."
			}
			return false
		}
		if content {
			for _, e := range i.evidence {
				if line := boxLabel(p, n) + ": " + e; len(to.evidence) < evidenceMax {
					to.evidence = append(to.evidence, line)
				}
			}
			to.vertical, to.cascaded = to.vertical || i.vertical, max(to.cascaded, i.cascaded)
		} else {
			a.hushed = append(a.hushed, suppressed{slices.Clone(i.regions), i.places[0], to, "Nothing explains it: it is counted with the rest of its section."})
			for _, e := range i.evidence {
				if len(to.evidence) < evidenceMax/2 && !slices.Contains(to.evidence, e) {
					to.evidence = append(to.evidence, e)
				}
			}
		}
		a.absorb(to, i)
		return true
	})
}

// impacts divides the changed pixels of each region among the issues that claim
// it, so that the impacts together are never more than what changed. Issues that
// move things weigh by how far they move them, the others by what they paint.
func (a *analysis) impacts() map[*issue]int {
	size := func(i *issue) float64 {
		d := 0.0
		for _, c := range i.changes {
			u, ok1 := cssdiff.Px(c.ref)
			v, ok2 := cssdiff.Px(c.tgt)
			if ok1 && ok2 {
				d = max(d, math.Abs(v-u))
			}
		}
		return max(d, i.travel, 1)
	}
	folded := map[*issue]int{}
	for _, h := range a.hushed {
		for _, r := range h.regions {
			folded[h.by] += a.Regions[r].ChangedPixels
		}
	}
	claims := make([][]*issue, len(a.Regions))
	for _, i := range a.issues {
		for _, r := range i.regions {
			claims[r] = append(claims[r], i)
		}
	}
	out := map[*issue]int{}
	for r, list := range claims {
		total := a.Regions[r].ChangedPixels
		farthest, sum := 1.0, 0.0
		for _, i := range list {
			if a.moves(i) {
				farthest = max(farthest, size(i))
			}
		}
		weight := make([]float64, len(list))
		for n, i := range list {
			weight[n] = float64(max(1, min(i.pixels+folded[i], total)))
			if a.moves(i) {
				weight[n] *= size(i) / farthest
			}
			sum += weight[n]
		}
		for n, i := range list {
			out[i] += int(float64(total) * weight[n] / sum)
		}
	}
	return out
}

var motion = map[string]bool{
	"transform": true, "translate": true, "scale": true, "rotate": true, "top": true, "right": true, "bottom": true, "left": true,
}

// Words that the usual slider and map libraries, and most hand-made ones, have
// in their class names.
var movingParts = map[string]bool{
	"carousel": true, "slider": true, "swiper": true, "slick": true, "splide": true, "glide": true, "flickity": true, "embla": true,
	"leaflet": true, "mapboxgl": true, "maplibregl": true, "map": true,
}

// inMoving tells whether a target element is part of a slider or a map.
func (a *analysis) inMoving(i int) bool {
	for n := 0; i >= 0 && n < 6; i, n = a.Tgt.Nodes[i].Parent, n+1 {
		m := &a.Tgt.Nodes[i]
		if m.Tag == "body" || m.Tag == "main" {
			return false
		}
		if m.Attrs["aria-roledescription"] == "carousel" || slices.ContainsFunc(strings.FieldsFunc(strings.ToLower(m.Attrs["class"]), func(r rune) bool { return r == ' ' || r == '-' || r == '_' }), func(w string) bool { return movingParts[w] }) {
			return true
		}
	}
	return false
}

// states makes one issue of the positions that sliders and maps have at the
// moment: a script writes them, and no style sheet has to change.
func (a *analysis) states() {
	var first *issue
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		at := i.places[0].tgt
		if at < 0 || i.unknown || !a.inMoving(at) {
			return false
		}
		place := onlyPlace(i) && i.kind != "subpixel"
		// The width of a track is that of its slides, or of the box around it.
		moving := func(c change) bool { return motion[c.prop] || c.prop == "width" && i.kind == "size" }
		if !place && !slices.ContainsFunc(i.changes, moving) {
			return false
		}
		rest := slices.DeleteFunc(slices.Clone(i.changes), moving)
		if len(rest) > 0 {
			i.changes = rest
			i.title, i.category = describe(rest)
			return false
		}
		line := boxLabel(a.Tgt, at) + " is in another place"
		if first == nil {
			first = i
			i.kind, i.category, i.title, i.where, i.signature = "state", model.CategoryLayout, "Sliders or maps are in another position", "at", ""
			i.changes, i.owners, i.alternatives, i.evidence, i.confidence = nil, nil, nil, []string{line}, 0.6
			i.summary, i.noFix = "A script places these parts, and they were not at the same point on the two pages.", "It is content, not CSS."
			return false
		}
		if len(first.evidence) < evidenceMax && !slices.Contains(first.evidence, line) {
			first.evidence = append(first.evidence, line)
		}
		a.absorb(first, i)
		return true
	})
}

// fromContent tells whether the height of a box is that of what is in it, and
// its width that of its text or of the element around it: then no declaration
// sets it, and a difference starts somewhere else. With margins, those count as
// part of the width: not when they differ, since automatic ones fill the rest.
func fromContent(p *model.Page, kids [][]int, i int, x axis, margins bool) bool {
	n := &p.Nodes[i]
	if n.Image != "" || len(kids[i]) == 0 {
		return false
	}
	side := func(name string) float64 {
		v, _ := cssdiff.Px(n.Style["padding-"+name])
		return v + cssdiff.EdgeWidth(n, "border-"+name)
	}
	if !x.vertical {
		if up := n.Parent; up >= 0 {
			q := &p.Nodes[up]
			l, _ := cssdiff.Px(q.Style["padding-left"])
			r, _ := cssdiff.Px(q.Style["padding-right"])
			room := q.Rect.W - l - r - cssdiff.EdgeWidth(q, "border-left") - cssdiff.EdgeWidth(q, "border-right")
			ml, _ := cssdiff.Px(n.Style["margin-left"])
			mr, _ := cssdiff.Px(n.Style["margin-right"])
			if margins && math.Abs(room-n.Rect.W-ml-mr) <= 1 || math.Abs(room-n.Rect.W) <= 1 {
				return true
			}
		}
		if len(kids[i]) == 1 && p.Nodes[kids[i][0]].Kind == model.KindText {
			return math.Abs(p.Nodes[kids[i][0]].Rect.W+side("left")+side("right")-n.Rect.W) <= 1
		}
		return false
	}
	bottom, some := math.Inf(-1), false
	for _, k := range kids[i] {
		m := &p.Nodes[k]
		if m.Style["position"] == "absolute" || m.Style["position"] == "fixed" || m.Rect.H <= 0 {
			continue
		}
		b := m.Rect.Y + m.Rect.H
		if m.Kind == model.KindElement {
			v, _ := cssdiff.Px(m.Style["margin-bottom"])
			b += v
		} else if lh, ok := cssdiff.Px(m.Style["line-height"]); ok && len(m.LineRects) > 0 {
			b += math.Max(0, (lh-m.LineRects[len(m.LineRects)-1].H)/2)
		}
		bottom, some = math.Max(bottom, b), true
	}
	return some && math.Abs(bottom+side("bottom")-(n.Rect.Y+n.Rect.H)) <= 1.5
}
