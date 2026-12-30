package engine

import (
	"context"
	"fmt"
	"image"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/analyze"
	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// snapshotter is a session that reads the document without a picture, which
// takes a fraction of the time.
type snapshotter interface {
	Snapshot(ctx context.Context) (*model.Page, error)
}

// Probe is what CSS does to the elements of a page, before any pixel is
// compared. Only the elements that the CSS touches are looked at.
type Probe struct {
	Touched int    // elements and texts that take a declared value they did not have
	Right   int    // of them, those that become like their counterpart in the reference
	Wrong   int    // of them, those that take a value that their counterpart does not have
	Broken  int    // of them, those that were like their counterpart and are not any more
	Example string // one that is broken
	Seen    bool   // something visible moved, or was painted in another way

	ids   []int64
	spans []model.Rect // outside of which nothing changes
	bound bool         // spans is known
	css   string
}

// Verdict is what a patch did to single elements, each one compared at its own
// place: what moved without changing is not a difference.
type Verdict struct {
	Broken    int    // elements that looked right, and do not any more
	Example   string // one of them
	OwnBefore int    // changed pixels in the elements that the patch touches
	OwnAfter  int
}

const probedMax = 60 // touched elements that are matched

// movers have no effect of their own: they only place and size boxes.
var movers = func() map[string]bool {
	out := map[string]bool{}
	for _, p := range [...]string{
		"display", "float", "clear", "position", "inset", "order", "box-sizing", "width", "height", "min-width", "min-height", "max-width", "max-height",
		"margin", "padding", "row-gap", "column-gap", "flex", "flex-flow", "align-items", "align-content", "align-self", "justify-items", "justify-content",
		"justify-self", "grid-template-columns", "grid-template-rows", "grid-auto-flow", "vertical-align", "text-align",
	} {
		for _, l := range analyze.Longhands(p) {
			out[l] = true
		}
	}
	return out
}()

func byID(p *model.Page) map[int64]*model.Node {
	out := make(map[int64]*model.Node, len(p.Nodes))
	for i := range p.Nodes {
		if n := &p.Nodes[i]; n.BackendID != 0 {
			out[n.BackendID] = n
		}
	}
	return out
}

// snapshot is the document with css, nil when the session cannot read it alone.
// The last two are kept: with and without a candidate.
func (w *labView) snapshot(ctx context.Context, css string) (*model.Page, error) {
	for _, d := range w.doms {
		if d.css == css {
			return d.page, nil
		}
	}
	s, ok := w.sides[1].sess.(snapshotter)
	if !ok {
		return nil, nil
	}
	if err := w.style(ctx, css); err != nil {
		return nil, err
	}
	p, err := s.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	w.remember(css, p)
	return p, nil
}

type styledPage struct {
	css  string
	page *model.Page
}

func (w *labView) remember(css string, p *model.Page) {
	if n := len(w.doms); n > 0 {
		reuseStyles(p, w.doms[n-1].page)
	}
	w.doms = slices.DeleteFunc(w.doms, func(d styledPage) bool { return d.css == css })
	if len(w.doms) == 2 {
		w.doms = w.doms[1:]
	}
	w.doms = append(w.doms, styledPage{css, p})
}

// Probe applies css, which is patch and then f, and reads what f changes. It is
// nil when the session cannot tell.
func (l *Lab) Probe(ctx context.Context, view int, patch, css string, f *model.Fix) (out *Probe, err error) {
	defer l.timings.Start("probe a page")()
	_, err = l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
		before, err := w.snapshot(ctx, patch)
		if err != nil || before == nil {
			return nil, err
		}
		after, err := w.snapshot(ctx, css)
		if err != nil {
			return nil, err
		}
		out = w.probe(before, after, f.Declarations)
		out.css = css
		w.last, w.base = out, patch
		return nil, nil
	})
	return out, err
}

