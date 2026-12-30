package analyze

import (
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

// opaque lists the boxes of a page that hide what is under them.
func opaque(p *model.Page) []int {
	var out []int
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.Kind != model.KindElement || !n.Visible || n.Rect.W*n.Rect.H < 400 || n.Tag == "html" || n.Tag == "body" || inlineBox(n) {
			continue
		}
		if o, ok := cssdiff.Px(n.Style["opacity"]); n.Style["opacity"] != "" && ok && o < 0.99 {
			continue
		}
		if n.Tag == "img" && n.Rect.W >= 64 && n.Rect.H >= 64 {
			out = append(out, i) // most pictures of this size have no holes
			continue
		}
		if c, ok := cssdiff.ParseColor(n.Style["background-color"]); ok && c.A > 0.98 {
			out = append(out, i)
		}
	}
	return out
}

// stands tells whether the box of an element is told from what is behind it:
// by a border, a shadow, an image or another colour.
func stands(p *model.Page, i int) bool {
	n := &p.Nodes[i]
	if n.Kind == model.KindText || !cssdiff.PaintsBox(n) {
		return false
	}
	bare := *n
	bare.Style = maps.Clone(n.Style)
	bare.Style["background-color"] = "transparent"
	return cssdiff.PaintsBox(&bare) || n.Parent < 0 || !backdrop(p, i).Equal(backdrop(p, n.Parent))
}

// buried tells whether something opaque is painted over an element. Paint
// order decides; what it contains does not hide it as an element, but see
// backgroundSeen.
func buried(p *model.Page, over []int, i int) bool {
	n := &p.Nodes[i]
	return slices.ContainsFunc(over, func(o int) bool {
		m := &p.Nodes[o]
		return m.Paint > n.Paint && o != i && !inside(p, i, o) && !inside(p, o, i) && contains(m.Rect, n.Rect)
	})
}

// backgroundSeen tells whether some of the background of an element shows
// between the opaque boxes inside it and over it.
func backgroundSeen(p *model.Page, over []int, i int) bool {
	n := &p.Nodes[i]
	const steps = 12
	hidden := 0
	for a := range steps {
		for b := range steps {
			x, y := n.Rect.X+n.Rect.W*(float64(a)+0.5)/steps, n.Rect.Y+n.Rect.H*(float64(b)+0.5)/steps
			if slices.ContainsFunc(over, func(o int) bool {
				m := &p.Nodes[o]
				return o != i && (inside(p, i, o) || m.Paint > n.Paint && !inside(p, o, i)) &&
					x >= m.Rect.X && x <= m.Rect.X+m.Rect.W && y >= m.Rect.Y && y <= m.Rect.Y+m.Rect.H
			}) {
				hidden++
			}
		}
	}
	return hidden < steps*steps*9/10
}

// reach is how far outside its box a shadow or an outline paints.
func reach(n *model.Node) float64 {
	far := 0.0
	if w := cssdiff.EdgeWidth(n, "outline"); w > 0 {
		o, _ := cssdiff.Px(n.Style["outline-offset"])
		far = w + math.Max(0, o)
	}
	for _, layer := range strings.Split(n.Style["box-shadow"], "px,") {
		if strings.Contains(layer, "inset") {
			continue
		}
		sum := 0.0
		for _, f := range strings.Fields(layer) {
			if v, ok := cssdiff.Px(f); ok && strings.HasSuffix(f, "px") {
				sum += math.Abs(v)
			}
		}
		far = math.Max(far, sum)
	}
	return math.Min(far, haloSize)
}

// aroundBox tells whether some region is mostly in the ring that a shadow or
// an outline paints around a pair.
func (a *analysis) aroundBox(r, t *model.Node) bool {
	d := math.Max(reach(r), reach(t))
	if d == 0 {
		return false
	}
	ring := func(g *model.Rect, box model.Rect) bool {
		if g == nil {
			return false
		}
		in := box
		if box.W > 4 && box.H > 4 {
			in = grow(box, -1)
		}
		if contains(*g, box) {
			return true
		}
		all := []model.Rect{*g}
		outer, inner := covered(*g, []model.Rect{grow(box, d+1)}), 0.0
		if contains(in, *g) {
			inner = 1
		} else if covered(in, all) > 0 {
			inner = covered(*g, []model.Rect{in})
		}
		return outer-inner >= 0.1 && outer >= 0.5
	}
	return slices.ContainsFunc(a.Regions, func(g model.Region) bool { return ring(g.Reference, r.Rect) || ring(g.Target, t.Rect) })
}

// imageBox is the part of an element that its background image covers, as far
// as the computed values tell: a small image that does not repeat is at one
// place only.
func imageBox(n *model.Node) model.Rect {
	q := n.Rect
	if n.Style["background-repeat"] != "no-repeat" {
		return q
	}
	size, ok := cssdiff.Px(strings.Split(n.Style["background-size"], " ")[0])
	if !ok || size <= 0 || size >= q.W || strings.HasSuffix(strings.Fields(n.Style["background-size"])[0], "%") {
		return q
	}
	pos := n.Style["background-position-x"]
	switch {
	case strings.Contains(pos, "100%"):
		q.X, q.W = q.X+q.W-3*size-16, 3*size+16
	case pos == "50%":
		q.X, q.W = q.X+q.W/2-size, 2*size
	case pos == "0%" || strings.HasSuffix(pos, "px"):
		off, _ := cssdiff.Px(pos)
		q.W = math.Min(q.W, off+2*size+16)
	}
	return q
}

// ink is the set of colours that an icon is drawn with.
func ink(n *model.Node) string {
	var out []string
	for _, p := range [...]string{"fill", "stroke"} {
		if v := normal(n.Style[p]); v != "" && v != "none" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// turned tells whether two transforms differ by more than a movement.
func turned(x, y string) bool {
	head := func(s string) []string {
		s, ok := strings.CutPrefix(s, "matrix(")
		if f := strings.Split(strings.TrimSuffix(s, ")"), ","); ok && len(f) == 6 {
			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}
			return f[:4]
		}
		return []string{"1", "0", "0", "1"}
	}
	return !slices.Equal(head(x), head(y))
}
