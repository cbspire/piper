// Package analyze turns changed pixels, matched elements and computed styles
// into findings with a cause and a proposed fix.
//
// Pixels come first: nothing is reported unless it touches a changed region.
// Causes are looked for in this order: content that is different or on one side
// only, styles that paint differently, and displacement, which is attributed to
// the ancestor or the sibling that starts it. Regions that nothing explains are
// reported as such.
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

// Input of Run.
type Input struct {
	Ref, Tgt *model.Page
	Match    *match.Result
	Regions  []model.Region
	Bands    []model.Band
	Ignored  []model.Rect // reference coordinates
	// Region id -> node indexes found by browser hit-testing, topmost first.
	RefHits, TgtHits map[string][]int
}

// Output of Run. Findings carry no matched rules yet: the engine fetches them
// from the live sessions for the nodes in Wanted and calls AttachRules.
type Output struct {
	Findings            []model.Finding
	Implementation      []model.ImplementationNote
	Unmatched           []model.Unmatched
	ImplementationTotal int
	Wanted              []Wanted
	Suppressed          []model.Suppressed // what the findings explain, capped
	SuppressedTotal     int
}

// Wanted lists the elements whose rules explain a finding. Ref is -1 when the
// reference has no counterpart. Indexes point to elements, not to text nodes.
type Wanted struct {
	Finding    int // index in Findings
	Ref, Tgt   int
	Properties []string
}

const (
	implementationMax = 100
	unmatchedMax      = 200
	occurrencesMax    = 100
	evidenceMax       = 12 // lines of one content finding
)

// Run produces the findings, the ones with the largest impact first.
func Run(in Input) *Output {
	out := &Output{}
	if len(in.Regions) == 0 || in.Ref == nil || in.Tgt == nil || in.Match == nil {
		return out
	}
	a := newAnalysis(in)
	a.content()
	a.oneSided()
	a.styles()
	a.geometry()
	a.account()
	a.pictures()
	a.merge()
	a.gather()
	a.pageEnd()
	a.unexplained()
	a.suppress()
	a.shorter()
	a.write(out)
	a.notes(out)
	for side, list := range [...][]int{in.Match.OnlyRef, in.Match.OnlyTgt} {
		page, name := in.Ref, "reference"
		if side == 1 {
			page, name = in.Tgt, "target"
		}
		for _, i := range list {
			if len(out.Unmatched) < unmatchedMax*(side+1)/2 {
				out.Unmatched = append(out.Unmatched, model.Unmatched{Side: name, Element: *elementRef(page, i)})
			}
		}
	}
	return out
}

// change is one property that differs, with the value that fixes it.
type change struct {
	prop     string
	ref, tgt string
	fix      string // value to declare; empty when nothing should be declared
	visual   bool
}

// issue is a difference with one cause, before it becomes a finding.
type issue struct {
	kind     string // groups issues of the same nature: "text", "box", "spacing", "size"...
	category model.Category
	title    string // without the element, "Text colour differs"
	where    string // preposition before the element: "in", "of", "around"
	summary  string

	places  []place // elements where it shows, the first one is the subject
	changes []change
	owners  []int // target elements to change, usually one for each place
	// ownerRef is the counterpart of the first owner, -1 when there is none.
	ownerRef int

	confidence float64
	score      float64 // confidence of the match, when no pair is the subject
	evidence   []string
	noFix      string // why no fix is proposed
	cascaded   int
	regions    []int // indexes in Input.Regions
	pixels     int
	unknown    bool
	vertical   bool    // changes the height of the page above what follows
	block      bool    // a whole block of one page, not to be mixed with the small parts
	contrast   float64 // colour distance, 0 when it does not apply
	signature  string  // component pattern, to group recurring issues
	// moves tells which pairs it displaces, with all their content, and by how
	// much on each axis.
	moves map[int][2]float64
	// travel is the largest movement seen in the pixels, 0 when nothing moved.
	travel       float64
	alternatives []*issue // other candidate causes for the same pixels
	axis         int      // 1 + the axis of a movement without a fix
	leaves       []int    // indexes in analysis.leaves it explains
}