func (w *labView) probe(before, after *model.Page, decls []model.Declaration) *Probe {
	out := &Probe{}
	declared, every, onlyMoves := map[string]bool{}, false, true
	for _, d := range decls {
		every = every || strings.HasPrefix(d.Property, "--")
		for _, p := range analyze.Longhands(d.Property) {
			declared[p] = true
			onlyMoves = onlyMoves && movers[p]
		}
	}
	if len(declared) == 0 {
		out.Seen = true // nothing to judge it by
		return out
	}
	out.spans, out.bound = touched(before, after, declared)
	if every { // a variable can be used by any property
		out.bound = false
	}
	now := byID(after)
	type change struct {
		was, is *model.Node
		props   []string
	}
	var changes []change
	moved, painted := false, false
	for i := range before.Nodes {
		n := &before.Nodes[i]
		m := now[n.BackendID]
		if n.BackendID == 0 || m == nil {
			continue
		}
		if (drawn(n) || drawn(m)) && (n.Visible != m.Visible || n.Rect != m.Rect || !slices.Equal(n.LineRects, m.LineRects)) {
			moved = true
		}
		c := change{was: n, is: m}
		for p, v := range n.Style {
			if m.Style[p] != v && (declared[p] || every && !movers[p]) {
				c.props = append(c.props, p)
			}
		}
		if len(c.props) == 0 {
			continue
		}
		slices.Sort(c.props)
		out.Touched++
		out.ids = append(out.ids, n.BackendID)
		painted = painted || m.Visible || n.Visible
		changes = append(changes, c)
	}
	out.Seen = moved || painted && !(onlyMoves && !every)
	if len(changes) == 0 {
		return out
	}
	m := w.around(out.ids[:min(len(out.ids), probedMax)], nil)
	known := map[int64]int{}
	for i := range w.sides[1].page.Nodes {
		known[w.sides[1].page.Nodes[i].BackendID] = i
	}
	for _, c := range changes {
		k, ok := m.TgtTo[known[c.was.BackendID]]
		if _, there := known[c.was.BackendID]; !ok || !there {
			continue
		}
		r := &w.sides[0].page.Nodes[m.Pairs[k].Ref]
		if !r.Visible || !c.was.Visible {
			continue
		}
		seen := func(t *model.Node) map[string]bool {
			d := map[string]bool{}
			for _, x := range cssdiff.Compare(r, t) {
				if x.Visual {
					d[x.Property] = true
				}
			}
			return d
		}
		was, is := seen(c.was), seen(c.is)
		right, wrong, broken := false, false, ""
		for _, p := range c.props {
			right = right || was[p] && !is[p]
			wrong = wrong || was[p] && is[p]
			if !was[p] && is[p] && broken == "" {
				broken = p
			}
		}
		switch {
		case broken != "":
			if out.Broken++; out.Example == "" {
				out.Example = fmt.Sprintf("%s on %s is right as %s and would become %s", broken, c.was.Selector, r.Style[broken], c.is.Style[broken])
			}
		case right:
			out.Right++
		case wrong:
			out.Wrong++
		}
	}
	return out
}

// drawn tells whether a node has pixels of its own, and not only those of what
// it holds.
func drawn(n *model.Node) bool {
	return n.Visible && (n.Kind != model.KindElement || n.Image != "" || cssdiff.PaintsBox(n))
}

// adopt gives the nodes of another visit of a page the ids that the same nodes
// have in the open one.
func adopt(p, open *model.Page) {
	names := func(q *model.Page) []string {
		out := make([]string, len(q.Nodes))
		children := make([]int, len(q.Nodes))
		for i := range q.Nodes {
			n := &q.Nodes[i]
			switch {
			case n.Selector != "":
				out[i] = n.Selector
			case n.Parent >= 0 && n.Parent < i:
				out[i] = fmt.Sprintf("%s/%d", out[n.Parent], children[n.Parent])
			}
			if n.Parent >= 0 {
				children[n.Parent]++
			}
			out[i] = string(n.Kind) + " " + out[i]
		}
		return out
	}
	ids := map[string]int64{}
	for i, name := range names(open) {
		ids[name] = open.Nodes[i].BackendID
	}
	for i, name := range names(p) {
		p.Nodes[i].BackendID = ids[name]
	}
}

