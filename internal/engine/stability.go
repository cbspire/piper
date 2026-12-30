package engine

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/model"
)

// Some servers send other content on every visit, such as random related links.
// It cannot be frozen in the browser: with CheckStability each page is loaded a
// second time, and what the two visits do not have in common is left out.
//
// Pixels decide that something varies. The DOM only widens the area to the
// element that holds the varying content, because another visit would change
// another part of it.

const (
	reasonVisits  = "content changes between visits"
	reasonCapture = "keeps changing while the page is open"

	// mostOfPage is the share of the page over which an element is not left out
	// as a whole: that would hide the page instead of a part of it.
	mostOfPage = 0.5
)

// checkStability visits both pages again and returns what varies on each side,
// in the coordinates of the first visit.
func (e *Engine) checkStability(ctx context.Context, br browser, sides [2]*capturedSide, o model.Options) (areas [2][]model.UnstableArea, warnings []string, err error) {
	var lost [2]bool
	err = both(ctx, func(ctx context.Context, i int) error {
		cred := o.Reference
		if i == 1 {
			cred = o.Target
		}
		first, again := sides[i], &capturedSide{name: sides[i].name, url: sides[i].url}
		// Loading takes seconds: the first picture waits packed.
		shot := pack(first.shot)
		first.shot = nil
		err := again.open(ctx, br, o, cred)
		if again.sess != nil {
			again.sess.Close()
		}
		first.shot = shot.image()
		if err != nil {
			return fmt.Errorf("%s, second visit: %w", strings.ToLower(first.name), err)
		}
		dpr := o.Viewport.DPR
		areas[i], lost[i], err = e.varying(ctx, first, again, imaging.Options{
			Threshold: o.Threshold, AntiAliasing: o.AntiAliasing, MinRegionArea: o.MinRegionArea, Scale: dpr, SkipStudy: true, MaskOnly: true,
			IgnoreReference: toDeviceAll(wholeTexts(first.page, first.page.Unstable), dpr),
			IgnoreTarget:    toDeviceAll(wholeTexts(again.page, again.page.Unstable), dpr),
			Hints:           anchorHints(first.page, again.page, dpr),
		})
		if err != nil {
			return fmt.Errorf("comparing two visits of the %s: %w", strings.ToLower(first.name), err)
		}
		for n := range areas[i] {
			areas[i][n].Side = strings.ToLower(first.name)
		}
		return nil
	})
	if err != nil {
		return areas, nil, err
	}
	// The same element on the other side holds content of the same kind, even
	// if two visits happened to agree there.
	own := [2]int{len(areas[0]), len(areas[1])}
	for i, s := range sides {
		for _, a := range areas[1-i][:own[1-i]] {
			if r, ok := sameElement(a, sides[1-i].page, s.page); ok && !hasSelector(areas[i], a.Selector) {
				areas[i] = append(areas[i], model.UnstableArea{Side: strings.ToLower(s.name), Rect: r, Selector: a.Selector, Reason: reasonVisits})
			}
		}
	}
	for i, s := range sides {
		if len(areas[i]) > 0 {
			rects := make([]model.Rect, len(areas[i]))
			for n, a := range areas[i] {
				rects[n] = a.Rect
			}
			has, was := "areas have", "were"
			if len(rects) == 1 {
				has, was = "area has", "was"
			}
			warnings = append(warnings, fmt.Sprintf("%s: %d %s content that changes between visits and %s ignored, %s of the page.",
				s.name, len(rects), has, was, shareOf(s.page, rects)))
		}
		if lost[i] {
			warnings = append(warnings, s.name+": some content appears only in some visits and could not be left out: the next comparison can be different.")
		}
	}
	return areas, warnings, nil
}

func hasSelector(l []model.UnstableArea, selector string) bool {
	for _, a := range l {
		if a.Selector == selector {
			return true
		}
	}
	return false
}

