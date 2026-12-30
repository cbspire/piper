package capture

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

// maxHits is how many elements HitTest returns for a point.
const maxHits = 8

// Point is a position in the document, in CSS pixels.
type Point struct{ X, Y float64 }

// HitTest returns, for each point, the backend ids of the elements painted
// there in the last Capture, topmost first. It asks the browser in one round
// trip and leaves the page as it was.
func (s *Session) HitTest(ctx context.Context, points []Point) ([][]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.captured == nil {
		return nil, errors.New("HitTest needs a Capture before")
	}
	if len(points) == 0 {
		return nil, nil
	}
	ctx, done := s.operation(ctx)
	defer done()
	found, err := s.found(ctx, points)
	if err != nil {
		return nil, err
	}
	if s.asked == nil {
		s.asked = map[Point][]int{}
	}
	out := make([][]int64, len(points))
	for i, p := range points {
		s.asked[p] = found[i]
		out[i] = s.captured.painted(p, slices.Clone(found[i]))
	}
	return out, nil
}

// found asks the browser for the nodes at each point, topmost first.
func (s *Session) found(ctx context.Context, points []Point) ([][]int, error) {
	m, err := s.metrics(ctx)
	if err != nil {
		return nil, err
	}

	order := make([]int, len(points))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(points[a].Y, points[b].Y) })
	sorted := make([][2]float64, len(points))
	for i, k := range order {
		sorted[i] = [2]float64{points[k].X / m.scale, points[k].Y / m.scale}
	}
	// A few more than needed, because some are dropped below.
	paths, err := eval[[][]string](ctx, s, "hits(%s, %s)", sorted, 2*maxHits)
	if err != nil {
		return nil, err
	}
	out := make([][]int, len(points))
	for i, k := range order {
		var found []int
		if i < len(paths) {
			for _, p := range paths[i] {
				if n := s.captured.locate(p); n >= 0 && !slices.Contains(found, n) {
					found = append(found, n)
				}
			}
		}
		out[k] = found
	}
	return out, nil
}

// locate follows a path of page.js and returns the nearest known node, or -1.
func (ix *index) locate(path string) int {
	at := ix.root
	for step := range strings.SplitSeq(path, "/") {
		if step == "" || at < 0 {
			break
		}
		k, err := strconv.Atoi(step)
		if err != nil {
			return -1
		}
		r := &ix.raw[at]
		switch {
		case k == -1:
			at = r.shadow
		case k == -2:
			at = r.frame
		case k < len(r.elements):
			at = r.elements[k]
		default:
			at = -1
		}
	}
	for at >= 0 {
		if n := ix.raw[at].node; n >= 0 {
			return n
		}
		at = ix.raw[at].parent
	}
	return -1
}

// painted corrects what the browser found for a point. Below the fold it had
// to scroll, which moves fixed and sticky elements away from where the
// screenshot shows them.
func (ix *index) painted(p Point, found []int) []int64 {
	found = slices.DeleteFunc(found, func(n int) bool { return ix.nodes[n].Fixed && !holds(ix.nodes[n].Rect, p) })
	unknown := len(found) == 0
	for i, n := range ix.nodes {
		if (unknown || n.Fixed) && n.Kind == model.KindElement && n.Visible && holds(n.Rect, p) && !slices.Contains(found, i) {
			at := len(found)
			for k, f := range found {
				if ix.nodes[f].Paint < n.Paint || ix.nodes[f].Paint == n.Paint && f < i {
					at = k
					break
				}
			}
			found = slices.Insert(found, at, i)
		}
	}
	out := make([]int64, 0, maxHits)
	for _, n := range found[:min(len(found), maxHits)] {
		out = append(out, ix.nodes[n].BackendID)
	}
	return out
}

func holds(r model.Rect, p Point) bool {
	return p.X >= r.X-0.5 && p.Y >= r.Y-0.5 && p.X < r.X+r.W+0.5 && p.Y < r.Y+r.H+0.5
}
