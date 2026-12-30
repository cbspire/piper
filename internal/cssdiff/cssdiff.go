// Package cssdiff compares computed styles after normalising the notations
// that render the same.
package cssdiff

import (
	"math"
	"strings"
	"unicode"

	"github.com/cbspire/piper/internal/model"
)

// Categories of model.StyleDiff.
const (
	Typography = "typography"
	Layout     = "layout"
	Appearance = "appearance"
)

var category = func() map[string]string {
	m := make(map[string]string, len(Properties))
	group := Typography
	for _, p := range Properties {
		switch p {
		case "display":
			group = Layout
		case "background-color":
			group = Appearance
		}
		m[p] = group
	}
	return m
}()

// CategoryOf returns the category of a longhand, "layout" when unknown.
func CategoryOf(property string) string {
	if c, ok := category[property]; ok {
		return c
	}
	return Layout
}

// glyphProperties is what changes the pixels of a run of text.
var glyphProperties = map[string]bool{
	"font-family": true, "font-size": true, "font-weight": true, "font-style": true, "font-stretch": true,
	"font-variant-caps": true, "line-height": true, "letter-spacing": true, "word-spacing": true, "color": true,
	"text-transform": true, "text-shadow": true, "text-decoration-line": true, "text-decoration-color": true,
	"text-decoration-style": true, "text-decoration-thickness": true, "white-space": true, "word-break": true,
	"overflow-wrap": true, "-webkit-text-fill-color": true,
}

// Compare returns the differences between two nodes. For text nodes it only
// looks at what affects glyphs. A property missing on one side was not
// captured and is skipped.
func Compare(ref, tgt *model.Node) []model.StyleDiff {
	if ref == nil || tgt == nil {
		return nil
	}
	c := comparison{ref: ref, tgt: tgt, text: ref.Kind == model.KindText && tgt.Kind == model.KindText}
	var out []model.StyleDiff
	for _, p := range Properties {
		if c.text && !glyphProperties[p] {
			continue
		}
		a, okA := ref.Style[p]
		b, okB := tgt.Style[p]
		geometry := !c.text && (p == "width" || p == "height")
		if !geometry && (!okA || !okB || a == b) {
			continue
		}
		d := model.StyleDiff{Property: p, Reference: a, Target: b, Category: category[p]}
		if c.differs(&d) {
			out = append(out, d)
		}
	}
	return out
}

type comparison struct {
	ref, tgt *model.Node
	text     bool
}

// both applies a predicate to the two nodes and tells if it holds for any.
func (c *comparison) any(f func(*model.Node) bool) bool { return f(c.ref) || f(c.tgt) }
func (c *comparison) all(f func(*model.Node) bool) bool { return f(c.ref) && f(c.tgt) }

