package match

import (
	"cmp"
	"math"
	"slices"

	"github.com/cbspire/piper/internal/model"
)

// places pairs what is still alone on both pages and is seen in the same place
// with the same look, whatever wraps it: the last chance before something is
// called missing on one page and extra on the other.
func (m *matcher) places() {
	list := func(s *side) (out []int) {
		for i := range s.nodes {
			n := &s.nodes[i]
			if s.seed[i] && s.to[i] < 0 && n.Kind == model.KindElement && s.paints(i) && n.Rect.W > 0 && n.Rect.H > 0 {
				out = append(out, i)
			}
		}
		return out
	}
	refs, tgts := list(m.a), list(m.b)
	var all []candidate
	for _, r := range refs {
		a := &m.a.nodes[r]
		up := a.Rect
		up.Y = TargetY(m.bands, up.Y)
		for _, t := range tgts {
			b := &m.b.nodes[t]
			picture := m.a.image[r] != ""
			if picture != (m.b.image[t] != "") || isControl(a) != isControl(b) || (m.a.textLen[r] > 0) != (m.b.textLen[t] > 0) {
				continue
			}
			least := 0.8
			if picture {
				least = 0.4 // an icon that moved by a few pixels overlaps itself less
			}
			if v := overlapShare(up, b.Rect); v >= least {
				all = append(all, candidate{r, t, v, []string{ReasonGeometry}})
			}
		}
	}
	slices.SortStableFunc(all, func(x, y candidate) int {
		return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.r, y.r), cmp.Compare(x.t, y.t))
	})
	for _, c := range all {
		if m.a.to[c.r] < 0 && m.b.to[c.t] < 0 {
			m.add(c.r, c.t, 0.5+0.25*c.score, c.reasons...)
		}
	}
}

// overlapShare is the common area of two boxes over the area they cover.
func overlapShare(a, b model.Rect) float64 {
	w := math.Min(a.X+a.W, b.X+b.W) - math.Max(a.X, b.X)
	h := math.Min(a.Y+a.H, b.Y+b.H) - math.Max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h / (a.W*a.H + b.W*b.H - w*h)
}
