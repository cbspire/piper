package cssdiff

import (
	"maps"
	"slices"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

func el(tag string, w, h float64, kv ...string) *model.Node {
	n := &model.Node{Kind: model.KindElement, Tag: tag, Visible: true, Rect: model.Rect{W: w, H: h}, Children: []int{1, 2}, Style: map[string]string{
		"display": "block", "position": "static", "overflow-x": "visible", "border-top-width": "0px", "border-top-style": "none", "border-top-color": "rgb(0, 0, 0)",
		"background-color": "rgba(0, 0, 0, 0)", "background-image": "none", "box-shadow": "none", "outline-width": "0px", "outline-style": "none", "color": "rgb(0, 0, 0)",
	}}
	for i := 0; i < len(kv); i += 2 {
		n.Style[kv[i]] = kv[i+1]
	}
	return n
}

func names(d []model.StyleDiff) []string {
	var out []string
	for _, x := range d {
		out = append(out, x.Property)
	}
	return out
}

func TestSame(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b []string
	}{
		{"transparent", []string{"background-color", "transparent"}, []string{"background-color", "rgba(255, 0, 0, 0)"}},
		{"notations", []string{"color", "rgb(255, 0, 0)"}, []string{"color", "color(srgb 1 0 0)"}},
		{"hex", []string{"color", "#f00"}, []string{"color", "rgba(255, 0, 0, 1)"}},
		{"oklch", []string{"color", "rgb(255, 0, 0)"}, []string{"color", "oklch(0.62796 0.25768 29.234)"}},
		{"zero", []string{"margin-top", "0"}, []string{"margin-top", "0px"}},
		{"sub-pixel", []string{"padding-left", "16px"}, []string{"padding-left", "15.9844px"}},
		{"weight", []string{"font-weight", "bold"}, []string{"font-weight", "700"}},
		{"family", []string{"font-family", `"Open Sans", Arial`}, []string{"font-family", "open sans, sans-serif"}},
		{"letter spacing", []string{"letter-spacing", "normal"}, []string{"letter-spacing", "0px"}},
		{"border without width", []string{"border-top-color", "red", "border-top-style", "solid"}, []string{"border-top-color", "blue"}},
		{"outline without style", []string{"outline-width", "3px", "outline-color", "red"}, []string{"outline-width", "0px", "outline-color", "blue"}},
		{"decoration colour", []string{"text-decoration-line", "none", "text-decoration-color", "red"}, []string{"text-decoration-line", "none", "text-decoration-color", "blue"}},
		{"gap of a block", []string{"column-gap", "20px"}, []string{"column-gap", "normal"}},
		{"gap", []string{"display", "flex", "column-gap", "0px"}, []string{"display", "flex", "column-gap", "normal"}},
		{"alignment", []string{"display", "flex", "justify-content", "flex-start"}, []string{"display", "flex", "justify-content", "normal"}},
		{"empty shadow", []string{"box-shadow", "none"}, []string{"box-shadow", "rgba(0, 0, 0, 0) 0px 0px 0px 0px, rgb(0, 0, 0) 0px 0px 0px 0px"}},
		{"transform", []string{"transform", "none"}, []string{"transform", "matrix(1, 0, 0, 1, 0, 0)"}},
		{"pill", []string{"border-top-left-radius", "9999px"}, []string{"border-top-left-radius", "50%"}},
		{"image host", []string{"background-image", `url("https://a.test/x/hero.jpg?v=1")`}, []string{"background-image", `url("https://b.test/hero.jpg")`}},
		{"offsets of a static box", []string{"left", "10px"}, []string{"left", "auto"}},
		{"text align", []string{"text-align", "start"}, []string{"text-align", "left"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if d := Compare(el("div", 40, 40, c.a...), el("div", 40, 40, c.b...)); len(d) != 0 {
				t.Errorf("%+v", d)
			}
		})
	}
}

