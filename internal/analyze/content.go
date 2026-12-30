package analyze

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// content reports matched texts and images that are not the same.
func (a *analysis) content() {
	for i, p := range a.Match.Pairs {
		r, t := a.nodes(i)
		if !r.Visible || !t.Visible {
			continue
		}
		c := issue{category: model.CategoryContent, places: []place{{p.Ref, p.Tgt}}, ownerRef: -1, where: "in"}
		switch {
		case r.Kind == model.KindText && t.Kind == model.KindText:
			if slices.Contains(p.Reasons, match.ReasonTextPart) {
				a.typed[i], a.partial[i] = true, true // the boxes of different pieces cannot be compared
				a.recased(i)
				continue
			}
			x := cssdiff.Transform(r.Style["text-transform"], clean(r.Text))
			y := cssdiff.Transform(t.Style["text-transform"], clean(t.Text))
			if x == y || (strings.EqualFold(x, y) && r.Style["text-transform"] != t.Style["text-transform"]) {
				continue
			}
			a.typed[i] = true
			c.kind, c.title, c.confidence = "content", "Text differs", 0.5+0.4*p.Score
			c.summary = "The text is not the same on the two pages."
			if strings.EqualFold(x, y) {
				c.title, c.confidence = "Letter case differs", 0.85
				c.summary = "The text is written with different capitals in the content of the two pages."
			}
			c.noFix = "The difference is in the content, not in the CSS."
			c.evidence = []string{fmt.Sprintf("the reference says %q", excerpt(clean(r.Text), clean(t.Text))), fmt.Sprintf("the target says %q", excerpt(clean(t.Text), clean(r.Text)))}
		case r.Image != "" && t.Image != "" && !sameImage(r, t):
			if a.samePicture(i) {
				continue // another file or another markup for the same drawing
			}
			c.kind, c.title, c.where, c.confidence = "content", "Image differs", "at", 0.5+0.4*p.Score
			c.summary = "The two pages show different image files in the same place."
			c.noFix = "The difference is in the content, not in the CSS."
			c.evidence = []string{"the reference shows " + imageLabel(r.Image), "the target shows " + imageLabel(t.Image)}
			if strings.HasPrefix(r.Image, "svg:") && strings.HasPrefix(t.Image, "svg:") {
				c.title, c.evidence = "Icon differs", []string{"the drawings of the two inline SVG are not the same"}
			}
		default:
			continue
		}
		c.signature = "content " + signature(a.Tgt, p.Tgt)
		c.regions, c.pixels = a.touched([]model.Rect{r.Rect}, []model.Rect{t.Rect})
		a.add(&c)
	}
}

// samePicture tells whether the pixels say that two images with different names
// are one picture, moved or encoded again.
func (a *analysis) samePicture(k int) bool {
	r, t := a.nodes(k)
	if a.sameName(r, t) {
		return true // see pictures
	}
	if drawing(r) && drawing(t) {
		// Icons have no name to compare, only code: when something moved or the
		// edges are smoothed in another way, that explains the pixels.
		if math.Abs(t.Rect.X-r.Rect.X) >= still || math.Abs(t.Rect.Y-match.TargetY(a.Bands, r.Rect.Y)) >= still {
			return true
		}
		// The code of a drawing says little: a region of its own must show that
		// most of it is another thing, not only its edges.
		return !slices.ContainsFunc(a.Regions, func(g model.Region) bool {
			return a.share(&g, k) >= 0.5 && a.fits(&g, r.Rect) && g.MeanDelta >= 0.3 && float64(g.ChangedPixels) >= 0.3*r.Rect.W*r.Rect.H*a.density()
		})
	}
	any := false
	for n := range a.Regions {
		g := &a.Regions[n]
		if a.share(g, k) < 0.5 {
			continue
		}
		if !g.Soft && (g.Shift == nil || g.Shift.Residual > mostlyMoved) {
			return false
		}
		any = true
	}
	return any
}

