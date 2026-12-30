package analyze

import (
	"cmp"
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

const scriptedMin = 3 // elements placed one by one that make a group

// gather puts together what a person would change in one place: the values of
// one element, elements of one list that one page lacks, and elements that a
// script places one by one.
func (a *analysis) gather() {
	a.scripted()
	a.replaced()
	a.blocks()
	a.missingTogether()
	a.swapped()
	a.shadowElsewhere()
	a.restyled()
	a.oneElement()
	clear(a.explained)
	for _, i := range a.issues {
		slices.Sort(i.regions)
		i.regions = slices.Compact(i.regions)
		for _, r := range i.regions {
			a.explained[r] = true
		}
	}
}

// translation returns the movement of a transform that does nothing else.
func translation(v string) (x, y float64, ok bool) {
	if v == "" || v == "none" {
		return 0, 0, true
	}
	s, ok := strings.CutPrefix(v, "matrix(1, 0, 0, 1, ")
	if !ok {
		return 0, 0, false
	}
	p, q, ok := strings.Cut(strings.TrimSuffix(s, ")"), ", ")
	x, err1 := strconv.ParseFloat(p, 64)
	y, err2 := strconv.ParseFloat(q, 64)
	return x, y, ok && err1 == nil && err2 == nil
}

// scripted groups the elements that have each its own translation, such as the
// tiles and the markers of a map: no rule of a style sheet holds those values.
func (a *analysis) scripted() {
	groups := map[int][]*issue{} // by container
	for _, i := range a.issues {
		if len(i.changes) != 1 || i.changes[0].prop != "transform" || len(i.owners) == 0 {
			continue
		}
		_, _, ok1 := translation(i.changes[0].ref)
		_, _, ok2 := translation(i.changes[0].tgt)
		if !ok1 || !ok2 {
			continue
		}
		for q, n := a.Tgt.Nodes[i.owners[0]].Parent, 0; q >= 0 && n < 3; q, n = a.Tgt.Nodes[q].Parent, n+1 {
			groups[q] = append(groups[q], i)
		}
	}
	gone, done := map[*issue]bool{}, map[*issue]bool{}
	for _, box := range slices.Sorted(maps.Keys(groups)) { // the outermost first
		list := slices.DeleteFunc(groups[box], func(i *issue) bool { return gone[i] || done[i] })
		values := map[string]bool{}
		for _, i := range list {
			values[i.changes[0].key()] = true
		}
		if len(values) < scriptedMin {
			continue
		}
		first := list[0]
		done[first] = true
		for _, i := range list[1:] {
			a.absorb(first, i)
			gone[i] = true
		}
		first.kind, first.category, first.title, first.where = "offset", model.CategoryLayout, "Position of the parts differs", "in"
		first.evidence = []string{fmt.Sprintf("%d elements inside have a translation of their own, for example %s instead of %s", len(first.places), orNone(first.changes[0].tgt), orNone(first.changes[0].ref))}
		first.changes, first.owners, first.signature = nil, nil, ""
		first.confidence = 0.5
		first.summary = "Each part is placed on its own, as a script does."
		first.noFix = "The values come from a script, not from a style sheet."
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool { return gone[i] })
}

const (
	blockMin = 3 // texts and pictures that make a block
	ofPage   = 0.5
	// blockArea is the changed area, in CSS pixels, that makes a block of anything.
	blockArea = 20000
)

// blocks makes one issue of the parts of one block that a page lacks: a label
// and the logos after it are one thing to add. The block is the largest element
// where most of what is seen has no counterpart.
func (a *analysis) blocks() {
	type key struct {
		title string
		top   int
	}
	missing := func(i *issue) bool {
		return i.kind == "one-sided" && len(i.places) == 1 && (i.title == "Missing in the target" || i.title == "Only in the target")
	}
	type total struct{ all, lost int }
	var counts [2]map[int]total
	for side, p := range [...]*model.Page{a.Ref, a.Tgt} {
		counts[side] = map[int]total{}
		to := [...]map[int]int{a.Match.RefTo, a.Match.TgtTo}[side]
		for j := range p.Nodes {
			n := &p.Nodes[j]
			if !n.Visible || (n.Kind != model.KindText || clean(n.Text) == "") && n.Image == "" {
				continue
			}
			_, found := to[j]
			for q := j; q >= 0; q = p.Nodes[q].Parent {
				c := counts[side][q]
				c.all++
				if !found {
					c.lost++
				}
				counts[side][q] = c
			}
		}
	}
	// top is the block that a node belongs to, the node itself at least.
	top := func(side int, i int) int {
		p, best := [...]*model.Page{a.Ref, a.Tgt}[side], i
		for q := p.Nodes[i].Parent; q >= 0; q = p.Nodes[q].Parent {
			n, c := &p.Nodes[q], counts[side][q]
			if n.Tag == "body" || n.Tag == "main" || n.Tag == "html" || n.Rect.W*n.Rect.H > ofPage*p.Width*p.Height {
				break
			}
			if c.lost >= blockMin && 10*c.lost >= 7*c.all {
				best = q
			}
		}
		return best
	}
	where := func(i *issue) (key, *model.Page, int) {
		if n := i.places[0].tgt; n >= 0 {
			return key{i.title, top(1, n)}, a.Tgt, 1
		}
		return key{i.title, top(0, i.places[0].ref)}, a.Ref, 0
	}
	groups := map[key][]*issue{}
	for _, i := range a.issues {
		if missing(i) {
			k, _, _ := where(i)
			groups[k] = append(groups[k], i)
		}
	}
	gone := map[*issue]bool{}
	for _, i := range a.issues {
		if gone[i] || !missing(i) {
			continue
		}
		k, p, side := where(i)
		list, c := groups[k], counts[side][k.top]
		i.block = c.lost >= blockMin || float64(i.pixels) >= blockArea*a.density()
		if len(list) < 2 {
			continue
		}
		parent := func(o *issue) int {
			if side == 1 {
				return p.Nodes[o.places[0].tgt].Parent
			}
			return p.Nodes[o.places[0].ref].Parent
		}
		if c.lost < c.all && !slices.ContainsFunc(list, func(o *issue) bool { return parent(o) != parent(i) }) {
			continue // some items of one list: see missingTogether
		}
		i.block = true
		var parts []string
		for _, o := range list {
			n := o.places[0].ref
			if side == 1 {
				n = o.places[0].tgt
			}
			if len(parts) < evidenceMax {
				parts = append(parts, boxLabel(p, n)+": "+o.evidence[len(o.evidence)-1])
			}
			if o != i {
				gone[o] = true
				a.absorb(i, o)
				i.vertical, i.cascaded = i.vertical || o.vertical, max(i.cascaded, o.cascaded)
				i.confidence = min(i.confidence, o.confidence)
			}
		}
		i.places = []place{{k.top, -1}}
		if side == 1 {
			i.places = []place{{-1, k.top}}
		}
		i.signature = signature(p, k.top)
		if c.lost < c.all {
			i.title = [...]string{"Mostly missing in the target", "Mostly only in the target"}[side]
			i.summary = "Most of what is in this block is on one page only."
		}
		i.evidence = append([]string{fmt.Sprintf("%d of the %d texts and pictures in it have no counterpart", c.lost, c.all)}, parts...)
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool { return gone[i] })
}

// missingTogether makes one issue of the elements of one side that are next to
// each other in one container, or in the same place of repeated components.
func (a *analysis) missingTogether() {
	first := map[string]*issue{}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		if i.kind != "one-sided" || len(i.places) != 1 || i.title != "Missing in the target" && i.title != "Only in the target" {
			return false
		}
		page, n := a.Tgt, i.places[0].tgt
		if n < 0 {
			page, n = a.Ref, i.places[0].ref
		}
		keys := []string{i.title + "|" + strconv.Itoa(page.Nodes[n].Parent)}
		if s := signature(page, n); strings.Contains(s, ".") {
			keys = append(keys, i.title+"|"+s)
		}
		for _, k := range keys {
			if to := first[k]; to != nil {
				to.evidence = append(to.evidence, boxLabel(page, n)+": "+i.evidence[len(i.evidence)-1])
				a.absorb(to, i)
				to.cascaded = max(to.cascaded, i.cascaded)
				return true
			}
		}
		for _, k := range keys {
			first[k] = i
		}
		return false
	})
}