// sameElement looks for the element of an area in the other page. A selector
// of positions alone, or an element of another width, says too little.
func sameElement(a model.UnstableArea, from, to *model.Page) (model.Rect, bool) {
	if !strings.ContainsAny(a.Selector, "#.[") {
		return model.Rect{}, false
	}
	tag := ""
	for i := range from.Nodes {
		if from.Nodes[i].Selector == a.Selector {
			tag = from.Nodes[i].Tag
		}
	}
	for i := range to.Nodes {
		n := &to.Nodes[i]
		if n.Selector == a.Selector && n.Tag == tag && n.Visible && n.Rect.W >= 0.9*a.Rect.W && n.Rect.W <= 1.1*a.Rect.W {
			return n.Rect, true
		}
	}
	return model.Rect{}, false
}

// varying explains the pixels that two visits do not share. lost means that
// some of them have no place in the first visit.
func (e *Engine) varying(ctx context.Context, a, b *capturedSide, o imaging.Options) (out []model.UnstableArea, lost bool, err error) {
	c, err := e.steps.compare(ctx, a.shot, b.shot, o)
	if err != nil || len(c.Regions) == 0 {
		return nil, false, err
	}
	var before, after []model.Rect
	for _, h := range newVisits(a.page, b.page).holders() {
		here, there := a.page.Nodes[h[0]].Rect, b.page.Nodes[h[1]].Rect
		for _, r := range c.Regions {
			if r.Reference != nil && overlap(*r.Reference, here) > 0 || r.Target != nil && overlap(*r.Target, there) > 0 {
				out = append(out, model.UnstableArea{Rect: here, Selector: a.page.Nodes[h[0]].Selector, Reason: reasonVisits})
				before, after = append(before, here), append(after, there)
				break
			}
		}
	}
	// What is still different without them is not explained by the DOM.
	if len(out) > 0 {
		o.IgnoreReference = append(o.IgnoreReference, toDeviceAll(before, o.Scale)...)
		o.IgnoreTarget = append(o.IgnoreTarget, toDeviceAll(after, o.Scale)...)
		if c, _, err = compareCovered(ctx, e.steps.compare, a.shot, b.shot, before, after, o); err != nil {
			return nil, false, err
		}
	}
	var loose []model.Rect
	for _, r := range c.Regions {
		if r.Reference != nil {
			loose = append(loose, *r.Reference)
		} else {
			lost = true
		}
	}
	for _, r := range mergeRects(wholeTexts(a.page, loose)) {
		out = append(out, model.UnstableArea{Rect: r, Reason: reasonVisits})
	}
	return out, lost, nil
}

func overlap(a, b model.Rect) float64 {
	w, h := min(a.X+a.W, b.X+b.W)-max(a.X, b.X), min(a.Y+a.H, b.Y+b.H)-max(a.Y, b.Y)
	return max(0, w) * max(0, h)
}

// visits pairs the nodes of two visits of one page and counts what differs.
type visits struct {
	a, b   *model.Page
	pair   []int  // of a in b, -1 without
	leaves []int  // texts and images under a node of a
	varied []int  // those that are different in b
	gained []bool // some visible child exists in one visit only
	inside []bool // the same for a descendant
}

func newVisits(a, b *model.Page) *visits {
	n := len(a.Nodes)
	v := &visits{a: a, b: b, pair: make([]int, n), leaves: make([]int, n), varied: make([]int, n), gained: make([]bool, n), inside: make([]bool, n)}
	for i := range v.pair {
		v.pair[i] = -1
	}
	if n > 0 && len(b.Nodes) > 0 {
		v.walk(0, 0)
	}
	return v
}

func (v *visits) key(p *model.Page, i int) string {
	n := &p.Nodes[i]
	return string(n.Kind) + " " + n.Tag + " " + n.Attrs["class"]
}

func isLeaf(n *model.Node) bool { return n.Visible && (n.Text != "" || n.Image != "") }

