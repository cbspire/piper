// Package pagetest builds synthetic captures for tests: a tiny block, inline
// and flex layout that gives pages consistent geometry and computed styles, and
// a stand-in for the screenshot comparison.
package pagetest

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

// El is an element, or a text when Tag is empty.
type El struct {
	Tag, Class, ID string
	Attrs          map[string]string
	Style          map[string]string
	Text, Image    string
	Kids           []*El
	Hidden         bool

	n    int
	comp map[string]string
}

// E makes an element. css is "property: value; ...", with the shorthands
// padding, margin, border, gap and radius.
func E(tag, class, css string, kids ...*El) *El {
	e := &El{Tag: tag, Class: class, Style: map[string]string{}, Kids: kids}
	for _, d := range strings.Split(css, ";") {
		k, v, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		four := func(format string) {
			for _, s := range [...]string{"top", "right", "bottom", "left"} {
				e.Style[fmt.Sprintf(format, s)] = v
			}
		}
		switch k {
		case "padding", "margin":
			four(k + "-%s")
		case "gap":
			e.Style["row-gap"], e.Style["column-gap"] = v, v
		case "radius":
			for _, c := range [...]string{"top-left", "top-right", "bottom-right", "bottom-left"} {
				e.Style["border-"+c+"-radius"] = v
			}
		case "border":
			f := strings.SplitN(v, " ", 3)
			for _, s := range [...]string{"top", "right", "bottom", "left"} {
				e.Style["border-"+s+"-width"], e.Style["border-"+s+"-style"], e.Style["border-"+s+"-color"] = f[0], f[1], f[2]
			}
		default:
			e.Style[k] = v
		}
	}
	return e
}

// T makes a text.
func T(text string) *El { return &El{Text: text} }

// With sets an attribute.
func (e *El) With(name, value string) *El {
	if e.Attrs == nil {
		e.Attrs = map[string]string{}
	}
	e.Attrs[name] = value
	return e
}

// Img makes an image of a fixed size.
func Img(src string, w, h float64) *El {
	e := E("img", "", fmt.Sprintf("display: inline-block; width: %vpx; height: %vpx", w, h))
	e.Image = src
	return e.With("src", src)
}

var initial = func() map[string]string {
	m := map[string]string{}
	for _, p := range cssdiff.Properties {
		switch {
		case strings.HasPrefix(p, "margin-"), strings.HasPrefix(p, "padding-"), strings.HasSuffix(p, "-radius"),
			strings.HasPrefix(p, "border-") && strings.HasSuffix(p, "-width"):
			m[p] = "0px"
		case strings.HasSuffix(p, "-style"), strings.HasSuffix(p, "-image"), strings.HasPrefix(p, "max-"):
			m[p] = "none"
		case strings.HasSuffix(p, "-color"):
			m[p] = "rgb(0, 0, 0)"
		default:
			m[p] = "none"
		}
	}
	maps.Copy(m, map[string]string{
		"font-family": "Arial", "font-size": "16px", "font-weight": "400", "font-style": "normal", "line-height": "24px",
		"letter-spacing": "normal", "word-spacing": "0px", "color": "rgb(0, 0, 0)", "text-align": "start", "white-space": "normal",
		"display": "block", "position": "static", "top": "auto", "right": "auto", "bottom": "auto", "left": "auto", "z-index": "auto",
		"box-sizing": "border-box", "width": "auto", "height": "auto", "min-width": "auto", "min-height": "auto", "row-gap": "normal", "column-gap": "normal",
		"flex-direction": "row", "flex-wrap": "nowrap", "flex-grow": "0", "flex-shrink": "1", "flex-basis": "auto", "justify-content": "normal",
		"align-items": "normal", "align-self": "auto", "overflow-x": "visible", "overflow-y": "visible", "background-color": "rgba(0, 0, 0, 0)",
		"opacity": "1", "visibility": "visible", "outline-width": "0px", "direction": "ltr", "-webkit-text-fill-color": "",
	})
	return m
}()

// inherits lists the inherited properties the tests use.
var inherits = []string{"font-family", "font-size", "font-weight", "font-style", "line-height", "letter-spacing", "word-spacing", "color", "text-align", "text-transform", "white-space"}