// place is a couple of nodes; -1 for a side that has none.
type place struct{ ref, tgt int }

type analysis struct {
	Input
	rel    []relation // by pair
	kids   [][]int    // pair -> pairs whose closest matched ancestor it is
	refKid [][]int    // children by node
	tgtKid [][]int
	issues []*issue
	byText map[string][]int // hidden texts of the target, built on demand
	// typed marks the pairs whose text is laid out differently because of its
	// own typography or content: their size is a consequence.
	typed map[int]bool
	// partial marks the pairs made of a text and a fragment of it.
	partial map[int]bool
	// shifted marks the pairs moved on their own, without the flow around them.
	shifted   map[int]bool
	explained []bool   // by region
	sel       *classes // of the target
	leaves    []leaf
	hushed    []suppressed // not reported on their own
	fitted    []*issue     // image fit, when something else explains the image
	leafOf    map[int]int  // pair -> leaf
	over      [2][]int     // opaque boxes of the two pages
}

// relation places a pair relative to its closest matched ancestor.
type relation struct {
	parent         int // pair, -1 for the root or when the ancestors do not correspond
	dx, dy, dw, dh float64
}

func newAnalysis(in Input) *analysis {
	in = settle(in)
	n := len(in.Match.Pairs)
	a := &analysis{
		Input: in, rel: make([]relation, n), kids: make([][]int, n), typed: map[int]bool{}, shifted: map[int]bool{}, partial: map[int]bool{},
		refKid: children(in.Ref), tgtKid: children(in.Tgt), explained: make([]bool, len(in.Regions)),
	}
	a.sel = indexClasses(in.Tgt)
	a.over = [2][]int{opaque(in.Ref), opaque(in.Tgt)}
	for i, p := range in.Match.Pairs {
		r, t := in.Ref.Nodes[p.Ref].Rect, in.Tgt.Nodes[p.Tgt].Rect
		v := relation{parent: -1, dx: t.X - r.X, dy: t.Y - r.Y, dw: t.W - r.W, dh: t.H - r.H}
		up, ok1 := closest(in.Ref, in.Match.RefTo, p.Ref)
		vp, ok2 := closest(in.Tgt, in.Match.TgtTo, p.Tgt)
		if ok1 && ok2 && up == vp {
			q := in.Match.Pairs[up]
			ra, ta := in.Ref.Nodes[q.Ref].Rect, in.Tgt.Nodes[q.Tgt].Rect
			v.parent, v.dx, v.dy = up, v.dx-(ta.X-ra.X), v.dy-(ta.Y-ra.Y)
			a.kids[up] = append(a.kids[up], i)
		}
		a.rel[i] = v
	}
	return a
}

func children(p *model.Page) [][]int {
	out := make([][]int, len(p.Nodes))
	for i := range p.Nodes {
		if q := p.Nodes[i].Parent; q >= 0 && q < i {
			out[q] = append(out[q], i)
		}
	}
	return out
}

// closest returns the pair of the nearest matched ancestor.
func closest(p *model.Page, to map[int]int, i int) (int, bool) {
	for i = p.Nodes[i].Parent; i >= 0; i = p.Nodes[i].Parent {
		if k, ok := to[i]; ok {
			return k, true
		}
	}
	return -1, false
}

func (a *analysis) nodes(pair int) (*model.Node, *model.Node) {
	p := a.Match.Pairs[pair]
	return &a.Ref.Nodes[p.Ref], &a.Tgt.Nodes[p.Tgt]
}

// element is the node itself, or the parent of a text or pseudo-element.
func element(p *model.Page, i int) int {
	for i >= 0 && p.Nodes[i].Kind != model.KindElement {
		i = p.Nodes[i].Parent
	}
	return i
}

func (a *analysis) add(i *issue) {
	if len(i.regions) == 0 {
		return
	}
	a.issues = append(a.issues, i)
}