// differs decides whether the values differ after normalisation, and fills
// Visual. It can rewrite the values to what is really rendered.
func (c *comparison) differs(d *model.StyleDiff) bool {
	p, a, b := d.Property, d.Reference, d.Target
	d.Visual = true
	if d.Category == Typography && !c.text {
		d.Visual = c.any(showsText)
	}
	switch p {
	case "font-family":
		return FirstFamily(a) != FirstFamily(b)
	case "font-weight":
		return weight(a) != weight(b)
	case "font-size":
		return !sameValue(a, b, 0.06)
	case "font-stretch":
		return !sameValue(swap(a, "normal", "100%"), swap(b, "normal", "100%"), 0.1)
	case "line-height":
		return c.lineHeight(a, b)
	case "letter-spacing", "word-spacing":
		return !sameValue(swap(a, "normal", "0px"), swap(b, "normal", "0px"), 0.02)
	case "color":
		if c.all(hasOwnFill) {
			d.Visual = false
		}
		return !sameValue(a, b, 0)
	case "-webkit-text-fill-color":
		return c.any(hasOwnFill) && !sameValue(a, b, 0)
	case "text-align":
		if c.all(isInline) {
			d.Visual = false
		}
		return textAlign(c.ref) != textAlign(c.tgt)
	case "text-transform":
		if c.text && Transform(a, c.ref.Text) == Transform(b, c.tgt.Text) {
			d.Visual = false
		}
		return true
	case "text-decoration-color", "text-decoration-style", "text-decoration-thickness":
		if !c.all(decorated) {
			return false
		}
		return !sameValue(a, b, 0.2)
	case "text-shadow", "box-shadow":
		return !sameValue(Shadow(a), Shadow(b), 0.3)
	case "white-space", "word-break", "overflow-wrap":
		d.Visual = c.text && len(c.ref.LineRects) != len(c.tgt.LineRects)
		return true
	case "text-overflow":
		d.Visual = false
		return c.any(func(n *model.Node) bool { return n.Style["overflow-x"] != "visible" })
	case "list-style-type":
		return c.any(isListItem)
	case "list-style-position":
		return c.all(func(n *model.Node) bool { return isListItem(n) && n.Style["list-style-type"] != "none" })

	case "display":
		d.Visual = a == "none" || b == "none"
		return true
	case "position", "float", "clear", "box-sizing", "overflow-x", "overflow-y", "direction", "aspect-ratio",
		"order", "flex-grow", "flex-shrink", "align-self", "justify-self",
		"grid-column-start", "grid-column-end", "grid-row-start", "grid-row-end":
		d.Visual = false
		return !sameValue(a, b, 0.004)
	case "z-index":
		d.Visual = false
		return c.any(positioned)
	case "flex-basis", "min-width", "min-height", "max-width", "max-height":
		d.Visual = false
		if strings.HasPrefix(p, "min-") {
			a, b = swap(a, "auto", "0px"), swap(b, "auto", "0px")
		}
		if (p == "max-width" || p == "min-width" || p == "min-height" || p == "max-height") && c.all(isInline) {
			return false
		}
		return !sameValue(a, b, 0.3)
	case "width", "height":
		x, y := c.ref.Rect.W, c.tgt.Rect.W
		if p == "height" {
			x, y = c.ref.Rect.H, c.tgt.Rect.H
		}
		d.Reference, d.Target = FormatPx(x), FormatPx(y)
		d.Visual = c.any(PaintsBox)
		return math.Abs(x-y) > 0.5
	case "top", "right", "bottom", "left":
		if !c.all(positioned) {
			return false
		}
		return !sameValue(swap(a, "auto", "0px"), swap(b, "auto", "0px"), 0.5)
	case "margin-top", "margin-bottom", "padding-top", "padding-bottom":
		if c.all(isInline) {
			if strings.HasPrefix(p, "margin") {
				return false
			}
			d.Visual = c.any(PaintsBox)
		}
		return !sameValue(swap(a, "auto", "0px"), swap(b, "auto", "0px"), 0.3)
	case "margin-left", "margin-right", "padding-left", "padding-right":
		return !sameValue(swap(a, "auto", "0px"), swap(b, "auto", "0px"), 0.3)
	case "row-gap", "column-gap":
		if !c.any(isGapped) {
			return false
		}
		d.Reference, d.Target = gap(c.ref, a), gap(c.tgt, b)
		d.Visual = len(c.ref.Children) > 1 || len(c.tgt.Children) > 1
		return !sameValue(d.Reference, d.Target, 0.3)
	case "flex-direction", "flex-wrap":
		d.Visual = len(c.ref.Children) > 1 || len(c.tgt.Children) > 1
		return c.all(isFlex)
	case "justify-content", "align-items", "align-content", "justify-items":
		if !c.any(isGapped) {
			return false
		}
		return Alignment(p, a) != Alignment(p, b)
	case "grid-template-columns", "grid-template-rows", "grid-auto-flow":
		if !c.all(isGrid) {
			return false
		}
		return !sameValue(a, b, 0.6)
	case "vertical-align":
		return c.any(func(n *model.Node) bool {
			return strings.HasPrefix(n.Style["display"], "inline") || n.Style["display"] == "table-cell"
		}) && !sameValue(a, b, 0.3)

	case "background-image", "mask-image", "filter", "backdrop-filter", "clip-path":
		return !sameValue(a, b, 0.3)
	case "background-size", "background-position-x", "background-position-y", "background-repeat",
		"background-origin", "background-attachment", "background-blend-mode":
		if !c.all(func(n *model.Node) bool { return !none(n.Style["background-image"]) }) {
			return false
		}
		return !sameValue(a, b, 0.3)
	case "background-clip":
		return c.all(PaintsBox) && !sameValue(a, b, 0)
	case "transform", "translate", "rotate", "scale":
		return !sameValue(identity(a), identity(b), 0.3)
	case "opacity":
		return !sameValue(a, b, 0)
	case "outline-width":
		x, y := edge(c.ref, "outline"), edge(c.tgt, "outline")
		d.Reference, d.Target = FormatPx(x), FormatPx(y)
		return math.Abs(x-y) > 0.2
	case "outline-style", "outline-color", "outline-offset":
		return edge(c.ref, "outline") > 0 && edge(c.tgt, "outline") > 0 && !sameValue(a, b, 0.3)
	case "object-fit", "object-position":
		return c.all(replaced) && !sameValue(a, b, 0.3)
	case "fill", "stroke":
		return c.all(isSVG) && !sameValue(a, b, 0.1)
	case "stroke-width":
		return c.all(func(n *model.Node) bool { return isSVG(n) && !none(n.Style["stroke"]) }) && !sameValue(a, b, 0.1)
	}
	if side, ok := strings.CutPrefix(p, "border-"); ok {
		if strings.HasSuffix(p, "-radius") {
			x, y := Radius(c.ref, p), Radius(c.tgt, p)
			d.Visual = c.any(func(n *model.Node) bool { return PaintsBox(n) || n.Style["overflow-x"] != "visible" })
			return math.Abs(x-y) > 0.4
		}
		name := side[:strings.IndexByte(side, '-')]
		x, y := edge(c.ref, "border-"+name), edge(c.tgt, "border-"+name)
		seen := func(n *model.Node) bool {
			col, ok := ParseColor(n.Style["border-"+name+"-color"])
			return edge(n, "border-"+name) > 0 && (!ok || !col.Transparent())
		}
		d.Visual = c.any(seen)
		if strings.HasSuffix(p, "-width") {
			d.Reference, d.Target = FormatPx(x), FormatPx(y)
			return math.Abs(x-y) > 0.2
		}
		return x > 0 && y > 0 && !sameValue(a, b, 0)
	}
	return !sameValue(a, b, 0.3)
}