// around matches the pages near some elements of the target and some places of
// the reference, next to what differed already.
func (w *labView) around(ids []int64, places []model.Rect) *match.Result {
	regions := slices.Clone(w.regions)
	add := func(ref, tgt []model.Rect) {
		if len(ref) == 0 || len(tgt) == 0 {
			return
		}
		regions = append(regions, model.Region{ID: fmt.Sprintf("probe%d", len(regions)), Reference: &ref[0], Target: &tgt[0]})
	}
	nodes := byID(w.sides[1].page)
	for _, id := range ids {
		if n := nodes[id]; n != nil && n.Rect.W > 0 && n.Rect.H > 0 {
			add(toReference(n.Rect, w.bands), []model.Rect{n.Rect})
		}
	}
	for _, r := range places {
		add([]model.Rect{r}, toTarget(r, w.bands))
	}
	return match.Within(w.sides[0].page, w.sides[1].page, match.Scope{Regions: regions, Bands: w.bands})
}

// Judge looks at the elements that a patch touches, and at those in the places
// of the reference where it made new differences.
func (l *Lab) Judge(view int, p *Probe, before, after *LabState, places []model.Rect) Verdict {
	w := l.views[view]
	if before.dom == nil || after.dom == nil || p == nil {
		return Verdict{Broken: len(places)} // nothing says that they are fine
	}
	ids := p.ids[:min(len(p.ids), probedMax)]
	m := w.around(ids, places)
	was, is := byID(before.dom), byID(after.dom)
	o := w.pair.opts
	o.IgnoreReference, o.IgnoreTarget = toDeviceAll(w.pair.ignoredRef, o.Scale), nil
	speck := int(16 * o.Scale * o.Scale)
	l.busy <- struct{}{}
	defer func() { <-l.busy }()
	pictures := map[*packed]*image.NRGBA{} // unpacked when they are needed
	picture := func(p *packed) *image.NRGBA {
		if pictures[p] == nil {
			pictures[p] = p.image()
		}
		return pictures[p]
	}
	var out Verdict
	for _, q := range m.Pairs {
		r, t := &w.sides[0].page.Nodes[q.Ref], &w.sides[1].page.Nodes[q.Tgt]
		a, b := was[t.BackendID], is[t.BackendID]
		if !r.Visible || a == nil {
			continue
		}
		if b == nil {
			b = &model.Node{} // it is gone
		}
		own := slices.Contains(ids, t.BackendID)
		leaf := r.Kind != model.KindElement || r.Image != ""
		if !own && !(leaf && slices.ContainsFunc(places, func(x model.Rect) bool { return overlap(r.Rect, x) > 0 })) {
			continue
		}
		at := toDevice(r.Rect, o.Scale)
		count := func(s *LabState, n *model.Node) int {
			if !n.Visible {
				return at.Dx() * at.Dy()
			}
			return l.e.steps.countChanged(picture(w.ref), picture(s.shot), at, sameSize(at, toDevice(n.Rect, o.Scale)), o)
		}
		x, y := count(before, a), count(after, b)
		if own {
			out.OwnBefore, out.OwnAfter = out.OwnBefore+x, out.OwnAfter+y
		}
		if leaf && x <= speck && y > speck {
			if out.Broken++; out.Example == "" {
				out.Example = fmt.Sprintf("%s has %d changed pixels and had %d", t.Selector, y, x)
			}
		}
	}
	return out
}

// sameSize keeps the place of b. A difference in size of one pixel comes from
// rounding.
func sameSize(a, b image.Rectangle) image.Rectangle {
	if dx, dy := a.Dx()-b.Dx(), a.Dy()-b.Dy(); max(dx, -dx) <= 1 && max(dy, -dy) <= 1 {
		return image.Rectangle{Min: b.Min, Max: b.Min.Add(a.Size())}
	}
	return b
}
