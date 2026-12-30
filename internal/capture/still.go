package capture

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"slices"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"

	"github.com/cbspire/piper/internal/model"
)

// Still answers HitTest and Rules for a page that is closed. A page that never
// changes does not have to stay open, which takes hundreds of megabytes, only to
// be asked the same things.
//
// The edges of all the boxes divide the page in cells, and inside a cell nothing
// begins or ends: the elements at one point of it are the elements at all of
// them. So the browser is asked once for each different set of boxes. Only a
// shape that is not a box, such as a round corner, can be missed.
//
// The rules are kept only for the nodes that were asked for, because reading
// them takes the browser some 15 ms a node.
type Still struct {
	index *index
	boxes []cellBox
	seed  maphash.Seed
	hits  map[uint64][]int
	asked map[Point][]int // by HitTest, when the page was open
	rules map[int]*keptRules
	known map[string]json.RawMessage // parts of the rules, each one once
}

// ErrNotKept is what Rules answers for a node that it has no rules of.
var ErrNotKept = errors.New("the rules of this node were not kept")

type cellBox struct {
	model.Rect
	id int
}

// keptRules is a matchedStyles that shares its parts with those of other nodes:
// most of it is the rules of the same ancestors.
type keptRules struct {
	Inline     json.RawMessage   `json:"inlineStyle,omitempty"`
	Attributes json.RawMessage   `json:"attributesStyle,omitempty"`
	Matched    []json.RawMessage `json:"matchedCSSRules,omitempty"`
	Inherited  []keptLevel       `json:"inherited,omitempty"`

	sheets map[cdp.StyleSheetID]*css.StyleSheetHeader
}

type keptLevel struct {
	Inline  json.RawMessage   `json:"inlineStyle,omitempty"`
	Matched []json.RawMessage `json:"matchedCSSRules,omitempty"`
}

// cellsMax bounds the questions about one page: 60 000 take two seconds.
const cellsMax = 60000

// Still reads what is needed to answer without the page, as it was in the last
// Capture, with the rules of the given nodes.
func (s *Session) Still(ctx context.Context, ids []int64) (*Still, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.captured == nil {
		return nil, errors.New("Still needs a Capture before")
	}
	ctx, done := s.operation(ctx)
	defer done()
	defer s.browser.timings.Start("keep the reference")()
	t := &Still{index: s.captured, boxes: boxesOf(s.captured.nodes, float64(s.viewport.Width)), seed: maphash.MakeSeed(), asked: s.asked,
		hits: map[uint64][]int{}, rules: map[int]*keptRules{}, known: map[string]json.RawMessage{}}
	keys, points := t.cells(cellsMax)
	const batch = 4000 // one answer stays small
	for len(points) > 0 {
		n := min(batch, len(points))
		found, err := s.found(ctx, points[:n])
		if err != nil {
			return nil, err
		}
		for i, f := range found {
			t.hits[keys[i]] = f
		}
		keys, points = keys[n:], points[n:]
	}
	for _, id := range ids {
		if err := t.keep(ctx, s, s.captured, id, id); err != nil && ctx.Err() != nil {
			return nil, err
		}
	}
	return t, nil
}

// Learn reads the rules of more nodes, from another visit of the same page.
func (t *Still) Learn(ctx context.Context, s *Session, ids []int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	ix, _, err := s.document(ctx, false)
	if err != nil {
		return err
	}
	same := map[string]int{} // the node, or -1 when there are several
	key := func(n *model.Node) string { return n.Tag + " " + n.Selector }
	for i := range ix.nodes {
		n := &ix.nodes[i]
		if n.Kind != model.KindElement {
			continue
		}
		if _, dup := same[key(n)]; dup {
			i = -1
		}
		same[key(n)] = i
	}
	for _, id := range ids {
		k, ok := t.index.element(id)
		if !ok {
			continue
		}
		// A position alone can be that of something else by now.
		was := &t.index.nodes[k]
		if m, ok := same[key(was)]; ok && m >= 0 && ix.nodes[m].Attrs["class"] == was.Attrs["class"] && maps.Equal(ix.nodes[m].Style, was.Style) {
			if err := t.keep(ctx, s, ix, id, ix.nodes[m].BackendID); err != nil && ctx.Err() != nil {
				return err
			}
		}
	}
	return nil
}

// keep reads the rules of a node, which has the id there in ix, the page of s.
func (t *Still) keep(ctx context.Context, s *Session, ix *index, id, there int64) error {
	k, ok := t.index.element(id)
	if !ok || t.rules[k] != nil {
		return nil
	}
	m, ok := ix.element(there)
	if !ok {
		return nil
	}
	r := &keptRules{}
	if err := s.matched(ctx, ix.nodes[m].BackendID, r); err != nil {
		return err
	}
	once := func(m *json.RawMessage) {
		if len(*m) == 0 {
			return
		}
		x, ok := t.known[string(*m)]
		if !ok {
			x = slices.Clone(*m)
			t.known[string(x)] = x
		}
		*m = x
	}
	once(&r.Inline)
	once(&r.Attributes)
	for i := range r.Matched {
		once(&r.Matched[i])
	}
	for i := range r.Inherited {
		once(&r.Inherited[i].Inline)
		for j := range r.Inherited[i].Matched {
			once(&r.Inherited[i].Matched[j])
		}
	}
	s.state.Lock()
	r.sheets = maps.Clone(s.sheets)
	s.state.Unlock()
	t.rules[k] = r
	return nil
}