// lineHeight tells whether two line heights differ. "normal" depends on the
// font, but it is the height of the line box when nothing else sets it.
func (c *comparison) lineHeight(a, b string) bool {
	x, okA := LineHeight(c.ref)
	y, okB := LineHeight(c.tgt)
	if okA && okB {
		tol := 0.15
		if a == "normal" || b == "normal" {
			tol = 1.01 // glyph boxes are rounded to whole pixels
		}
		return math.Abs(x-y) > tol
	}
	// Unknown for elements: do not claim a difference when the boxes agree.
	return math.Abs(c.ref.Rect.H-c.tgt.Rect.H) > 0.5
}

// LineHeight returns the used line height in pixels when it is known.
func LineHeight(n *model.Node) (float64, bool) {
	if v, ok := Px(n.Style["line-height"]); ok {
		return v, true
	}
	if n.Style["line-height"] == "normal" && n.Kind == model.KindText && len(n.LineRects) > 0 {
		if k := len(n.LineRects); k > 1 {
			if pitch := (n.LineRects[k-1].Y - n.LineRects[0].Y) / float64(k-1); pitch > 1 {
				return pitch, true
			}
		}
		return n.LineRects[0].H, true
	}
	return 0, false
}

// FirstFamily is the normalised first family of a font stack.
func FirstFamily(s string) string {
	parts := splitTop(s, ',')
	if len(parts) == 0 {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(strings.Trim(parts[0], `"'`)), " "))
}

// Transform applies a text-transform the way it is rendered, roughly.
func Transform(transform, text string) string {
	switch transform {
	case "uppercase":
		return strings.ToUpper(text)
	case "lowercase":
		return strings.ToLower(text)
	case "capitalize":
		prev := ' '
		return strings.Map(func(r rune) rune {
			out := r
			if !unicode.IsLetter(prev) && !unicode.IsDigit(prev) && prev != '\'' && prev != '’' {
				out = unicode.ToUpper(r)
			}
			prev = r
			return out
		}, text)
	}
	return text
}

// Shadow drops the layers that paint nothing; "none" when nothing is left.
func Shadow(s string) string {
	if none(s) {
		return "none"
	}
	var keep []string
	for _, layer := range splitTop(s, ',') {
		visible, sized := true, false
		var col string
		var rest []string
		for _, t := range splitTop(layer, ' ') {
			if c, ok := ParseColor(t); ok {
				visible = !c.Transparent()
				col = t
				continue
			}
			if v, _, ok := number(t); ok && v != 0 {
				sized = true
			}
			rest = append(rest, t)
		}
		if visible && sized {
			keep = append(keep, strings.TrimSpace(col+" "+strings.Join(rest, " ")))
		}
	}
	if len(keep) == 0 {
		return "none"
	}
	return strings.Join(keep, ", ")
}

// Radius is the used corner radius in pixels, capped at a full pill.
func Radius(n *model.Node, property string) float64 {
	f := strings.Fields(n.Style[property])
	if len(f) == 0 {
		return 0
	}
	v, unit, _ := number(f[0])
	limit := math.Min(n.Rect.W, n.Rect.H) / 2
	if unit == "%" {
		v = v * n.Rect.W / 100
	}
	if limit <= 0 {
		return v
	}
	return math.Min(v, limit)
}