type builder struct {
	page *model.Page
	list []*El
}

// Page lays out the children of a body 1200 pixels wide.
func Page(kids ...*El) *model.Page {
	b := &builder{page: &model.Page{URL: "https://example.test/", Viewport: model.Desktop, Width: 1200}}
	html := E("html", "", "background-color: rgb(255, 255, 255)", E("body", "", "", kids...))
	b.compute(html, nil, -1)
	b.block(html, 0, 0, 1200)
	b.page.Height = b.rect(html).H
	for _, e := range b.list {
		b.page.Nodes[e.n].Style = e.comp
	}
	return b.page
}

func (b *builder) rect(e *El) *model.Rect { return &b.page.Nodes[e.n].Rect }

func (b *builder) compute(e *El, up *El, parent int) {
	e.n = len(b.list)
	b.list = append(b.list, e)
	n := model.Node{BackendID: int64(e.n + 1), Parent: parent, Kind: model.KindElement, Tag: e.Tag, Image: e.Image, Visible: !e.Hidden, Attrs: map[string]string{}}
	maps.Copy(n.Attrs, e.Attrs)
	if e.Tag == "" {
		n.Kind, n.Text, e.comp = model.KindText, e.Text, up.comp
	} else {
		e.comp = maps.Clone(initial)
		if up != nil {
			for _, p := range inherits {
				e.comp[p] = up.comp[p]
			}
		}
		if e.Tag == "span" || e.Tag == "a" || e.Tag == "b" {
			e.comp["display"] = "inline"
		}
		maps.Copy(e.comp, e.Style)
		for _, s := range [...]string{"top", "right", "bottom", "left"} {
			if e.Style["border-"+s+"-color"] == "" {
				e.comp["border-"+s+"-color"] = e.comp["color"]
			}
		}
		e.comp["-webkit-text-fill-color"] = e.comp["color"]
		n.Attrs["class"], n.Attrs["id"] = e.Class, e.ID
		n.Selector = e.Tag
		if parent >= 0 {
			n.Selector = b.page.Nodes[parent].Selector + " > " + e.Tag + ":nth-child(" + strconv.Itoa(len(b.page.Nodes[parent].Children)+1) + ")"
			b.page.Nodes[parent].Children = append(b.page.Nodes[parent].Children, e.n)
		}
	}
	b.page.Nodes = append(b.page.Nodes, n)
	for _, k := range e.Kids {
		k.Hidden = k.Hidden || e.Hidden
		b.compute(k, e, e.n)
	}
}

func num(e *El, prop string) float64 {
	v, _ := cssdiff.Px(e.comp[prop])
	return v
}

func inline(e *El) bool { return e.Tag == "" || strings.HasPrefix(e.comp["display"], "inline") }

// textWidth is half an em for each character.
func textWidth(e *El) float64 {
	return float64(len([]rune(e.Text))) * (num(e, "font-size")/2 + num(e, "letter-spacing"))
}

func edges(e *El, a, z string) float64 {
	return num(e, "padding-"+a) + num(e, "padding-"+z) + num(e, "border-"+a+"-width") + num(e, "border-"+z+"-width")
}

// natural is the width of an element that shrinks to its content.
func natural(e *El) float64 {
	if e.Tag == "" {
		return textWidth(e)
	}
	if w := num(e, "width"); w > 0 {
		return w
	}
	row := strings.HasSuffix(e.comp["display"], "flex") && e.comp["flex-direction"] == "row"
	total, widest, line := 0.0, 0.0, 0.0
	for i, k := range e.Kids {
		w := natural(k) + num(k, "margin-left") + num(k, "margin-right")
		if k.Tag == "" {
			w = natural(k)
		}
		if i > 0 && row {
			total += num(e, "column-gap")
		}
		total += w
		if inline(k) {
			line += w
		} else {
			line = 0
		}
		widest = max(widest, w, line)
	}
	if !row {
		total = widest
	}
	return total + edges(e, "left", "right")
}