// touched returns the regions that meet the rectangles of either side, and the
// changed pixels that fall on them.
func (a *analysis) touched(ref, tgt []model.Rect) (regions []int, pixels int) {
	for i, r := range a.Regions {
		share := 0.0
		if r.Reference != nil {
			share = max(share, covered(*r.Reference, ref))
		}
		if r.Target != nil {
			share = max(share, covered(*r.Target, tgt))
		}
		if share > 0 {
			regions = append(regions, i)
			pixels += max(1, int(share*float64(r.ChangedPixels)))
		}
	}
	return regions, pixels
}

// covered is the share of a rectangle that others cover, counting overlaps
// twice but never more than 1.
func covered(r model.Rect, by []model.Rect) float64 {
	area := 0.0
	for _, q := range by {
		// Half a pixel of tolerance: regions are rounded to whole pixels.
		w := min(r.X+r.W, q.X+q.W) - max(r.X, q.X)
		h := min(r.Y+r.H, q.Y+q.H) - max(r.Y, q.Y)
		if w > -0.5 && h > -0.5 && q.W > 0 && q.H > 0 {
			area += max(w, 0.5) * max(h, 0.5)
		}
	}
	if r.W <= 0 || r.H <= 0 {
		return 0
	}
	return min(1, area/(r.W*r.H))
}

// merge folds the issues that have one cause: the same declaration, with the
// same values, on elements that share a class or a place in a component. How
// far apart they are does not matter.
func (a *analysis) merge() {
	index := map[string][]*issue{}
	var out []*issue
	for _, i := range a.issues {
		if i.signature == "" {
			out = append(out, i)
			continue
		}
		key := i.kind + "|" + i.title
		for _, c := range i.changes {
			key += "|" + c.prop + "|" + rough(c.ref) + "|" + rough(c.tgt)
		}
		at := slices.IndexFunc(index[key], func(o *issue) bool { return a.sameCause(o, i) })
		if at < 0 {
			index[key] = append(index[key], i)
			out = append(out, i)
			continue
		}
		first := index[key][at]
		if i.kind == "content" {
			for _, e := range i.evidence {
				if len(first.evidence) < evidenceMax && !slices.Contains(first.evidence, e) {
					first.evidence = append(first.evidence, e)
				}
			}
		}
		a.absorb(first, i)
		for _, o := range i.owners {
			if !slices.Contains(first.owners, o) {
				first.owners = append(first.owners, o)
			}
		}
		first.cascaded += i.cascaded
		first.vertical = first.vertical || i.vertical
		first.confidence = min(first.confidence, i.confidence)
		if len(first.alternatives) == 0 {
			first.alternatives = i.alternatives
		}
	}
	for _, i := range out {
		slices.Sort(i.regions)
		i.regions = slices.Compact(i.regions)
		for _, r := range i.regions {
			a.explained[r] = true
		}
	}
	a.issues = out
}

// rough rounds a length to half a pixel, which is as well as it is measured.
func rough(v string) string {
	if x, ok := cssdiff.Px(v); ok && strings.HasSuffix(v, "px") {
		return px(math.Round(2*x) / 2)
	}
	return v
}

// sameCause tells whether two issues with the same values come from one place
// in the code of the target.
func (a *analysis) sameCause(x, y *issue) bool {
	if x.signature == y.signature {
		return true
	}
	if len(x.owners) == 0 || len(y.owners) == 0 || len(x.changes) == 0 {
		return false
	}
	c := stableClasses(&a.Tgt.Nodes[x.owners[0]])
	return slices.ContainsFunc(stableClasses(&a.Tgt.Nodes[y.owners[0]]), func(s string) bool {
		return slices.Contains(c, s) && a.telling(s)
	})
}

// blankStrip tells whether a region is empty space that one page lacks.
func blankStrip(r model.Region) bool {
	return r.MeanDelta == 0 && (r.Reference == nil) != (r.Target == nil)
}

