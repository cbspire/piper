package engine

import (
	"image"
	"math"
	"slices"

	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/model"
)

// Verification status.
//
// Both measures come from the same comparison as the report, alignment
// included, so a fix that moves the rest of the page is not punished for the
// displacement and cannot hide it either.
//
//	failed      nothing could be measured, or the page changed by itself by at
//	            least as much as the effect that was measured
//	regressed   the area, or the page as a whole, has more changed pixels
//	resolved    the area lost at least 95% of its changed pixels and the rest
//	            of the page did not get worse
//	improved    the area lost at least 10%; or less, but more than noise, and
//	            the page lost as much: other differences share the area, which
//	            says nothing against the fix
//	unchanged   everything in between
const (
	resolvedAt = 0.95
	improvedAt = 0.10
	// More changed pixels than this fraction count as worse. Below it is noise
	// from anti-aliasing and from the alignment picking another row.
	worseBy = 0.02

	// anchorSlack is how far, in CSS pixels, a strip that exists only in the
	// target can be from the area of a finding and still belong to it.
	anchorSlack = 8.0

	maxCSS = 64 << 10

	// clearlyImproved ends the search among the candidate fixes of a finding.
	clearlyImproved = 0.8
)

// area is what a finding covers, in reference coordinates.
type area struct {
	rects []image.Rectangle // device pixels
	spans [][2]float64      // vertical extent in CSS pixels, for target-only strips
}

// newArea collects the regions of a finding, or its elements when it has none.
// bands are those of the comparison the regions come from.
func newArea(f *model.Finding, regions []model.Region, bands []model.Band, dpr float64) area {
	var a area
	add := func(r model.Rect) {
		if d := toDevice(r, dpr); !d.Empty() {
			a.rects = append(a.rects, d)
			a.spans = append(a.spans, [2]float64{r.Y, r.Y + r.H})
		}
	}
	addTarget := func(r model.Rect) {
		if parts := toReference(r, bands); len(parts) > 0 {
			for _, p := range parts {
				add(p)
			}
			return
		}
		y := anchor(r.Y, bands)
		a.spans = append(a.spans, [2]float64{y, y})
	}
	wanted := map[string]bool{}
	for _, id := range f.Regions {
		wanted[id] = true
	}
	for _, r := range regions {
		if !wanted[r.ID] {
			continue
		}
		if r.Reference != nil {
			add(*r.Reference)
		} else if r.Target != nil {
			addTarget(*r.Target)
		}
	}
	if len(a.spans) == 0 {
		if f.Reference != nil {
			add(f.Reference.Rect)
		}
		if f.Target != nil {
			addTarget(f.Target.Rect)
		}
	}
	return a
}

// anchor is where a target row that has no counterpart would sit in the
// reference: at the end of the last aligned band above it.
func anchor(y float64, bands []model.Band) float64 {
	at := 0.0
	for _, b := range bands {
		if b.ReferenceY >= 0 && b.TargetY >= 0 && b.TargetY <= y {
			at = math.Max(at, b.ReferenceY+math.Min(b.H, y-b.TargetY))
		}
	}
	return at
}

// count returns the changed pixels of a comparison inside the area.
func (a area) count(c *imaging.Result) int {
	n := 0
	if c.Mask != nil {
		for _, r := range disjoint(a.rects) {
			r = r.Intersect(c.Mask.Bounds())
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					if c.Mask.GrayAt(x, y).Y > 0 {
						n++
					}
				}
			}
		}
	}
	for _, r := range c.Regions { // not in the mask: they have no reference rows
		if r.Reference != nil || r.Target == nil {
			continue
		}
		at := anchor(r.Target.Y, c.Bands)
		for _, s := range a.spans {
			if at >= s[0]-anchorSlack && at <= s[1]+anchorSlack {
				n += r.ChangedPixels
				break
			}
		}
	}
	return n
}

// disjoint covers the same pixels with rectangles that do not overlap, so that
// every pixel counts once.
func disjoint(rects []image.Rectangle) []image.Rectangle {
	var ys []int
	for _, r := range rects {
		ys = append(ys, r.Min.Y, r.Max.Y)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	var out []image.Rectangle
	for i := 1; i < len(ys); i++ {
		var row []image.Rectangle
		for _, r := range rects {
			if !r.Empty() && r.Min.Y <= ys[i-1] && r.Max.Y >= ys[i] {
				row = append(row, image.Rect(r.Min.X, ys[i-1], r.Max.X, ys[i]))
			}
		}
		slices.SortFunc(row, func(a, b image.Rectangle) int { return a.Min.X - b.Min.X })
		for j, r := range row {
			if last := len(out) - 1; j > 0 && r.Min.X <= out[last].Max.X {
				out[last].Max.X = max(out[last].Max.X, r.Max.X)
			} else {
				out = append(out, r)
			}
		}
	}
	return out
}

func (a area) overlaps(b area) bool {
	for _, r := range a.rects {
		if slices.ContainsFunc(b.rects, r.Overlaps) {
			return true
		}
	}
	return false
}

// judge applies the thresholds documented above. elsewhere and page are the
// growth of changed pixels outside the area and in the whole page.
func judge(before, after, elsewhere, page, pageBefore, minArea int) (status string, improvement float64) {
	slack := func(n int) int { return max(minArea, 1, int(float64(n)*worseBy)) }
	switch {
	case before > 0:
		improvement = float64(before-after) / float64(before)
	case after > slack(0):
		improvement = -1
	}
	switch {
	case after-before > slack(before), page > slack(pageBefore):
		return "regressed", improvement
	case before == 0:
		return "unchanged", improvement
	case improvement >= resolvedAt && elsewhere <= slack(pageBefore-before):
		return "resolved", improvement
	case improvement >= improvedAt, before-after > slack(before) && float64(-page) >= 0.9*float64(before-after):
		return "improved", improvement
	}
	return "unchanged", improvement
}

func abs(n int) int { return max(n, -n) }