func (v *visits) walk(i, j int) {
	v.pair[i] = j
	x, y := &v.a.Nodes[i], &v.b.Nodes[j]
	if isLeaf(x) || isLeaf(y) {
		v.leaves[i]++
		if x.Text != y.Text || x.Image != y.Image || isLeaf(x) != isLeaf(y) {
			v.varied[i]++
		}
	}
	add := func(k int) {
		v.leaves[i] += v.leaves[k]
		v.varied[i] += v.varied[k]
		v.inside[i] = v.inside[i] || v.inside[k] || v.gained[k]
	}
	pairs := v.children(x.Children, y.Children)
	matched := make(map[int]bool, len(pairs))
	for n, k := range x.Children {
		if m := pairs[n]; m >= 0 {
			matched[m] = true
			v.walk(k, y.Children[m])
		} else if v.leaves[k] = countLeaves(v.a, k); v.leaves[k] > 0 {
			v.varied[k], v.gained[i] = v.leaves[k], true
		}
		add(k)
	}
	for m, k := range y.Children {
		v.gained[i] = v.gained[i] || !matched[m] && countLeaves(v.b, k) > 0
	}
}

func countLeaves(p *model.Page, i int) int {
	n := 0
	if isLeaf(&p.Nodes[i]) {
		n = 1
	}
	for _, k := range p.Nodes[i].Children {
		n += countLeaves(p, k)
	}
	return n
}