// recased reports a text cut into other pieces on the two pages that also has
// other capitals: the pieces alone do not show it.
func (a *analysis) recased(k int) {
	up := a.rel[k].parent
	if up < 0 {
		return
	}
	p, q := a.Match.Pairs[k], a.Match.Pairs[up]
	x, y := textOf(a.Ref, q.Ref), textOf(a.Tgt, q.Tgt)
	if squeeze(x) == squeeze(y) || !strings.EqualFold(squeeze(x), squeeze(y)) {
		return
	}
	at := place{q.Ref, q.Tgt}
	if slices.ContainsFunc(a.issues, func(i *issue) bool { return i.kind == "content" && i.places[0] == at }) {
		return
	}
	c := &issue{
		kind: "content", category: model.CategoryContent, title: "Letter case differs", where: "in", places: []place{at}, ownerRef: -1, confidence: 0.85,
		summary: "The text is written with different capitals in the content of the two pages.", noFix: "The difference is in the content, not in the CSS.",
		evidence: []string{fmt.Sprintf("the reference says %q", excerpt(x, y)), fmt.Sprintf("the target says %q", excerpt(y, x))}, signature: "case " + signature(a.Tgt, q.Tgt),
	}
	c.regions, c.pixels = a.touched([]model.Rect{a.Ref.Nodes[p.Ref].Rect}, []model.Rect{a.Tgt.Nodes[p.Tgt].Rect})
	a.add(c)
}

