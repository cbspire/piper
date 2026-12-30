package cssdiff

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Color is an sRGB colour, 0..255 per channel and 0..1 for alpha.
type Color struct{ R, G, B, A float64 }

// Transparent tells whether the colour paints nothing.
func (c Color) Transparent() bool { return c.A < 0.004 }

// Equal compares two colours with the rounding browsers introduce. All
// transparent colours are the same.
func (c Color) Equal(o Color) bool {
	if c.Transparent() || o.Transparent() {
		return c.Transparent() == o.Transparent()
	}
	const t = 1.01
	return math.Abs(c.R-o.R) <= t && math.Abs(c.G-o.G) <= t && math.Abs(c.B-o.B) <= t && math.Abs(c.A-o.A) <= 0.011
}

// Over composites the colour on top of an opaque or translucent backdrop.
func (c Color) Over(b Color) Color {
	a := c.A + b.A*(1-c.A)
	if a <= 0 {
		return Color{}
	}
	mix := func(x, y float64) float64 { return (x*c.A + y*b.A*(1-c.A)) / a }
	return Color{mix(c.R, b.R), mix(c.G, b.G), mix(c.B, b.B), a}
}

// Distance is a rough perceptual distance, 0..1, on a white backdrop.
func (c Color) Distance(o Color) float64 {
	w := Color{255, 255, 255, 1}
	a, b := c.Over(w), o.Over(w)
	dr, dg, db := a.R-b.R, a.G-b.G, a.B-b.B
	return math.Sqrt(0.3*dr*dr+0.59*dg*dg+0.11*db*db) / 255
}

// String is the shortest usual notation: hex when opaque, rgba otherwise.
func (c Color) String() string {
	r, g, b := int(math.Round(c.R)), int(math.Round(c.G)), int(math.Round(c.B))
	switch {
	case c.Transparent():
		return "transparent"
	case c.A > 0.996:
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %s)", r, g, b, strconv.FormatFloat(math.Round(c.A*1000)/1000, 'f', -1, 64))
}

var namedColors = map[string]Color{
	"transparent": {}, "black": {0, 0, 0, 1}, "white": {255, 255, 255, 1}, "red": {255, 0, 0, 1},
	"green": {0, 128, 0, 1}, "blue": {0, 0, 255, 1}, "gray": {128, 128, 128, 1}, "grey": {128, 128, 128, 1},
	"silver": {192, 192, 192, 1}, "yellow": {255, 255, 0, 1}, "orange": {255, 165, 0, 1},
	"navy": {0, 0, 128, 1}, "purple": {128, 0, 128, 1}, "teal": {0, 128, 128, 1}, "maroon": {128, 0, 0, 1},
}

// ParseColor understands the notations found in computed styles, and hex.
func ParseColor(s string) (Color, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if c, ok := namedColors[s]; ok {
		return c, true
	}
	if strings.HasPrefix(s, "#") {
		return parseHex(s[1:])
	}
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return Color{}, false
	}
	fn := s[:open]
	args := strings.FieldsFunc(s[open+1:len(s)-1], func(r rune) bool { return r == ' ' || r == ',' || r == '/' })
	if fn == "color" {
		if len(args) == 0 || args[0] != "srgb" {
			return Color{}, false
		}
		args = args[1:]
	}
	if len(args) != 3 && len(args) != 4 {
		return Color{}, false
	}
	var v [4]float64
	v[3] = 1
	for i, a := range args {
		if a == "none" {
			v[i] = 0
			continue
		}
		pct := strings.HasSuffix(a, "%")
		n, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(a, "%"), "deg"), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return Color{}, false
		}
		if pct {
			switch {
			case i == 3 || fn == "color":
				n /= 100
			case fn == "rgb" || fn == "rgba":
				n *= 2.55
			case (fn == "oklab" || fn == "oklch") && i == 0:
				n /= 100
			case (fn == "oklab" || fn == "oklch") && i > 0:
				n *= 0.004
			}
		}
		v[i] = n
	}
	v[3] = clamp(v[3], 0, 1)
	switch fn {
	case "rgb", "rgba":
		return Color{clamp(v[0], 0, 255), clamp(v[1], 0, 255), clamp(v[2], 0, 255), v[3]}, true
	case "color":
		return Color{clamp(v[0], 0, 1) * 255, clamp(v[1], 0, 1) * 255, clamp(v[2], 0, 1) * 255, v[3]}, true
	case "oklab", "oklch":
		a, b := v[1], v[2]
		if fn == "oklch" {
			a, b = v[1]*math.Cos(v[2]*math.Pi/180), v[1]*math.Sin(v[2]*math.Pi/180)
		}
		return fromOklab(v[0], a, b, v[3]), true
	case "hsl", "hsla":
		return fromHSL(v[0], v[1]/100, v[2]/100, v[3]), true
	}
	return Color{}, false
}