// oneElement joins the differences of style of the same elements: another rule
// applies to them, whatever the number of its declarations.
func (a *analysis) oneElement() {
	styled := func(i *issue) bool {
		switch i.kind {
		case "text", "box", "spacing", "size", "alignment":
			return len(i.owners) > 0 && len(i.changes) > 0 && i.noFix == ""
		}
		return false
	}
	key := func(i *issue) string {
		o := slices.Clone(i.owners)
		slices.Sort(o)
		return fmt.Sprint(slices.Compact(o))
	}
	first := map[string]*issue{}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		if !styled(i) {
			return false
		}
		k := key(i)
		to := first[k]
		if to == nil {
			first[k] = i
			return false
		}
		if i.pixels > to.pixels { // the strongest names the finding
			*to, *i = *i, *to
		}
		pixels, places := to.pixels, to.places
		a.absorb(to, i)
		to.places = places
		to.pixels = max(pixels, i.pixels) // mostly the same ones
		for _, c := range i.changes {
			if !slices.ContainsFunc(to.changes, func(d change) bool { return d.prop == c.prop }) {
				to.changes = append(to.changes, c)
			}
		}
		for _, e := range i.evidence {
			if !slices.Contains(to.evidence, e) {
				to.evidence = append(to.evidence, e)
			}
		}
		to.contrast, to.cascaded = math.Max(to.contrast, i.contrast), max(to.cascaded, i.cascaded)
		to.vertical, to.confidence = to.vertical || i.vertical, math.Min(to.confidence, i.confidence)
		if to.summary == "" {
			to.summary = i.summary
		}
		to.alternatives = append(to.alternatives, i.alternatives...)
		var names []string
		visual := 0
		for _, c := range to.changes {
			if !c.visual {
				continue
			}
			visual++
			name := titleOf(c)
			if strings.HasPrefix(c.prop, "border-") && !strings.HasSuffix(c.prop, "-radius") {
				name = "Border"
			}
			if len(names) > 0 {
				name = strings.ToLower(name)
			}
			if !slices.ContainsFunc(names, func(s string) bool { return strings.EqualFold(s, name) }) {
				names = append(names, name)
			}
		}
		switch {
		case len(names) == 1:
			to.title = names[0] + " differs"
		case len(names) <= 3 && len(names) > 0:
			to.title = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " differ"
		case visual > 0:
			to.title = "Style differs"
		}
		to.where = "on"
		return true
	})
}