// HitTest is that of the page.
func (t *Still) HitTest(_ context.Context, points []Point) ([][]int64, error) {
	out := make([][]int64, len(points))
	for i, p := range points {
		found, ok := t.asked[p]
		if !ok {
			found = t.hits[t.cell(p)]
		}
		out[i] = t.index.painted(p, slices.Clone(found))
	}
	return out, nil
}

// Rules is that of the page, or ErrNotKept.
func (t *Still) Rules(_ context.Context, backendID int64, properties []string) ([]model.Rule, error) {
	k, ok := t.index.element(backendID)
	if !ok {
		return nil, fmt.Errorf("node %d is not in the last capture", backendID)
	}
	r := t.rules[k]
	if r == nil {
		return nil, ErrNotKept
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var styles matchedStyles
	if err := json.Unmarshal(b, &styles); err != nil {
		return nil, err
	}
	return t.index.rules(k, &styles, r.sheets, properties), nil
}

// boxesOf lists the boxes of the elements and the lines of what is inline.
// The page itself is one too: what is beyond its edge cannot be asked for.
func boxesOf(nodes []model.Node, width float64) []cellBox {
	var out []cellBox
	add := func(r model.Rect) {
		if r.W > 0 && r.H > 0 {
			out = append(out, cellBox{r, len(out)})
		}
	}
	height := 0.0
	for i := range nodes {
		height = max(height, nodes[i].Rect.Y+nodes[i].Rect.H)
	}
	add(model.Rect{W: width, H: height})
	for i := range nodes {
		add(nodes[i].Rect)
		for _, l := range nodes[i].LineRects {
			if l != nodes[i].Rect {
				add(l)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b cellBox) int { return cmp.Compare(a.Y, b.Y) })
	return out
}

// cells returns a point for each set of boxes that some place of the page is
// in: the middle of the largest cell with this set.
func (t *Still) cells(limit int) (keys []uint64, points []Point) {
	page := slices.IndexFunc(t.boxes, func(b cellBox) bool { return b.id == 0 })
	if page < 0 {
		return nil, nil
	}
	width := t.boxes[page].W
	var ys []float64
	for _, b := range t.boxes {
		ys = append(ys, b.Y, b.Y+b.H)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	type cell struct {
		at   Point
		area float64
	}
	best := map[uint64]cell{}
	var active, here []cellBox
	next := 0
	for i := 0; i+1 < len(ys); i++ {
		y := (ys[i] + ys[i+1]) / 2
		for next < len(t.boxes) && t.boxes[next].Y < y {
			active = append(active, t.boxes[next])
			next++
		}
		active = slices.DeleteFunc(active, func(b cellBox) bool { return b.Y+b.H <= y })
		xs := make([]float64, 0, 2*len(active))
		for _, b := range active {
			xs = append(xs, b.X, b.X+b.W)
		}
		slices.Sort(xs)
		xs = slices.Compact(xs)
		for j := 0; j+1 < len(xs); j++ {
			x := (xs[j] + xs[j+1]) / 2
			here = here[:0]
			for _, b := range active {
				if b.X <= x && x < b.X+b.W {
					here = append(here, b)
				}
			}
			if len(here) == 0 || x < 0 || y < 0 || x >= width {
				continue
			}
			k, area := t.key(here), (xs[j+1]-xs[j])*(ys[i+1]-ys[i])
			if area > best[k].area {
				best[k] = cell{Point{x, y}, area}
			}
		}
	}
	keys = slices.Collect(maps.Keys(best))
	// The largest ones when there are too many; a missing one is answered from
	// the boxes. The order does not depend on the seed.
	slices.SortFunc(keys, func(a, b uint64) int {
		p, q := best[a], best[b]
		return cmp.Or(cmp.Compare(q.area, p.area), cmp.Compare(p.at.Y, q.at.Y), cmp.Compare(p.at.X, q.at.X))
	})
	keys = keys[:min(len(keys), limit)]
	for _, k := range keys {
		points = append(points, best[k].at)
	}
	return keys, points
}

func (t *Still) cell(p Point) uint64 {
	var here []cellBox
	for _, b := range t.boxes {
		if b.Y > p.Y {
			break
		}
		if p.Y < b.Y+b.H && b.X <= p.X && p.X < b.X+b.W {
			here = append(here, b)
		}
	}
	return t.key(here)
}

// key names a set of boxes, in the order of boxes.
func (t *Still) key(here []cellBox) uint64 {
	var h maphash.Hash
	h.SetSeed(t.seed)
	for _, b := range here {
		h.Write([]byte{byte(b.id), byte(b.id >> 8), byte(b.id >> 16)})
	}
	return h.Sum64()
}