// pageEnd attributes the blank space at the end of a page to what changed the
// height of the content above: a page as tall as the window ends in as much
// space as the content leaves.
func (a *analysis) pageEnd() {
	for n, r := range a.Regions {
		if a.explained[n] || !blankStrip(r) {
			continue
		}
		bottom, height := 0.0, a.Ref.Height
		if r.Reference != nil {
			bottom = r.Reference.Y + r.Reference.H
		} else {
			bottom, height = r.Target.Y+r.Target.H, a.Tgt.Height
		}
		if bottom < height-2 {
			continue
		}
		for _, i := range a.issues {
			if i.vertical {
				i.regions = append(i.regions, n)
				i.pixels += r.ChangedPixels
				a.explained[n] = true
			}
		}
	}
}

// tiny is the number of changed pixels under which a difference that causes
// nothing else is not worth a finding.
const tiny = 10

// write turns the issues into findings, the ones that change most of the pixels
// first. Whether CSS can fix them does not matter: a missing block comes before
// a wrong colour in a corner.
func (a *analysis) write(out *Output) {
	type entry struct {
		f model.Finding
		w Wanted
		i *issue
	}
	var all []entry
	impact := a.impacts()
	a.hushTiny(impact)
	for _, i := range a.issues {
		f, w := a.finding(i)
		f.Impact = impact[i]
		all = append(all, entry{f, w, i})
	}
	slices.SortStableFunc(all, func(x, y entry) int {
		return cmp.Or(
			cmp.Compare(y.f.Impact, x.f.Impact),
			cmp.Compare(y.f.Cause.Confidence, x.f.Cause.Confidence),
			cmp.Compare(rank(x.f.Severity), rank(y.f.Severity)),
			cmp.Compare(y.f.Pixels, x.f.Pixels),
			strings.Compare(x.f.Title, y.f.Title))
	})
	for n, e := range all {
		e.f.ID = fmt.Sprintf("f%d", n+1)
		out.Findings = append(out.Findings, e.f)
		if e.w.Tgt >= 0 && len(e.w.Properties) > 0 {
			e.w.Finding = n
			out.Wanted = append(out.Wanted, e.w)
		}
	}
	id := map[*issue]string{}
	for n, e := range all {
		id[e.i] = fmt.Sprintf("f%d", n+1)
	}
	out.SuppressedTotal = len(a.hushed)
	for _, h := range a.hushed[:min(len(a.hushed), suppressedMax)] {
		s := model.Suppressed{Regions: []string{}, By: id[h.by], Reason: h.reason, Element: elementRef(a.Tgt, h.at.tgt)}
		if s.Element == nil {
			s.Element = elementRef(a.Ref, h.at.ref)
		}
		for _, r := range h.regions {
			s.Regions = append(s.Regions, a.Regions[r].ID)
		}
		out.Suppressed = append(out.Suppressed, s)
	}
}

// hushTiny leaves out the differences of a few pixels, unless there is nothing
// else to report.
func (a *analysis) hushTiny(impact map[*issue]int) {
	small := func(i *issue) bool {
		return max(i.pixels, impact[i]) < tiny && i.cascaded == 0 && !i.vertical && len(i.moves) == 0 &&
			!slices.ContainsFunc(i.regions, func(r int) bool { return blankStrip(a.Regions[r]) })
	}
	if !slices.ContainsFunc(a.issues, func(i *issue) bool { return !small(i) }) {
		return
	}
	a.issues = slices.DeleteFunc(a.issues, func(i *issue) bool {
		if !small(i) {
			return false
		}
		a.hushed = append(a.hushed, suppressed{slices.Clone(i.regions), i.places[0], nil, fmt.Sprintf("It changes fewer than %d pixels and moves nothing.", tiny)})
		return true
	})
}

func rank(s model.Severity) int {
	return slices.Index([]model.Severity{model.SeverityHigh, model.SeverityMedium, model.SeverityLow, model.SeverityInfo}, s)
}

// telling tells whether a class says something about an element. One that a
// framework puts on a good part of the page does not.
func (a *analysis) telling(class string) bool {
	return len(a.sel.byClass[class]) <= max(12, len(a.Tgt.Nodes)/40)
}