// titleOf names one property.
func titleOf(c change) string {
	s, _ := describe([]change{c})
	return strings.TrimSuffix(s, " differs")
}

// bandOf is the piece of the aligned screenshots where a height of the
// reference falls.
func (a *analysis) bandOf(y float64) int {
	at := 0
	for n, b := range a.Bands {
		if b.ReferenceY >= 0 && y >= float64(b.ReferenceY) {
			at = n
		}
	}
	return at
}

// reaches tells whether a vertical movement that starts at a pair can be seen
// at a leaf: the alignment of the screenshots takes it away from the next
// piece on, except inside the element itself.
func (a *analysis) reaches(from, leaf int) bool {
	if len(a.Bands) < 2 {
		return true
	}
	r, _ := a.nodes(from)
	l, _ := a.nodes(leaf)
	x := a.bandOf(l.Rect.Y)
	return x >= a.bandOf(r.Rect.Y) && x <= a.bandOf(r.Rect.Y+math.Max(0, r.Rect.H-1))
}

// replaced joins a picture that one page lacks with one that only the other has
// when they have one size and are in the same place: it is another picture.
func (a *analysis) replaced() {
	gone := map[*issue]bool{}
	picture := func(p *model.Page, i int) bool {
		r := p.Nodes[i].Rect
		return p.Nodes[i].Kind == model.KindElement && clean(textOf(p, i)) == "" && r.W >= 4 && r.H >= 4 && r.W <= 400 && r.H <= 400
	}
	for _, x := range a.issues {
		if x.kind != "one-sided" || len(x.places) != 1 || x.places[0].tgt >= 0 || !picture(a.Ref, x.places[0].ref) {
			continue
		}
		r := a.Ref.Nodes[x.places[0].ref].Rect
		for _, y := range a.issues {
			if gone[y] || y.kind != "one-sided" || len(y.places) != 1 || y.places[0].ref >= 0 || !picture(a.Tgt, y.places[0].tgt) {
				continue
			}
			t := a.Tgt.Nodes[y.places[0].tgt].Rect
			if dy := t.Y + t.H/2 - match.TargetY(a.Bands, r.Y+r.H/2); math.Hypot(t.X+t.W/2-r.X-r.W/2, dy) > math.Max(24, r.W) || math.Abs(r.W-t.W) > 2 || math.Abs(r.H-t.H) > 2 {
				continue
			}
			gone[y] = true
			x.places = []place{{x.places[0].ref, y.places[0].tgt}}
			x.kind, x.category, x.title, x.where = "content", model.CategoryContent, "Another picture is used", "for"
			x.summary, x.noFix = "The two pages draw this picture in different ways.", "The difference is in the content, not in the CSS."
			x.evidence = []string{fmt.Sprintf("both take %s × %s in the same place", px(t.W), px(t.H))}
			x.confidence, x.signature = 0.65, signature(a.Tgt, y.places[0].tgt)
			x.regions, x.pixels, x.vertical = append(x.regions, y.regions...), max(x.pixels, y.pixels), false
			break
		}
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool { return gone[i] })
}