// block places a box at x, y with the given outer width.
func (b *builder) block(e *El, x, y, w float64) {
	r := b.rect(e)
	r.X, r.Y, r.W = x, y, w
	ix, iy := x+num(e, "padding-left")+num(e, "border-left-width"), y+num(e, "padding-top")+num(e, "border-top-width")
	iw := w - edges(e, "left", "right")
	h := 0.0
	switch {
	case strings.HasSuffix(e.comp["display"], "flex") && strings.HasPrefix(e.comp["flex-direction"], "row"):
		h = b.row(e, ix, iy, iw)
	default:
		h = b.flow(e, ix, iy, iw)
	}
	r.H = max(h+edges(e, "top", "bottom"), num(e, "min-height"))
	if v := num(e, "height"); v > 0 {
		r.H = v
	}
	e.comp["width"], e.comp["height"] = cssdiff.FormatPx(r.W), cssdiff.FormatPx(r.H)
}

func (b *builder) flow(e *El, x, y, w float64) float64 {
	gap := 0.0
	column := strings.HasSuffix(e.comp["display"], "flex")
	if column {
		gap = num(e, "row-gap")
	}
	at, margin := y, 0.0
	for i := 0; i < len(e.Kids); {
		k := e.Kids[i]
		if i > 0 {
			at += gap
		}
		if inline(k) && !column {
			run := []*El{}
			for i < len(e.Kids) && inline(e.Kids[i]) {
				run = append(run, e.Kids[i])
				i++
			}
			at += margin
			margin = 0
			at += b.line(e, run, x, at, w)
			continue
		}
		i++
		if p := k.comp["position"]; p == "absolute" {
			b.block(k, x+num(k, "left"), y+num(k, "top"), natural(k))
			continue
		}
		mt, mb := num(k, "margin-top"), num(k, "margin-bottom")
		if column {
			at += margin + mt
		} else {
			at += max(margin, mt)
		}
		kw := w - num(k, "margin-left") - num(k, "margin-right")
		if v := num(k, "width"); v > 0 {
			kw = v
		} else if inline(k) {
			kw = min(kw, natural(k))
		}
		if v := num(k, "max-width"); v > 0 {
			kw = min(kw, v)
		}
		kx := x + num(k, "margin-left")
		if k.comp["margin-left"] == "auto" && k.comp["margin-right"] == "auto" {
			m := (w - kw) / 2
			kx = x + m
			k.comp["margin-left"], k.comp["margin-right"] = cssdiff.FormatPx(m), cssdiff.FormatPx(m)
		}
		b.block(k, kx, at, kw)
		at += b.rect(k).H
		margin = mb
	}
	return at + margin - y
}

// line places inline content on one line; a lone text wraps.
func (b *builder) line(e *El, run []*El, x, y, w float64) float64 {
	total := 0.0
	for _, k := range run {
		total += natural(k)
		if k.Tag != "" {
			total += num(k, "margin-left") + num(k, "margin-right")
		}
	}
	at := x
	switch {
	case total >= w:
	case e.comp["text-align"] == "center":
		at += (w - total) / 2
	case e.comp["text-align"] == "right":
		at += w - total
	}
	h := 0.0
	for _, k := range run {
		switch {
		case k.Tag == "":
			h = max(h, b.text(k, at, y, w))
			at += textWidth(k)
		case k.comp["display"] == "inline":
			kw := natural(k)
			lh := b.line(k, k.Kids, at+num(k, "padding-left"), y, kw)
			*b.rect(k) = model.Rect{X: at, Y: y, W: kw, H: lh}
			h = max(h, lh)
			at += kw
		default:
			at += num(k, "margin-left")
			b.block(k, at, y, natural(k))
			at += b.rect(k).W + num(k, "margin-right")
			h = max(h, b.rect(k).H)
		}
	}
	return h
}

func (b *builder) text(e *El, x, y, w float64) float64 {
	size, lh := num(e, "font-size"), num(e, "line-height")
	glyph := math.Round(size * 1.15)
	full := textWidth(e)
	lines := max(1, int(math.Ceil(full/max(w, 1)-1e-6)))
	n := &b.page.Nodes[e.n]
	for i := range lines {
		n.LineRects = append(n.LineRects, model.Rect{X: x, Y: y + float64(i)*lh + (lh-glyph)/2, W: min(full, w), H: glyph})
	}
	n.Rect = n.LineRects[0]
	n.Rect.H += float64(lines-1) * lh
	return float64(lines) * lh
}