// PaintsBox tells whether the element itself paints a visible box: a
// background, a border, a shadow or an outline.
func PaintsBox(n *model.Node) bool {
	s := n.Style
	if c, ok := ParseColor(s["background-color"]); ok && !c.Transparent() {
		return true
	}
	if !none(s["background-image"]) || Shadow(s["box-shadow"]) != "none" {
		return true
	}
	for _, e := range [...]string{"border-top", "border-right", "border-bottom", "border-left", "outline"} {
		if edge(n, e) > 0 {
			if c, ok := ParseColor(s[e+"-color"]); !ok || !c.Transparent() {
				return true
			}
		}
	}
	return false
}

// EdgeWidth is the used width of "border-top", "outline" and so on.
func EdgeWidth(n *model.Node, edgeName string) float64 { return edge(n, edgeName) }

func edge(n *model.Node, name string) float64 {
	if none(n.Style[name+"-style"]) || n.Style[name+"-style"] == "hidden" {
		return 0
	}
	if c, ok := ParseColor(n.Style[name+"-color"]); name == "outline" && ok && c.A == 0 {
		return 0 // it takes no space, so it is as if it were not there
	}
	v, _ := Px(n.Style[name+"-width"])
	return v
}

// Alignment maps the many spellings of flex and grid alignment on one.
func Alignment(property, v string) string {
	v = strings.TrimPrefix(strings.TrimPrefix(v, "safe "), "unsafe ")
	switch v {
	case "flex-start", "flow-start", "start", "left", "self-start":
		return "start"
	case "flex-end", "flow-end", "end", "right", "self-end":
		return "end"
	case "normal", "", "auto", "legacy", "stretch":
		if property == "justify-content" {
			return "start"
		}
		return "stretch"
	}
	return v
}

func textAlign(n *model.Node) string {
	v := strings.TrimPrefix(n.Style["text-align"], "-webkit-")
	rtl := n.Style["direction"] == "rtl"
	switch v {
	case "start", "match-parent", "", "auto":
		if rtl {
			return "right"
		}
		return "left"
	case "end":
		if rtl {
			return "left"
		}
		return "right"
	}
	return v
}

// TextAlign is the physical text alignment of a node.
func TextAlign(n *model.Node) string { return textAlign(n) }

func gap(n *model.Node, v string) string {
	if !isGapped(n) || v == "normal" || v == "auto" {
		return "0px"
	}
	return v
}

func swap(v, from, to string) string {
	if v == from {
		return to
	}
	return v
}

func none(v string) bool { return v == "" || v == "none" }

func identity(v string) string {
	switch strings.ReplaceAll(v, " ", "") {
	case "", "none", "matrix(1,0,0,1,0,0)", "0px", "0deg", "1":
		return "none"
	}
	return v
}

func weight(v string) string { return swap(swap(v, "normal", "400"), "bold", "700") }

func hasOwnFill(n *model.Node) bool {
	f, ok := n.Style["-webkit-text-fill-color"]
	return ok && !sameValue(f, n.Style["color"], 0)
}
func decorated(n *model.Node) bool {
	return !strings.HasPrefix(n.Style["text-decoration-line"], "none") && n.Style["text-decoration-line"] != ""
}
func isInline(n *model.Node) bool { return n.Style["display"] == "inline" && !replaced(n) }
func isListItem(n *model.Node) bool {
	return n.Style["display"] == "list-item"
}
func isFlex(n *model.Node) bool { return strings.HasSuffix(n.Style["display"], "flex") }
func isGrid(n *model.Node) bool { return strings.HasSuffix(n.Style["display"], "grid") }
func isGapped(n *model.Node) bool {
	return isFlex(n) || isGrid(n)
}
func positioned(n *model.Node) bool {
	return n.Style["position"] != "static" && n.Style["position"] != ""
}
func replaced(n *model.Node) bool {
	switch n.Tag {
	case "img", "video", "canvas", "iframe", "object", "embed", "svg", "picture":
		return true
	}
	return false
}
func isSVG(n *model.Node) bool {
	switch n.Tag {
	case "svg", "path", "circle", "rect", "line", "polyline", "polygon", "ellipse", "g", "use", "text":
		return true
	}
	return false
}
func showsText(n *model.Node) bool {
	switch n.Tag {
	case "input", "textarea", "select", "button":
		return true
	}
	return len(n.Children) > 0 || n.Text != ""
}