// swapped drops a border that one page draws on an element and the other on the
// one around it: it looks the same, and what is seen has another cause.
func (a *analysis) swapped() {
	width := func(i *issue) (ref, tgt string) {
		for _, c := range i.changes {
			if strings.HasPrefix(c.prop, "border-") && strings.HasSuffix(c.prop, "-width") {
				return c.ref, c.tgt
			}
		}
		return "", ""
	}
	borders := func(i *issue) bool {
		return len(i.changes) > 0 && len(i.places) == 1 && i.places[0].tgt >= 0 && !slices.ContainsFunc(i.changes, func(c change) bool {
			return !strings.HasPrefix(c.prop, "border-") || strings.HasSuffix(c.prop, "-radius")
		})
	}
	gone := map[*issue]bool{}
	for n, x := range a.issues {
		if !borders(x) {
			continue
		}
		for _, y := range a.issues[n+1:] {
			r, t := width(x)
			u, v := width(y)
			if gone[x] || gone[y] || !borders(y) || r == "" || r == t || r != v || t != u || !a.nested(x, y) {
				continue
			}
			p, q := a.Tgt.Nodes[x.places[0].tgt].Rect, a.Tgt.Nodes[y.places[0].tgt].Rect
			if math.Abs(p.W-q.W) <= 4 && math.Abs(p.H-q.H) <= 4 {
				gone[x], gone[y] = true, true
			}
		}
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool { return gone[i] })
}