func (b *builder) row(e *El, x, y, w float64) float64 {
	gap := num(e, "column-gap")
	free, grow := w-gap*float64(max(len(e.Kids)-1, 0)), 0.0
	width := make([]float64, len(e.Kids))
	for i, k := range e.Kids {
		g := 0.0
		if k.Tag != "" {
			g, _ = strconv.ParseFloat(k.comp["flex-grow"], 64)
			free -= num(k, "margin-left") + num(k, "margin-right")
		}
		if grow += g; g == 0 {
			width[i] = natural(k)
			free -= width[i]
		}
	}
	at := x
	if grow == 0 {
		switch e.comp["justify-content"] {
		case "center":
			at += free / 2
		case "flex-end":
			at += free
		case "space-between":
			gap += free / float64(max(len(e.Kids)-1, 1))
		}
	}
	h := 0.0
	for i, k := range e.Kids {
		if k.Tag == "" {
			h = max(h, b.text(k, at, y, w))
			at += width[i] + gap
			continue
		}
		if width[i] == 0 {
			g, _ := strconv.ParseFloat(k.comp["flex-grow"], 64)
			width[i] = free * g / grow
		}
		at += num(k, "margin-left")
		b.block(k, at, y, width[i])
		at += width[i] + num(k, "margin-right") + gap
		h = max(h, b.rect(k).H)
	}
	for _, k := range e.Kids {
		if k.Tag == "" {
			continue
		}
		switch r := b.rect(k); e.comp["align-items"] {
		case "center":
			b.shift(k, (h-r.H)/2)
		case "normal", "stretch":
			r.H = h
			k.comp["height"] = cssdiff.FormatPx(h)
		}
	}
	return h
}

func (b *builder) shift(e *El, dy float64) {
	n := &b.page.Nodes[e.n]
	n.Rect.Y += dy
	for i := range n.LineRects {
		n.LineRects[i].Y += dy
	}
	for _, k := range e.Kids {
		b.shift(k, dy)
	}
}

// Regions compares what the two pages paint at the same coordinates, like a
// screenshot comparison without alignment.
func Regions(ref, tgt *model.Page) []model.Region {
	type item struct {
		key  string
		rect model.Rect
	}
	paint := func(p *model.Page) []item {
		col := func(v string) string {
			c, _ := cssdiff.ParseColor(v)
			return c.String()
		}
		var out []item
		for i := range p.Nodes {
			n := &p.Nodes[i]
			s := n.Style
			switch {
			case !n.Visible || n.Tag == "html" || n.Tag == "body":
			case n.Kind == model.KindText:
				out = append(out, item{fmt.Sprint(n.Text, n.Rect, col(s["color"]), s["font-size"], s["font-weight"], s["font-family"], s["letter-spacing"], s["text-transform"]), n.Rect})
			case n.Image != "":
				out = append(out, item{fmt.Sprint(n.Image, n.Rect), n.Rect})
			case cssdiff.PaintsBox(n):
				border := ""
				if w := cssdiff.EdgeWidth(n, "border-top"); w > 0 {
					border = fmt.Sprint(w, col(s["border-top-color"]))
				}
				out = append(out, item{fmt.Sprint(n.Rect, col(s["background-color"]), border, s["border-top-left-radius"], s["box-shadow"]), n.Rect})
			}
		}
		return out
	}
	x, y := paint(ref), paint(tgt)
	var out []model.Region
	add := func(list, other []item) {
		have := map[string]bool{}
		for _, i := range other {
			have[i.key] = true
		}
		for _, i := range list {
			if !have[i.key] && i.rect.W > 0 && i.rect.H > 0 {
				r, t := i.rect, i.rect
				out = append(out, model.Region{ID: fmt.Sprintf("r%d", len(out)+1), Reference: &r, Target: &t, ChangedPixels: int(i.rect.W*i.rect.H/3) + 1, MeanDelta: 0.4})
			}
		}
	}
	add(x, y)
	add(y, x)
	return out
}