// excerpt shortens a text around the first letter where it differs from another.
func excerpt(s, other string) string {
	x, y := []rune(s), []rune(other)
	at := 0
	for at < len(x) && at < len(y) && x[at] == y[at] {
		at++
	}
	if from := at - 30; len(x) > textMax && from > 0 {
		return "…" + truncate(string(x[from:]), textMax)
	}
	return truncate(s, textMax)
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func imageLabel(u string) string {
	switch {
	case strings.HasPrefix(u, "svg:"):
		return "an inline SVG"
	case strings.HasPrefix(u, "data:"):
		return "an embedded image"
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return u[strings.LastIndexByte(u, '/')+1:]
}

// oneSided reports elements that exist on one page only, whole blocks rather
// than each of their parts.
func (a *analysis) oneSided() {
	for side, list := range [...][]int{a.Match.OnlyRef, a.Match.OnlyTgt} {
		page, to := a.Ref, a.Match.RefTo
		if side == 1 {
			page, to = a.Tgt, a.Match.TgtTo
		}
		done := map[int]bool{}
		for _, i := range list {
			if firstMatched(page, to, i) >= 0 {
				continue // a wrapper: see wrappers
			}
			top := i
			for q := page.Nodes[i].Parent; q >= 0; q = page.Nodes[q].Parent {
				if _, ok := to[q]; ok || firstMatched(page, to, q) >= 0 {
					break
				}
				top = q
			}
			if done[top] {
				continue
			}
			done[top] = true
			a.addOneSided(side, page, top)
		}
	}
}

func (a *analysis) addOneSided(side int, page *model.Page, i int) {
	n := &page.Nodes[i]
	rect := n.Rect
	if n.Kind == model.KindElement && textOf(page, i) == "" && n.Image == "" && !cssdiff.PaintsBox(n) && rect.W*rect.H == 0 {
		return
	}
	c := &issue{kind: "one-sided", vertical: true, confidence: 0.75, ownerRef: -1, signature: signature(page, i)}
	if side == 0 {
		c.category, c.title, c.places = model.CategoryMissing, "Missing in the target", []place{{i, -1}}
		c.summary = "The element is in the reference and nothing in the target corresponds to it."
		c.noFix = "The element has to be added to the target; CSS cannot create it."
		c.regions, c.pixels = a.touched([]model.Rect{rect}, nil)
		if h := a.hidden(clean(textOf(page, i))); h >= 0 {
			a.revealed(c, i, h)
		}
	} else {
		c.category, c.title, c.places = model.CategoryExtra, "Only in the target", []place{{-1, i}}
		c.summary = "The element is in the target and nothing in the reference corresponds to it."
		c.noFix = "The element has to be removed from the target, or added to the reference."
		c.regions, c.pixels = a.touched(nil, []model.Rect{rect})
	}
	if a.coverage(side, shown(page, i)) < 0.15 && !a.partChanged(side, page, i) {
		return // nothing changed on most of it: it is not what is seen
	}
	c.cascaded = a.moved(c, side, rect)
	c.evidence = append(c.evidence, fmt.Sprintf("it takes %s × %s at x %s, y %s", px(rect.W), px(rect.H), px(rect.X), px(rect.Y)))
	a.add(c)
}

// partChanged tells whether a text or a picture inside a mostly blank block
// changed.
func (a *analysis) partChanged(side int, p *model.Page, i int) bool {
	for j := i + 1; j < len(p.Nodes) && inside(p, i, j); j++ {
		if n := &p.Nodes[j]; n.Visible && (n.Kind == model.KindText || n.Image != "") && a.coverage(side, n.Rect) >= 0.5 {
			return true
		}
	}
	return false
}

// shown is the part of an element where something is seen.
func shown(p *model.Page, i int) model.Rect {
	if n := &p.Nodes[i]; n.Kind != model.KindElement || n.Image != "" || cssdiff.PaintsBox(n) {
		return n.Rect
	}
	var all *model.Rect
	for j := i + 1; j < len(p.Nodes) && inside(p, i, j); j++ {
		if n := &p.Nodes[j]; n.Visible && (n.Kind == model.KindText || n.Image != "" || cssdiff.PaintsBox(n)) {
			all = union(all, &n.Rect)
		}
	}
	if all == nil {
		return p.Nodes[i].Rect
	}
	return *all
}

// moved counts the siblings displaced below an element of one side only.
func (a *analysis) moved(c *issue, side int, rect model.Rect) int {
	best, area := -1, math.Inf(1)
	for k := range a.kids {
		r, t := a.nodes(k)
		q := r.Rect
		if side == 1 {
			q = t.Rect
		}
		if len(a.kids[k]) > 0 && contains(q, rect) && q.W*q.H <= area {
			best, area = k, q.W*q.H
		}
	}
	if best < 0 {
		return 0
	}
	n := 0
	for _, k := range a.kids[best] {
		r, t := a.nodes(k)
		y := r.Rect.Y
		if side == 1 {
			y = t.Rect.Y
		}
		if y >= rect.Y+rect.H-1 && math.Abs(a.rel[k].dy) >= eps {
			n += a.count(a.Match.Pairs[k].Tgt)
			c.push(k, vertical, a.rel[k].dy)
		}
	}
	if math.Abs(a.rel[best].dh) >= eps {
		m, _, _ := a.cascade(c, best, true, a.rel[best].dh)
		n += m
	}
	return n
}

func contains(o, i model.Rect) bool {
	return i.X >= o.X-1 && i.Y >= o.Y-1 && i.X+i.W <= o.X+o.W+1 && i.Y+i.H <= o.Y+o.H+1
}

// hidden finds a text that the target has but does not show.
func (a *analysis) hidden(text string) int {
	if len(text) < 3 {
		return -1
	}
	if a.byText == nil {
		a.byText = map[string][]int{}
		for i := range a.Tgt.Nodes {
			if n := &a.Tgt.Nodes[i]; n.Kind == model.KindText && !n.Visible && n.Text != "" {
				k := strings.ToLower(clean(n.Text))
				a.byText[k] = append(a.byText[k], i)
			}
		}
	}
	if l := a.byText[strings.ToLower(text)]; len(l) == 1 {
		return l[0]
	}
	return -1
}

// revealed turns a missing element into a hidden one, with the property that
// hides it.
func (a *analysis) revealed(c *issue, ref, hidden int) {
	at, prop, was := -1, "", ""
	for q := element(a.Tgt, hidden); q >= 0; q = a.Tgt.Nodes[q].Parent {
		s := a.Tgt.Nodes[q].Style
		switch {
		case s["display"] == "none":
			at, prop, was = q, "display", "none"
		case s["opacity"] == "0":
			at, prop, was = q, "opacity", "0"
		case at < 0 && s["visibility"] == "hidden":
			at, prop, was = q, "visibility", "hidden"
		}
		if at >= 0 && prop != "visibility" {
			break
		}
	}
	if at < 0 {
		return
	}
	want := map[string]string{"display": a.Ref.Nodes[element(a.Ref, ref)].Style["display"], "opacity": "1", "visibility": "visible"}[prop]
	if want == "" || want == "none" {
		want = "block"
	}
	c.title, c.noFix = "Hidden in the target", ""
	c.summary = fmt.Sprintf("The element exists in the target but %s: %s hides it.", prop, was)
	c.evidence = append(c.evidence, fmt.Sprintf("%s is %s on %s in the target", prop, was, shortName(&a.Tgt.Nodes[at])))
	c.changes = []change{{prop: prop, ref: want, tgt: was, fix: want, visual: true}}
	c.owners, c.confidence = []int{at}, 0.7
}

const (
	nearX = 40.0 // unexplained regions closer than this are one finding
	nearY = 24.0
)

// unexplained makes one finding of each cluster of regions that no cause
// accounts for, and lists what is under them.
func (a *analysis) unexplained() {
	var left []int
	for i, ok := range a.explained {
		if !ok {
			left = append(left, i)
		}
	}
	group := map[int]int{}
	find := func(i int) int {
		for group[i] != i {
			i = group[i]
		}
		return i
	}
	for _, i := range left {
		group[i] = i
	}
	for n, i := range left {
		for _, j := range left[n+1:] {
			if a.neighbours(a.Regions[i], a.Regions[j]) {
				if x, y := find(i), find(j); x != y {
					group[max(x, y)] = min(x, y)
				}
			}
		}
	}
	clusters := map[int][]int{}
	for _, i := range left {
		clusters[find(i)] = append(clusters[find(i)], i)
	}
	for _, i := range left {
		if c := clusters[i]; len(c) > 0 {
			a.addUnknown(c)
		}
	}
}

func (a *analysis) neighbours(x, y model.Region) bool {
	near := func(p, q *model.Rect) bool {
		return p != nil && q != nil && p.X < q.X+q.W+nearX && q.X < p.X+p.W+nearX && p.Y < q.Y+q.H+nearY && q.Y < p.Y+p.H+nearY
	}
	return near(x.Reference, y.Reference) || near(x.Target, y.Target)
}

func (a *analysis) addUnknown(regions []int) {
	c := &issue{
		kind: "unknown", category: model.CategoryUnknown, title: "Unexplained difference", where: "in", ownerRef: -1,
		unknown: true, regions: regions, confidence: 0,
		summary: "The pixels differ and no difference in content, computed style or geometry accounts for it.",
		noFix:   "No cause was found.",
	}
	var ref, tgt *model.Rect
	blank := true
	refHits, tgtHits := []int{}, []int{}
	for _, i := range regions {
		r := a.Regions[i]
		ref, tgt = union(ref, r.Reference), union(tgt, r.Target)
		c.pixels += r.ChangedPixels
		blank = blank && r.MeanDelta == 0 && (r.Reference == nil || r.Target == nil)
		refHits, tgtHits = append(refHits, a.RefHits[r.ID]...), append(tgtHits, a.TgtHits[r.ID]...)
	}
	at := place{under(a.Ref, ref, refHits), under(a.Tgt, tgt, tgtHits)}
	// Prefer two sides of the same element.
	if at.ref >= 0 {
		if k, ok := a.Match.RefTo[at.ref]; ok {
			at.tgt = a.Match.Pairs[k].Tgt
		}
	} else if at.tgt >= 0 {
		if k, ok := a.Match.TgtTo[at.tgt]; ok {
			at.ref = a.Match.Pairs[k].Ref
		}
	}
	c.places = []place{at}
	if blank {
		h, where := 0.0, "target"
		if ref != nil {
			h, where = ref.H, "reference"
		} else if tgt != nil {
			h = tgt.H
		}
		c.title = "Unexplained vertical space"
		c.evidence = append(c.evidence, fmt.Sprintf("the %s has %s of blank space that the other page does not have", where, px(h)))
	} else {
		c.evidence = append(c.evidence, fmt.Sprintf("%d changed pixels in %d regions", c.pixels, len(regions)))
	}
	if at.ref >= 0 {
		c.evidence = append(c.evidence, "under it in the reference: "+describeNode(a.Ref, at.ref))
	}
	if at.tgt >= 0 {
		c.evidence = append(c.evidence, "under it in the target: "+describeNode(a.Tgt, at.tgt))
	}
	if at.ref >= 0 && at.tgt >= 0 {
		r, t := &a.Ref.Nodes[at.ref], &a.Tgt.Nodes[at.tgt]
		switch {
		case r.Image != "" && t.Image != "" && match.ImageKey(r.Image) == match.ImageKey(t.Image):
			c.evidence = append(c.evidence, "both pages use an image with the same name: the file, its size or its compression can differ")
		case r.Tag == "video" || r.Tag == "canvas" || r.Tag == "iframe":
			c.evidence = append(c.evidence, "the content of a "+r.Tag+" cannot be read")
		}
		if dx := t.Rect.X - r.Rect.X; math.Abs(dx) >= eps {
			c.evidence = append(c.evidence, fmt.Sprintf("the element is %s horizontally", signed(dx)))
		} else if f := math.Abs(t.Rect.X-r.Rect.X) + math.Abs(frac(t.Rect.Y)-frac(r.Rect.Y)); f > 0.05 {
			c.evidence = append(c.evidence, "the element is displaced by less than a pixel, which changes how its edges are smoothed")
		}
	}
	// The same thing unexplained in every card is one finding.
	if at.tgt >= 0 && !blank && len(stableClasses(&a.Tgt.Nodes[element(a.Tgt, at.tgt)]))+len(a.Tgt.Nodes[at.tgt].Image) > 0 {
		c.signature = signature(a.Tgt, at.tgt)
		for _, old := range a.issues {
			if old.unknown && old.signature == c.signature && old.title == c.title {
				if !slices.Contains(old.places, at) {
					old.places = append(old.places, at)
				}
				old.regions = append(old.regions, c.regions...)
				old.pixels += c.pixels
				old.evidence[0] = fmt.Sprintf("%d changed pixels in %d regions", old.pixels, len(old.regions))
				return
			}
		}
	}
	a.issues = append(a.issues, c)
}

func frac(v float64) float64 { return v - math.Floor(v) }

func union(a, b *model.Rect) *model.Rect {
	if a == nil || b == nil {
		if a == nil {
			return b
		}
		return a
	}
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return &model.Rect{X: x, Y: y, W: max(a.X+a.W, b.X+b.W) - x, H: max(a.Y+a.H, b.Y+b.H) - y}
}

// under is the smallest visible node that covers a rectangle, or the topmost
// one that the browser found there when it is smaller.
func under(p *model.Page, r *model.Rect, hits []int) int {
	if r == nil {
		return -1
	}
	best, area := -1, math.Inf(1)
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.Visible && n.Rect.W*n.Rect.H < area && contains(grow(n.Rect, 2), *r) {
			best, area = i, n.Rect.W*n.Rect.H
		}
	}
	for _, h := range hits {
		if h >= 0 && h < len(p.Nodes) {
			if q := p.Nodes[h].Rect; q.W*q.H < area && covered(*r, []model.Rect{q}) >= 0.5 {
				best, area = h, q.W*q.H
			}
		}
	}
	return best
}

func describeNode(p *model.Page, i int) string {
	n := &p.Nodes[i]
	switch {
	case n.Kind == model.KindText:
		return "the text " + label(p, i)
	case n.Image != "":
		return n.Tag + " showing " + imageLabel(n.Image)
	}
	return shortName(n)
}

func px(v float64) string { return cssdiff.FormatPx(v) }

func signed(v float64) string {
	if v > 0 {
		return "+" + px(v)
	}
	return px(v)
}