func parseHex(h string) (Color, bool) {
	if len(h) == 3 || len(h) == 4 {
		var b strings.Builder
		for i := range len(h) {
			b.WriteByte(h[i])
			b.WriteByte(h[i])
		}
		h = b.String()
	}
	if len(h) == 6 {
		h += "ff"
	}
	n, err := strconv.ParseUint(h, 16, 32)
	if err != nil || len(h) != 8 {
		return Color{}, false
	}
	return Color{float64(n >> 24 & 255), float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n&255) / 255}, true
}

func fromHSL(h, s, l, a float64) Color {
	f := func(n float64) float64 {
		k := math.Mod(math.Mod(n+h/30, 12)+12, 12)
		return 255 * (l - s*math.Min(l, 1-l)*math.Max(-1, math.Min(k-3, math.Min(9-k, 1))))
	}
	return Color{f(0), f(8), f(4), a}
}

func fromOklab(l, a, b, alpha float64) Color {
	cube := func(x float64) float64 { return x * x * x }
	L := cube(l + 0.3963377774*a + 0.2158037573*b)
	M := cube(l - 0.1055613458*a - 0.0638541728*b)
	S := cube(l - 0.0894841775*a - 1.2914855480*b)
	enc := func(x float64) float64 {
		if x <= 0.0031308 {
			x *= 12.92
		} else {
			x = 1.055*math.Pow(x, 1/2.4) - 0.055
		}
		return clamp(x, 0, 1) * 255
	}
	return Color{
		enc(4.0767416621*L - 3.3077115913*M + 0.2309699292*S),
		enc(-1.2684380046*L + 2.6097574011*M - 0.3413193965*S),
		enc(-0.0041960863*L - 0.7034186147*M + 1.7076147010*S), alpha}
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }

// Px parses a length in pixels. "0", "normal" and "auto" are not lengths,
// except for a bare zero.
func Px(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "0" {
		return 0, true
	}
	n, ok := strings.CutSuffix(s, "px")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(n, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// FormatPx prints a length without a useless fraction.
func FormatPx(v float64) string {
	v = math.Round(v*100) / 100
	if v == 0 {
		return "0px"
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + "px"
}

// splitTop splits at separators that are not inside parentheses or quotes.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == sep && depth == 0:
			if p := strings.TrimSpace(s[start:i]); p != "" {
				out = append(out, p)
			}
			start = i + 1
		}
	}
	if p := strings.TrimSpace(s[start:]); p != "" {
		out = append(out, p)
	}
	return out
}

// tokens flattens a value in comparable pieces: colours are kept whole, image
// addresses are reduced to their file name.
func tokens(s string, out []string) []string {
	for _, part := range splitTop(s, ',') {
		for _, t := range splitTop(part, ' ') {
			if _, ok := ParseColor(t); ok {
				out = append(out, t)
				continue
			}
			open := strings.IndexByte(t, '(')
			if open < 0 || !strings.HasSuffix(t, ")") {
				out = append(out, strings.ToLower(t))
				continue
			}
			fn, arg := strings.ToLower(t[:open]), t[open+1:len(t)-1]
			if fn == "url" {
				out = append(out, "url:"+imageName(strings.Trim(arg, `"' `)))
				continue
			}
			out = append(tokens(arg, append(out, fn+"(")), ")")
		}
		out = append(out, ",")
	}
	if len(out) > 0 {
		out = out[:len(out)-1]
	}
	return out
}

func imageName(u string) string {
	if strings.HasPrefix(u, "data:") {
		return u
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(u[strings.LastIndexByte(u, '/')+1:])
}

// sameValue compares two values token by token with a numeric tolerance.
func sameValue(a, b string, tol float64) bool {
	if a == b {
		return true
	}
	x, y := tokens(a, nil), tokens(b, nil)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if !sameToken(x[i], y[i], tol) {
			return false
		}
	}
	return true
}

func sameToken(a, b string, tol float64) bool {
	if a == b {
		return true
	}
	ca, ok1 := ParseColor(a)
	cb, ok2 := ParseColor(b)
	if ok1 || ok2 {
		return ok1 && ok2 && ca.Equal(cb)
	}
	na, ua, ok1 := number(a)
	nb, ub, ok2 := number(b)
	if !ok1 || !ok2 {
		return false
	}
	if ua != ub && na != 0 && nb != 0 {
		return false
	}
	if ua == "" && ub == "" { // matrices, scales, opacities
		tol = 0.004
	}
	return math.Abs(na-nb) <= tol
}

func number(s string) (float64, string, bool) {
	i := len(s)
	for i > 0 && (s[i-1] < '0' || s[i-1] > '9') && s[i-1] != '.' {
		i--
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	return v, s[i:], err == nil
}