func TestDifferent(t *testing.T) {
	for _, c := range []struct {
		a, b   []string
		want   string
		visual bool
	}{
		{[]string{"color", "rgb(10, 10, 10)"}, []string{"color", "rgb(14, 10, 10)"}, "color", true},
		{[]string{"background-color", "white"}, []string{"background-color", "transparent"}, "background-color", true},
		{[]string{"display", "flex"}, []string{"display", "block"}, "display", false},
		{[]string{"display", "flex", "column-gap", "8px"}, []string{"display", "flex", "column-gap", "16px"}, "column-gap", true},
		{[]string{"max-width", "none"}, []string{"max-width", "900px"}, "max-width", false},
		{[]string{"border-top-width", "1px", "border-top-style", "solid"}, []string{"border-top-width", "2px", "border-top-style", "solid"}, "border-top-width", true},
		{[]string{"border-top-width", "1px", "border-top-style", "solid", "border-top-color", "transparent"}, []string{}, "border-top-width", false},
		{[]string{"box-shadow", "rgb(0, 0, 0) 0px 1px 2px 0px"}, []string{}, "box-shadow", true},
		{[]string{"margin-top", "10px"}, []string{"margin-top", "12px"}, "margin-top", true},
	} {
		d := Compare(el("div", 40, 40, c.a...), el("div", 40, 40, c.b...))
		if !slices.Equal(names(d), []string{c.want}) || d[0].Visual != c.visual || d[0].Category == "" {
			t.Errorf("%v / %v: %+v", c.a, c.b, d)
		}
	}
	if d := Compare(el("div", 40, 40), el("div", 40, 60)); !slices.Equal(names(d), []string{"height"}) || d[0].Reference != "40px" || d[0].Target != "60px" {
		t.Errorf("%+v", d)
	}
}

func TestTextOnlyComparesGlyphs(t *testing.T) {
	a, b := el("", 100, 18, "font-size", "16px", "padding-left", "1px"), el("", 120, 18, "font-size", "18px", "padding-left", "9px", "background-color", "red")
	a.Kind, b.Kind = model.KindText, model.KindText
	if d := names(Compare(a, b)); !slices.Equal(d, []string{"font-size"}) {
		t.Error(d)
	}
	// "normal" is known from the line box.
	a, b = el("", 100, 18, "line-height", "normal"), el("", 100, 18, "line-height", "18px")
	a.Kind, b.Kind = model.KindText, model.KindText
	a.LineRects, b.LineRects = []model.Rect{{H: 18}}, []model.Rect{{H: 18}}
	if d := Compare(a, b); len(d) != 0 {
		t.Error(d)
	}
	b.Style["line-height"] = "26px"
	if d := names(Compare(a, b)); !slices.Equal(d, []string{"line-height"}) {
		t.Error(d)
	}
	// The same capitals typed or transformed.
	a, b = el("", 1, 1, "text-transform", "uppercase"), el("", 1, 1, "text-transform", "none")
	a.Kind, b.Kind, a.Text, b.Text = model.KindText, model.KindText, "Buy now", "BUY NOW"
	if d := Compare(a, b); len(d) != 1 || d[0].Visual {
		t.Error(d)
	}
}

func TestPropertiesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Properties {
		if seen[p] {
			t.Errorf("%s twice", p)
		}
		seen[p] = true
	}
	for p := range maps.Keys(glyphProperties) {
		if !seen[p] || CategoryOf(p) != Typography {
			t.Errorf("%s is not captured as typography", p)
		}
	}
}

func TestParseColor(t *testing.T) {
	for in, want := range map[string]string{
		"#abc": "#aabbcc", "rgba(1, 2, 3, 0.5)": "rgba(1, 2, 3, 0.5)", "rgb(1 2 3 / 50%)": "rgba(1, 2, 3, 0.5)", "hsl(120, 100%, 50%)": "#00ff00", "transparent": "transparent", "color(srgb 0.5 0 0 / 0)": "transparent",
	} {
		if c, ok := ParseColor(in); !ok || c.String() != want {
			t.Errorf("%s = %s, %v", in, c, ok)
		}
	}
	for _, in := range []string{"", "auto", "#12", "rgb(1, 2)", "rgb(a, b, c)", "url(x)", "color(display-p3 1 0 0)"} {
		if _, ok := ParseColor(in); ok {
			t.Errorf("%q is a colour", in)
		}
	}
}
