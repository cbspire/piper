package engine

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

const (
	// around an element, more than its shadows: glyphs that leave their line, and
	// the corners of a box that changed its height.
	paintMargin = 64.0
	// spansMax is how many parts of a page are taken alone.
	spansMax = 4
	// spanGap joins parts that are closer than this: one picture costs more
	// than some more pixels.
	spanGap = 400.0
	// regional is the share of a page up to which taking only the parts pays.
	regional = 0.5
)

// native are elements that paint without a background, border or image.
var native = map[string]bool{
	"iframe": true, "frame": true, "canvas": true, "video": true, "audio": true, "object": true, "embed": true, "input": true, "textarea": true,
	"select": true, "button": true, "progress": true, "meter": true, "hr": true, "li": true, "summary": true, "fieldset": true, "marquee": true,
}

// reach are the declared properties whose effect is not bounded by the boxes of
// the snapshot, or that can change what is under an element without changing
// anything the snapshot tells.
var reach = map[string]bool{
	"filter": true, "backdrop-filter": true, "mix-blend-mode": true, "isolation": true, "background-attachment": true, "clip-path": true,
	"mask-image": true, "perspective": true, "transform-style": true, "contain": true, "content-visibility": true, "will-change": true,
	"text-shadow": true, "border-image-source": true, "zoom": true, "content": true,
}

// touched returns the parts of a page, as wide as the page and from top to
// bottom, outside of which two documents of it paint the same. ok is false when
// the documents do not say so.
func touched(before, after *model.Page, declared map[string]bool) (spans []model.Rect, ok bool) {
	if len(before.Nodes) == 0 || before.Width != after.Width {
		return nil, false
	}
	for p := range declared {
		if _, known := before.Nodes[0].Style[p]; reach[p] || !known && !anyHas(before, p) {
			return nil, false
		}
	}
	var out [][2]float64
	add := func(from, to float64) { out = append(out, [2]float64{from - paintMargin, to + paintMargin}) }
	whole := func(n *model.Node) {
		if r, m := n.Rect, shadow(n); r.W > 0 && r.H > 0 {
			add(r.Y-m, r.Y+r.H+m)
		}
	}
	now := byID(after)
	seen := map[int64]bool{}
	styled := make([]bool, len(before.Nodes)) // itself or around it: what it clips or hides can show
	for i := range before.Nodes {
		n := &before.Nodes[i]
		m := now[n.BackendID]
		if n.BackendID == 0 || m == nil {
			if n.Visible {
				if n.BackendID == 0 {
					return nil, false
				}
				whole(n)
			}
			continue
		}
		seen[n.BackendID] = true
		same := maps.Equal(n.Style, m.Style)
		styled[i] = n.Parent >= 0 && styled[n.Parent] || !same && restyles(n, m)
		if n.Rect != m.Rect && (n.Visible || m.Visible) && (hides(n) || hides(m)) {
			if taller(n, m) {
				a, b := n.Rect.Y+n.Rect.H, m.Rect.Y+m.Rect.H
				add(min(a, b), max(a, b)) // what it cuts there
			} else {
				styled[i] = true
			}
		}
		if !n.Visible && !m.Visible {
			continue
		}
		paints := n.Kind != model.KindElement || n.Image != "" || m.Image != "" || native[n.Tag] || drawn(n) || drawn(m)
		moved := n.Rect != m.Rect || !slices.Equal(n.LineRects, m.LineRects)
		switch {
		case !paints:
		case styled[i] || n.Visible != m.Visible || !alike(n, m) || n.Paint != m.Paint && overlaps(n, m):
			whole(n)
			whole(m)
		case !moved:
		case n.Kind == model.KindElement && n.Image == "" && !native[n.Tag] && plain(n) && taller(n, m):
			// Only its lower end is at another place.
			a, b := n.Rect.Y+n.Rect.H, m.Rect.Y+m.Rect.H
			add(min(a, b)-shadow(n), max(a, b)+shadow(n))
		default:
			whole(n)
			whole(m)
		}
	}
	for i := range after.Nodes {
		if m := &after.Nodes[i]; m.Visible && !seen[m.BackendID] {
			whole(m)
		}
	}
	if before.Height != after.Height {
		add(min(before.Height, after.Height), max(before.Height, after.Height))
	}
	slices.SortFunc(out, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	for _, x := range out {
		if n := len(spans); n > 0 && x[0] <= spans[n-1].Y+spans[n-1].H+spanGap {
			spans[n-1].H = max(spans[n-1].H, x[1]-spans[n-1].Y)
			continue
		}
		spans = append(spans, model.Rect{Y: math.Floor(max(0, x[0])), W: before.Width, H: x[1] - math.Floor(max(0, x[0]))})
	}
	return spans, true
}

func anyHas(p *model.Page, prop string) bool {
	return slices.ContainsFunc(p.Nodes, func(n model.Node) bool { _, ok := n.Style[prop]; return ok })
}

// shadow is how far at most the shadows and the outline of a node reach. A blur
// goes on for some more than its radius.
func shadow(n *model.Node) float64 {
	d := 0.0
	for _, p := range [...]string{"box-shadow", "text-shadow", "outline-width", "outline-offset"} {
		for _, f := range strings.Fields(strings.ReplaceAll(n.Style[p], ",", " ")) {
			if v, ok := strings.CutSuffix(f, "px"); ok {
				x, _ := strconv.ParseFloat(v, 64)
				d += 2 * math.Abs(x)
			}
		}
	}
	return d
}

// taller tells whether only the height of a box is another one.
func taller(n, m *model.Node) bool {
	return n.Rect.X == m.Rect.X && n.Rect.Y == m.Rect.Y && n.Rect.W == m.Rect.W
}

// hides tells whether a box cuts what is in it.
func hides(n *model.Node) bool {
	for _, p := range [...]string{"overflow-x", "overflow-y"} {
		if v := n.Style[p]; v != "" && v != "visible" {
			return true
		}
	}
	return false
}

// restyles tells whether the change of an element can show or hide what is in it,
// or change how it looks, although its own node stays the same.
func restyles(n, m *model.Node) bool {
	for _, p := range [...]string{"overflow-x", "overflow-y", "opacity", "visibility", "position", "z-index", "transform", "border-top-left-radius",
		"border-top-right-radius", "border-bottom-left-radius", "border-bottom-right-radius", "display", "color-scheme"} {
		if n.Style[p] != m.Style[p] {
			return true
		}
	}
	return false
}

// alike tells whether two states of a node look the same apart from where
// they are.
func alike(n, m *model.Node) bool {
	if n.Image != m.Image || n.Text != m.Text {
		return false
	}
	for p, v := range n.Style {
		if m.Style[p] != v && !movers[p] {
			return false
		}
	}
	return len(n.Style) == len(m.Style)
}

// overlaps: the order of painting is a number that shifts for all the nodes
// after a new layer, and only matters for those that others can cover.
func overlaps(n, m *model.Node) bool {
	return n.Fixed || m.Fixed || n.Style["position"] != "static" || m.Style["position"] != "static" || n.Style["z-index"] != m.Style["z-index"]
}

// plain is a box whose upper part does not depend on its height.
func plain(n *model.Node) bool {
	img := n.Style["background-image"]
	return (img == "" || img == "none") && (n.Style["transform"] == "" || n.Style["transform"] == "none")
}
