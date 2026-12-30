package engine

import (
	"context"
	"image"
	"math"
	"slices"

	"github.com/cbspire/piper/internal/model"
)

const (
	samplesPerRegion = 9
	samplesTotal     = 300 // for each side
)

// point is a position in the document, in CSS pixels.
type point struct{ X, Y float64 }

// sample is a point of a changed area, on the sides where the area exists.
type sample struct {
	region   string
	ref, tgt *point
}

// samples chooses where to ask the browser what it painted: on pixels that
// changed, spread over each region, and at its centre. Large regions go first
// because the total is bounded.
func samples(regions []model.Region, mask *image.Gray, dpr float64) []sample {
	order := slices.Clone(regions)
	slices.SortStableFunc(order, func(a, b model.Region) int { return b.ChangedPixels - a.ChangedPixels })
	var out []sample
	for _, r := range order {
		if len(out) >= samplesTotal {
			break
		}
		n := min(samplesPerRegion, samplesTotal-len(out))
		if r.Reference == nil {
			if r.Target != nil { // not in the mask: a plain grid
				for _, p := range spread(*r.Target, nil, dpr, n) {
					out = append(out, sample{region: r.ID, tgt: &p})
				}
			}
			continue
		}
		for _, p := range spread(*r.Reference, mask, dpr, n) {
			s := sample{region: r.ID, ref: &p}
			if t := r.Target; t != nil {
				s.tgt = &point{t.X + share(p.X-r.Reference.X, r.Reference.W)*t.W, t.Y + share(p.Y-r.Reference.Y, r.Reference.H)*t.H}
			}
			out = append(out, s)
		}
	}
	return out
}

func share(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return min(1, max(0, part/whole))
}

// spread returns up to n distinct points of a rectangle: one changed pixel for
// each cell of a 3 by 3 grid, the middle cell first, then the centre. Without
// a mask it returns the centres of the cells.
func spread(r model.Rect, mask *image.Gray, dpr float64, n int) []point {
	var out []point
	add := func(p point) {
		if len(out) < n && !slices.ContainsFunc(out, func(q point) bool { return math.Abs(p.X-q.X) < 1 && math.Abs(p.Y-q.Y) < 1 }) {
			out = append(out, p)
		}
	}
	centre := point{r.X + r.W/2, r.Y + r.H/2}
	for _, cell := range [9][2]int{{1, 1}, {0, 0}, {2, 2}, {2, 0}, {0, 2}, {1, 0}, {1, 2}, {0, 1}, {2, 1}} {
		c := model.Rect{X: r.X + float64(cell[0])*r.W/3, Y: r.Y + float64(cell[1])*r.H/3, W: r.W / 3, H: r.H / 3}
		if mask == nil {
			add(point{c.X + c.W/2, c.Y + c.H/2})
			continue
		}
		if x, y, ok := changedNearCentre(mask, toDevice(c, dpr)); ok {
			add(point{(float64(x) + 0.5) / dpr, (float64(y) + 0.5) / dpr})
		}
	}
	add(centre)
	return out
}

// changedNearCentre finds the changed pixel closest to the middle of an area.
// Large areas are read with a step, which can miss isolated pixels only.
func changedNearCentre(mask *image.Gray, area image.Rectangle) (x, y int, ok bool) {
	area = area.Intersect(mask.Bounds())
	if area.Empty() {
		return 0, 0, false
	}
	step := max(1, max(area.Dx(), area.Dy())/200)
	cx, cy := (area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2
	best := math.MaxInt
	for py := area.Min.Y; py < area.Max.Y; py += step {
		row := mask.Pix[mask.PixOffset(area.Min.X, py):]
		for i := 0; i < area.Dx(); i += step {
			if row[i] == 0 {
				continue
			}
			dx, dy := area.Min.X+i-cx, py-cy
			if d := dx*dx + dy*dy; d < best {
				best, x, y, ok = d, area.Min.X+i, py, true
			}
		}
	}
	return x, y, ok
}

// hitTest asks both browsers which elements are at the samples and returns the
// node indexes by region, topmost first. The snapshot boxes are enough to go
// on, so a side that fails only gives a warning.
func hitTest(ctx context.Context, sides [2]*capturedSide, all []sample) (hits [2]map[string][]int, warnings []string, err error) {
	var failed [2]bool
	err = both(ctx, func(ctx context.Context, i int) error {
		hits[i] = map[string][]int{}
		var points []point
		var regions []string
		for _, s := range all {
			p := s.ref
			if i == 1 {
				p = s.tgt
			}
			if p != nil {
				points, regions = append(points, *p), append(regions, s.region)
			}
		}
		if len(points) == 0 {
			return nil
		}
		ids, err := sides[i].asks().HitTest(ctx, points)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || len(ids) != len(points) {
			failed[i] = true
			return nil
		}
		hits[i] = nodesByRegion(sides[i].page, regions, ids)
		return nil
	})
	if err != nil {
		return hits, nil, err
	}
	for i, s := range sides {
		if failed[i] {
			warnings = append(warnings, s.name+": the browser could not tell which elements are in the changed areas, so only their boxes were used.")
		}
	}
	return hits, warnings, nil
}

func nodesByRegion(p *model.Page, regions []string, ids [][]int64) map[string][]int {
	index := make(map[int64]int, len(p.Nodes))
	for i := range p.Nodes {
		if id := p.Nodes[i].BackendID; id != 0 {
			if _, dup := index[id]; !dup {
				index[id] = i
			}
		}
	}
	out := map[string][]int{}
	seen := map[string]map[int]bool{}
	// Level by level: the topmost elements of all the points come first.
	for level, more := 0, true; more; level++ {
		more = false
		for i, stack := range ids {
			if level >= len(stack) {
				continue
			}
			more = true
			n, ok := index[stack[level]]
			r := regions[i]
			if !ok || seen[r][n] {
				continue
			}
			if seen[r] == nil {
				seen[r] = map[int]bool{}
			}
			seen[r][n] = true
			out[r] = append(out[r], n)
		}
	}
	return out
}