// shadowElsewhere handles a shadow that the two pages draw on different
// elements, one inside the other, with the same edges. It is one shadow: what
// can differ is its value, on the element that has it in the target.
func (a *analysis) shadowElsewhere() {
	const levels = 4
	none := func(v string) bool { return cssdiff.Shadow(v) == "none" }
	edges := func(r, t model.Rect) bool {
		top, bottom := t.Y-match.TargetY(a.Bands, r.Y), t.Y+t.H-match.TargetY(a.Bands, r.Y+r.H)
		return math.Abs(r.X-t.X) <= 4 && math.Abs(r.W-t.W) <= 4 && math.Abs(top) <= 12 && math.Abs(bottom) <= 12
	}
	// near finds the closest element around or inside a node that has a shadow.
	near := func(p *model.Page, i int, fits func(model.Rect) bool) int {
		good := func(q int) bool {
			n := &p.Nodes[q]
			return n.Kind == model.KindElement && n.Visible && !none(n.Style["box-shadow"]) && fits(n.Rect)
		}
		for q, n := i, 0; q >= 0 && n <= levels; q, n = p.Nodes[q].Parent, n+1 {
			if good(q) {
				return q
			}
		}
		for j := i + 1; j < len(p.Nodes) && inside(p, i, j); j++ {
			if good(j) && steps(p, j, i) < levels {
				return j
			}
		}
		return -1
	}
	first := map[place]*issue{}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		at := slices.IndexFunc(i.changes, func(c change) bool { return c.prop == "box-shadow" && none(c.ref) != none(c.tgt) })
		if at < 0 || len(i.places) != 1 || len(i.owners) != 1 || i.places[0].ref < 0 || i.places[0].tgt < 0 {
			return false
		}
		p := i.places[0]
		if none(i.changes[at].ref) {
			p.tgt = i.owners[0]
			p.ref = near(a.Ref, p.ref, func(r model.Rect) bool { return edges(r, a.Tgt.Nodes[p.tgt].Rect) })
		} else {
			// The shadow of a wrapper is not on the element that was matched.
			if p.ref = near(a.Ref, p.ref, func(model.Rect) bool { return true }); p.ref >= 0 {
				p.tgt = near(a.Tgt, p.tgt, func(t model.Rect) bool { return edges(a.Ref.Nodes[p.ref].Rect, t) })
			}
		}
		if p.ref < 0 || p.tgt < 0 {
			return false
		}
		rest := slices.Delete(slices.Clone(i.changes), at, at+1)
		u, v := a.Ref.Nodes[p.ref].Style["box-shadow"], a.Tgt.Nodes[p.tgt].Style["box-shadow"]
		if cssdiff.Shadow(u) != cssdiff.Shadow(v) {
			if old := first[p]; old != nil {
				a.absorb(old, &issue{regions: i.regions, leaves: i.leaves, travel: i.travel})
				old.pixels = max(old.pixels, i.pixels)
			} else {
				c := *i
				c.kind, c.where, c.places, c.owners, c.ownerRef = "box", "on", []place{p}, []int{p.tgt}, p.ref
				c.changes = []change{{prop: "box-shadow", ref: u, tgt: v, fix: u, visual: true}}
				c.title, c.category = describe(c.changes)
				c.summary, c.noFix, c.signature = "", "", signature(a.Tgt, p.tgt)
				c.confidence = max(c.confidence, 0.7)
				c.evidence = []string{fmt.Sprintf("the shadow is on %s in the reference and on %s in the target", shortName(&a.Ref.Nodes[p.ref]), shortName(&a.Tgt.Nodes[p.tgt]))}
				first[p] = &c
			}
		}
		if len(rest) == 0 {
			return true
		}
		i.changes = rest
		i.title, i.category = describe(rest)
		return false
	})
	for _, p := range slices.SortedFunc(maps.Keys(first), func(x, y place) int { return cmp.Compare(x.tgt, y.tgt) }) {
		a.issues = append(a.issues, first[p])
	}
}

const restyledMin = 3 // issues of one element that make it another style

// restyled takes an element with many differences out of the groups where only
// one value happens to be the same as that of unrelated elements.
func (a *analysis) restyled() {
	count := map[int]int{}
	paint := func(i *issue) bool {
		return (i.kind == "text" || i.kind == "box") && len(i.changes) > 0 && i.noFix == ""
	}
	for _, i := range a.issues {
		if paint(i) {
			for _, o := range i.owners {
				count[o]++
			}
		}
	}
	var apart []*issue
	for _, i := range a.issues {
		if !paint(i) || len(i.owners) < 2 {
			continue
		}
		for _, o := range slices.Clone(i.owners) {
			if count[o] < restyledMin || len(i.owners) < 2 {
				continue
			}
			mine := signature(a.Tgt, o)
			if slices.ContainsFunc(i.owners, func(q int) bool { return q != o && signature(a.Tgt, q) == mine }) {
				continue
			}
			var own, rest []place
			for _, p := range i.places {
				if p.tgt >= 0 && element(a.Tgt, p.tgt) == o {
					own = append(own, p)
				} else {
					rest = append(rest, p)
				}
			}
			if len(own) == 0 || len(rest) == 0 {
				continue // the value is inherited
			}
			c := *i
			c.changes, c.evidence, c.moves = slices.Clone(i.changes), slices.Clone(i.evidence), nil
			a.narrow(&c, own)
			a.narrow(i, rest)
			c.ownerRef, i.ownerRef = element(a.Ref, own[0].ref), element(a.Ref, rest[0].ref)
			c.signature = mine
			apart = append(apart, &c)
		}
	}
	a.issues = append(a.issues, apart...)
}