// children pairs two lists of siblings in order, by the longest common
// subsequence of their tags and classes.
func (v *visits) children(xs, ys []int) []int {
	out := make([]int, len(xs))
	same := func(i, j int) bool { return v.key(v.a, xs[i]) == v.key(v.b, ys[j]) }
	head := 0
	for head < min(len(xs), len(ys)) && same(head, head) {
		out[head] = head
		head++
	}
	for i := head; i < len(xs); i++ {
		out[i] = -1
	}
	n, m := len(xs)-head, len(ys)-head
	if n == 0 || m == 0 || n*m > 1<<20 {
		return out
	}
	best := make([][]int32, n+1)
	for i := range best {
		best[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if same(head+i, head+j) {
				best[i][j] = best[i+1][j+1] + 1
			} else {
				best[i][j] = max(best[i+1][j], best[i][j+1])
			}
		}
	}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case same(head+i, head+j):
			out[head+i] = head + j
			i, j = i+1, j+1
		case best[i+1][j] >= best[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

// holders are the smallest elements that hold varying content, as pairs of
// nodes: a list when several of its items vary, or else the element of the text
// or image.
func (v *visits) holders() (out [][2]int) {
	var visit func(i int)
	visit = func(i int) {
		if v.pair[i] < 0 || v.varied[i] == 0 && !v.gained[i] && !v.inside[i] {
			return
		}
		if v.holds(i) {
			out = append(out, [2]int{i, v.pair[i]})
			return
		}
		for _, k := range v.a.Nodes[i].Children {
			visit(k)
		}
	}
	if len(v.pair) > 0 {
		visit(0)
	}
	return out
}

func (v *visits) holds(i int) bool {
	n := &v.a.Nodes[i]
	if n.Kind != model.KindElement || len(n.Children) == 0 {
		return true
	}
	if size := n.Rect.W * n.Rect.H; size <= 0 || size > mostOfPage*v.a.Width*v.a.Height {
		return false
	}
	if v.gained[i] {
		return true
	}
	items := map[string]bool{}
	for _, k := range n.Children {
		if v.varied[k] == 0 {
			continue
		}
		if v.a.Nodes[k].Kind != model.KindElement {
			return true
		}
		if key := v.key(v.a, k); 2*v.varied[k] >= v.leaves[k] {
			if items[key] {
				return true
			}
			items[key] = true
		}
	}
	return false
}

// cover is an area that varies on both sides. The same paint over it keeps the
// alignment of the pages independent of what it holds in this visit.
type cover struct {
	ref, tgt model.Rect
	selector string // in the target
}

func covers(areas []model.UnstableArea) []cover {
	var left [2][]model.UnstableArea
	for _, a := range areas {
		switch {
		case a.Reason != reasonVisits:
		case a.Side == "reference":
			left[0] = append(left[0], a)
		default:
			left[1] = append(left[1], a)
		}
	}
	var out []cover
	var rest [2][]model.UnstableArea
	used := make([]bool, len(left[1]))
	for _, r := range left[0] {
		found := false
		for j, t := range left[1] {
			if !used[j] && r.Selector != "" && t.Selector == r.Selector {
				out, used[j], found = append(out, cover{r.Rect, t.Rect, t.Selector}), true, true
				break
			}
		}
		if !found {
			rest[0] = append(rest[0], r)
		}
	}
	for j, t := range left[1] {
		if !used[j] {
			rest[1] = append(rest[1], t)
		}
	}
	// With other markup they are the same ones only if they are as many.
	if len(rest[0]) == len(rest[1]) {
		for j, r := range rest[0] {
			out = append(out, cover{r.Rect, rest[1][j].Rect, rest[1][j].Selector})
		}
	}
	return out
}

func painted(img image.Image, rects []model.Rect, dpr float64) image.Image {
	if len(rects) == 0 {
		return img
	}
	b := img.Bounds()
	out := image.NewNRGBA(b)
	if src, ok := img.(*image.NRGBA); ok && src.Stride == out.Stride && len(src.Pix) == len(out.Pix) {
		copy(out.Pix, src.Pix)
	} else {
		draw.Draw(out, b, img, b.Min, draw.Src)
	}
	for _, r := range toDeviceAll(rects, dpr) {
		r = r.Add(b.Min).Intersect(b)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := out.Pix[out.PixOffset(r.Min.X, y):out.PixOffset(r.Max.X, y)]
			for i := range row {
				row[i] = 0x80
				if i%4 == 3 {
					row[i] = 0xff
				}
			}
		}
	}
	return out
}

// compareCovered compares two pages with areas painted over. When the areas do
// not have the same height, the rows that one page has in excess go through its
// whole width, next to the area too: they are left out, and returned.
func compareCovered(ctx context.Context, compare compareFunc, ref, tgt image.Image, refs, tgts []model.Rect, o imaging.Options) (*imaging.Result, [2][]model.Rect, error) {
	var rows [2][]model.Rect
	ref, tgt = painted(ref, refs, o.Scale), painted(tgt, tgts, o.Scale)
	c, err := compare(ctx, ref, tgt, o)
	if err != nil || len(refs)+len(tgts) == 0 {
		return c, rows, err
	}
	excess := func(areas []model.Rect, top, height float64, img image.Image) (out []model.Rect) {
		for _, a := range areas {
			if y, end := max(top, a.Y), min(top+height, a.Y+a.H); end > y {
				out = append(out, model.Rect{Y: y, W: float64(img.Bounds().Dx()) / o.Scale, H: end - y})
			}
		}
		return out
	}
	for _, b := range c.Bands {
		switch {
		case b.TargetY < 0:
			rows[0] = append(rows[0], excess(refs, b.ReferenceY, b.H, ref)...)
		case b.ReferenceY < 0:
			rows[1] = append(rows[1], excess(tgts, b.TargetY, b.H, tgt)...)
		}
	}
	if len(rows[0])+len(rows[1]) == 0 {
		return c, rows, nil
	}
	o.IgnoreReference = slices.Concat(o.IgnoreReference, toDeviceAll(rows[0], o.Scale))
	o.IgnoreTarget = slices.Concat(o.IgnoreTarget, toDeviceAll(rows[1], o.Scale))
	c, err = compare(ctx, ref, tgt, o)
	return c, rows, err
}

func coverRects(cs []cover) (ref, tgt []model.Rect) {
	for _, c := range cs {
		ref, tgt = append(ref, c.ref), append(tgt, c.tgt)
	}
	return ref, tgt
}

// cover makes the comparisons of a verification use pages with the areas painted over, wherever a fix moved those of
// the target: every comparison follows a screenshot of the same state.
func (v *verifier) cover(cs []cover) {
	if len(cs) == 0 {
		return
	}
	compare, dpr := v.steps.compare, v.opts.Scale
	refs, _ := coverRects(cs)
	v.steps.compare = func(ctx context.Context, ref, tgt image.Image, o imaging.Options) (*imaging.Result, error) {
		now := make([]model.Rect, len(cs))
		for i, c := range cs {
			now[i] = c.tgt
			if c.selector != "" {
				if rs, err := v.sess.Rects(ctx, c.selector); err == nil && len(rs) == 1 {
					now[i] = rs[0]
				}
			}
		}
		o.IgnoreTarget = append(toDeviceAll(now, dpr), o.IgnoreTarget...)
		c, _, err := compareCovered(ctx, compare, ref, tgt, refs, now, o)
		return c, err
	}
}
