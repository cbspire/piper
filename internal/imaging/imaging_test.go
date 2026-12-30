package imaging

import (
	"context"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

var update = flag.Bool("update", false, "rewrite the golden images")

var (
	ink   = color.NRGBA{30, 30, 40, 255}
	blue  = color.NRGBA{37, 99, 235, 255}
	grey  = color.NRGBA{243, 244, 246, 255}
	paper = color.NRGBA{255, 255, 255, 255}
	std   = Options{Threshold: 0.1, AntiAliasing: true, MinRegionArea: 4, Scale: 1}
)

func canvas(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	fill(m, 0, 0, w, h, paper)
	return m
}

func fill(m *image.NRGBA, x, y, w, h int, c color.NRGBA) {
	r := image.Rect(x, y, x+w, y+h).Intersect(m.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := m.Pix[m.PixOffset(r.Min.X, y):m.PixOffset(r.Max.X, y)]
		for i := 0; i < len(row); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = c.R, c.G, c.B, c.A
		}
	}
}

func over(m *image.NRGBA, x, y int, c color.NRGBA, a uint8) {
	b := m.NRGBAAt(x, y)
	f := func(p, q uint8) uint8 { return uint8((int(p)*int(a) + int(q)*(255-int(a))) / 255) }
	m.SetNRGBA(x, y, color.NRGBA{f(c.R, b.R), f(c.G, b.G), f(c.B, b.B), 255})
}

// text draws n glyph-like shapes with soft edges, 9x12 every 11 pixels with a
// space every sixth. The seed chooses the shapes. It returns the width.
func text(m *image.NRGBA, x, y, n int, seed uint64, c color.NRGBA) int {
	r := rand.New(rand.NewPCG(seed, 1))
	x0 := x
	for i := range n {
		if i%6 == 5 {
			x += 6
			continue
		}
		shape := r.Uint64()
		for gy := range 12 {
			for gx := range 9 {
				on := gx/3 == 0 || shape>>(gy/2*3+gx/3)&1 == 1
				if !on {
					continue
				}
				a := uint8(255)
				if gx%3 == 2 {
					a = uint8(60 + shape>>40&127)
				}
				over(m, x+gx, y+gy, c, a)
			}
		}
		x += 11
	}
	return x - x0
}

func paragraph(m *image.NRGBA, x, y, lines, n int, seed uint64, c color.NRGBA) {
	for i := range lines {
		text(m, x, y+i*22, n, seed+uint64(i), c)
	}
}

// page is a header, sections of text from y=100 and a footer.
func page(w, h int) *image.NRGBA {
	m := canvas(w, h)
	fill(m, 0, 0, w, 60, blue)
	text(m, 20, 24, 20, 900, paper)
	for y, i := 100, uint64(0); y+80 < h-80; y, i = y+110, i+1 {
		paragraph(m, 20, y, 3, min(40, w/12), 1000+i*10, ink)
	}
	fill(m, 0, h-60, w, 60, grey)
	text(m, 20, h-36, 20, 901, ink)
	return m
}

// insert returns m with n rows added at y.
func insert(m *image.NRGBA, y, n int) *image.NRGBA {
	b := m.Bounds()
	out := canvas(b.Dx(), b.Dy()+n)
	draw.Draw(out, image.Rect(0, 0, b.Dx(), y), m, image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, y+n, b.Dx(), b.Dy()+n), m, image.Pt(0, y), draw.Src)
	return out
}

func clone(m *image.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(m.Rect)
	copy(out.Pix, m.Pix)
	return out
}

func compare(t testing.TB, a, b image.Image, o Options) *Result {
	t.Helper()
	r, err := Compare(context.Background(), a, b, o)
	if err != nil {
		t.Fatal(err)
	}
	check(t, a, b, r, o)
	return r
}

// check verifies what must hold for any input.
func check(t testing.TB, a, b image.Image, r *Result, o Options) {
	t.Helper()
	y, ty := 0.0, 0.0
	for _, s := range r.Bands {
		if s.H <= 0 || s.ReferenceY < 0 && s.TargetY < 0 {
			t.Fatalf("bad band %+v", s)
		}
		if s.ReferenceY >= 0 {
			if s.ReferenceY != y {
				t.Fatalf("reference bands do not follow: %+v", r.Bands)
			}
			y += s.H
		}
		if s.TargetY >= 0 {
			if s.TargetY != ty {
				t.Fatalf("target bands do not follow: %+v", r.Bands)
			}
			ty += s.H
		}
	}
	if y*o.Scale != float64(a.Bounds().Dy()) || ty*o.Scale != float64(b.Bounds().Dy()) {
		t.Fatalf("bands do not cover the images: %+v", r.Bands)
	}
	sum := 0
	for _, g := range r.Regions {
		sum += g.ChangedPixels
		if g.Reference == nil && g.Target == nil || g.MeanDelta < 0 || g.MeanDelta > 1 {
			t.Errorf("bad region %+v", g)
		}
		in := false
		for _, s := range r.Bands {
			ok := true
			if g.Reference != nil {
				ok = s.ReferenceY >= 0 && g.Reference.Y >= s.ReferenceY && g.Reference.Y+g.Reference.H <= s.ReferenceY+s.H
			}
			if g.Target != nil {
				ok = ok && s.TargetY >= 0 && g.Target.Y >= s.TargetY && g.Target.Y+g.Target.H <= s.TargetY+s.H
			}
			in = in || ok
		}
		if !in {
			t.Errorf("region %s is not inside one band", g.ID)
		}
	}
	if sum != r.Changed || r.Changed > r.Compared || r.Raw > r.RawTotal {
		t.Errorf("counts: regions %d, changed %d of %d, raw %d of %d", sum, r.Changed, r.Compared, r.Raw, r.RawTotal)
	}
	if r.Diff.Rect.Size() != a.Bounds().Size() || r.Heatmap.Rect.Size() != a.Bounds().Size() || r.Mask.Rect.Size() != a.Bounds().Size() {
		t.Error("images do not have the size of the reference")
	}
}

func band(r, t, h float64) model.Band { return model.Band{ReferenceY: r, TargetY: t, H: h} }

func rect(x, y, w, h float64) *model.Rect { return &model.Rect{X: x, Y: y, W: w, H: h} }

func TestCompare(t *testing.T) {
	const w, h = 600, 900
	base := page(w, h)
	card := func(m *image.NRGBA, y int) {
		fill(m, 20, y, 560, 80, grey)
		paragraph(m, 40, y+20, 2, 30, 7000, blue)
	}
	inserted := insert(base, 200, 100)
	card(inserted, 210)
	twoCards := insert(base, 200, 200)
	card(twoCards, 210)
	card(twoCards, 310)
	moved := func(dx, dy int) *image.NRGBA {
		m := clone(base)
		fill(m, 0, 310, w, 80, paper)
		paragraph(m, 20+dx, 320+dy, 3, 40, 1020, ink)
		return m
	}
	recoloured := insert(base, 200, 40)
	fill(recoloured, 0, 355, w, 80, paper)
	paragraph(recoloured, 20, 360, 3, 40, 1020, color.NRGBA{200, 30, 30, 255})

	columns := func(shift int) *image.NRGBA {
		m := canvas(w, h)
		fill(m, 0, 0, w, 60, blue)
		paragraph(m, 20, 100+shift, 25, 10, 50, ink)
		paragraph(m, 240, 100, 30, 30, 200, ink)
		return m
	}
	noisy := func(m *image.NRGBA, y int, seed uint64) *image.NRGBA {
		m = clone(m)
		r := rand.New(rand.NewPCG(seed, 2))
		for i := y * m.Stride; i < (y+60)*m.Stride; i++ {
			if i%4 != 3 {
				m.Pix[i] = uint8(r.Uint32())
			}
		}
		return m
	}
	sparse := func(at int) *image.NRGBA { // long blank areas
		m := canvas(w, 2000)
		text(m, 20, 20, 30, 1, ink)
		paragraph(m, 20, at, 2, 30, 2, ink)
		return m
	}
	list := func(n int) *image.NRGBA { // identical cards
		m := canvas(w, 200+n*96)
		paragraph(m, 20, 20, 2, 30, 1, ink)
		for i := range n {
			card(m, 100+i*96)
		}
		paragraph(m, 20, 120+n*96, 2, 30, 5, ink)
		return m
	}
	solid := insert(base, 200, 50)

	tests := []struct {
		name    string
		a, b    *image.NRGBA
		bands   []model.Band
		regions []model.Region // rectangles only
	}{
		{"identical", base, clone(base), []model.Band{band(0, 0, h)}, nil},
		{"inserted card", base, inserted,
			[]model.Band{band(0, 0, 210), band(-1, 210, 100), band(210, 310, 690)},
			[]model.Region{{Target: rect(20, 210, 560, 80)}}},
		{"removed card", inserted, base,
			[]model.Band{band(0, 0, 210), band(210, -1, 100), band(310, 210, 690)},
			[]model.Region{{Reference: rect(20, 210, 560, 80)}}},
		{"two inserted cards are one region", base, twoCards,
			[]model.Band{band(0, 0, 210), band(-1, 210, 200), band(210, 410, 690)},
			[]model.Region{{Target: rect(20, 210, 560, 180)}}},
		{"inserted blank", base, solid,
			[]model.Band{band(0, 0, 210), band(-1, 210, 50), band(210, 260, 690)},
			[]model.Region{{Target: rect(0, 210, 600, 50)}}},
		{"element 1px lower", base, moved(0, 1), []model.Band{band(0, 0, h)},
			[]model.Region{{Reference: rect(20, 320, 408, 57), Target: rect(20, 320, 408, 57)}}},
		{"element 1px to the right", base, moved(1, 0), []model.Band{band(0, 0, h)},
			[]model.Region{{Reference: rect(20, 320, 409, 56), Target: rect(20, 320, 409, 56)}}},
		{"other colour in a shifted band", base, recoloured,
			[]model.Band{band(0, 0, 210), band(-1, 210, 40), band(210, 250, 690)},
			[]model.Region{{Target: rect(0, 210, 600, 40)}, {Reference: rect(20, 320, 407, 56), Target: rect(20, 360, 407, 56)}}},
		{"one column shifted", columns(0), columns(5), []model.Band{band(0, 0, h)}, nil},
		{"noise rows", noisy(base, 420, 1), noisy(solid, 470, 2),
			[]model.Band{band(0, 0, 210), band(-1, 210, 50), band(210, 260, 690)},
			[]model.Region{{Target: rect(0, 210, 600, 50)}, {Reference: rect(0, 420, 600, 60), Target: rect(0, 470, 600, 60)}}},
		{"long blank areas", sparse(1000), sparse(1300), nil, nil},
		{"one more identical card", list(6), list(7),
			[]model.Band{band(0, 0, 100), band(-1, 100, 96), band(100, 196, 676)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := compare(t, tt.a, tt.b, std)
			if tt.bands != nil && !reflect.DeepEqual(r.Bands, tt.bands) {
				t.Errorf("bands %+v", r.Bands)
			}
			if tt.regions != nil {
				if len(r.Regions) != len(tt.regions) {
					t.Errorf("%d regions", len(r.Regions))
				}
				for i, g := range r.Regions {
					if i >= len(tt.regions) || !reflect.DeepEqual(g.Reference, tt.regions[i].Reference) || !reflect.DeepEqual(g.Target, tt.regions[i].Target) {
						t.Errorf("%s: reference %+v, target %+v", g.ID, g.Reference, g.Target)
					}
				}
			}
			t.Logf("changed %d of %d, raw %d, %d regions, bands %v", r.Changed, r.Compared, r.Raw, len(r.Regions), r.Bands)
		})
	}

	r := compare(t, base, base, std)
	if r.Changed != 0 || r.Raw != 0 || len(r.Regions) != 0 || r.Compared != w*h || r.RawTotal != w*h {
		t.Errorf("identical images: %+v", r)
	}
	r = compare(t, base, solid, std)
	if r.Changed != 50 || r.Raw < 10*r.Changed || r.Regions[0].MeanDelta != 0 {
		t.Errorf("blank space: changed %d, raw %d", r.Changed, r.Raw)
	}
	r = compare(t, columns(0), columns(5), std)
	for _, g := range r.Regions {
		if g.Reference.X+g.Reference.W > 200 {
			t.Errorf("the column that did not move is reported: %+v", g.Reference)
		}
	}
	r = compare(t, sparse(1000), sparse(1300), std)
	if n := len(r.Bands); n > 3 {
		t.Errorf("blank areas gave %d bands: %v", n, r.Bands)
	}
}

func TestSymmetry(t *testing.T) {
	a, b := page(600, 900), insert(page(600, 900), 200, 33)
	fill(b, 100, 500, 40, 40, blue)
	p, q := compare(t, a, b, std), compare(t, b, a, std)
	if p.Changed != q.Changed || p.Raw != q.Raw || p.Compared != q.Compared || len(p.Regions) != len(q.Regions) {
		t.Errorf("changed %d and %d, raw %d and %d", p.Changed, q.Changed, p.Raw, q.Raw)
	}
}

func TestManyShifts(t *testing.T) {
	a := page(600, 3000)
	b := clone(a)
	for i := range 8 { // 3 more pixels before each of the last sections
		b = insert(b, 205+110*3*(7-i), 3)
	}
	r := compare(t, a, b, std)
	if r.Changed != 24 || len(r.Regions) != 8 {
		t.Errorf("changed %d, %d regions, %v", r.Changed, len(r.Regions), r.Bands)
	}
}

func TestMovedAfterInsertion(t *testing.T) {
	// 40 pixels more at y=200, and the next element one pixel lower than that.
	a := page(600, 900)
	b := insert(a, 200, 40)
	fill(b, 0, 240, 600, 80, paper)
	paragraph(b, 20, 251, 3, 40, 1010, ink)
	r := compare(t, a, b, std)
	if len(r.Bands) != 3 || len(r.Regions) != 2 || r.Regions[1].Reference == nil || r.Regions[1].Reference.Y != 210 {
		t.Errorf("%v %+v", r.Bands, r.Regions)
	}
}

func TestLineHeight(t *testing.T) {
	// A paragraph with one more pixel for each line moves the rest by 6.
	draw := func(line int) *image.NRGBA {
		m := canvas(600, 700+line*6)
		paragraph(m, 20, 20, 3, 40, 1, ink)
		for i := range 6 {
			text(m, 20, 120+i*line, 40, 100+uint64(i), ink)
		}
		paragraph(m, 20, 150+6*line, 12, 40, 200, ink)
		return m
	}
	r := compare(t, draw(22), draw(23), std)
	if last := r.Bands[len(r.Bands)-1]; len(r.Bands) > 5 || last.TargetY-last.ReferenceY != 6 {
		t.Errorf("%v", r.Bands)
	}
}

func TestOtherPageBackground(t *testing.T) {
	a := page(600, 900)
	b := insert(a, 200, 50)
	for i := 0; i < len(b.Pix); i += 4 {
		if b.Pix[i] == 255 && b.Pix[i+1] == 255 && b.Pix[i+2] == 255 {
			b.Pix[i], b.Pix[i+1] = 235, 240
		}
	}
	r := compare(t, a, b, std)
	if last := r.Bands[len(r.Bands)-1]; len(r.Bands) != 3 || last.TargetY-last.ReferenceY != 50 {
		t.Errorf("%v", r.Bands)
	}
}

func TestShiftedPageOfSameHeight(t *testing.T) {
	a := canvas(600, 900)
	paragraph(a, 20, 20, 3, 40, 1, ink)
	paragraph(a, 20, 120, 12, 40, 10, ink)
	b := canvas(600, 900)
	paragraph(b, 20, 20, 3, 40, 1, ink)
	paragraph(b, 20, 135, 12, 40, 10, ink)
	r := compare(t, a, b, std)
	if len(r.Bands) != 4 || r.Changed != 30 {
		t.Errorf("changed %d, %v", r.Changed, r.Bands)
	}
}

func TestThinTextMoved(t *testing.T) {
	// Stems with a soft pixel on each side: the plain neighbour test of
	// pixelmatch ignores all of the move.
	draw := func(x int) *image.NRGBA {
		m := canvas(200, 60)
		for i := range 12 {
			sx := x + 20 + i*10
			for y := 20; y < 40; y++ {
				over(m, sx, y, ink, 128)
				over(m, sx+1, y, ink, 255)
				over(m, sx+2, y, ink, 255)
				over(m, sx+3, y, ink, 128)
			}
		}
		return m
	}
	if r := compare(t, draw(0), draw(1), std); r.Changed < 12*20*2 {
		t.Errorf("only %d pixels changed", r.Changed)
	}
}

func TestAntiAliasing(t *testing.T) {
	// The same slanted edge with slightly different smoothing.
	edge := func(bias float64) *image.NRGBA {
		m := canvas(120, 120)
		for y := range 120 {
			at := 30 + float64(y)*0.37 + bias
			for x := range 120 {
				cover := min(1, max(0, at-float64(x)))
				over(m, x, y, ink, uint8(cover*255))
			}
		}
		return m
	}
	o := std
	o.MinRegionArea = 0
	with := compare(t, edge(0), edge(0.25), o).Changed
	o.AntiAliasing = false
	without := compare(t, edge(0), edge(0.25), o).Changed
	if with > 10 || without < 100 {
		t.Errorf("changed %d with the tolerance, %d without", with, without)
	}
	o.AntiAliasing = true
	if n := compare(t, edge(0), edge(1), o).Changed; n < 110 {
		t.Errorf("a move of 1px changed %d pixels", n)
	}
}

func TestThreshold(t *testing.T) {
	for _, tt := range []struct {
		c         color.NRGBA
		threshold float64
		want      bool
	}{
		{color.NRGBA{254, 254, 254, 255}, 0.1, false},
		{color.NRGBA{250, 250, 250, 255}, 0.1, true},
		{color.NRGBA{250, 250, 250, 255}, 0.2, false},
		{color.NRGBA{0, 0, 0, 255}, 0.9, true},
		{color.NRGBA{0, 0, 0, 255}, 1, false},
		{color.NRGBA{0, 0, 0, 0}, 0, false}, // transparent is white
		{color.NRGBA{0, 0, 0, 128}, 0.1, true},
	} {
		a, b := canvas(40, 40), canvas(40, 40)
		fill(b, 10, 10, 20, 20, tt.c)
		o := std
		o.Threshold = tt.threshold
		want := 0
		if tt.want {
			want = 400
		}
		if n := compare(t, a, b, o).Changed; n != want {
			t.Errorf("%v at %v: %d", tt.c, tt.threshold, n)
		}
	}
	if d := quantise(yiq(opaque, white)); d < 245 {
		t.Errorf("black and white are at %d", d)
	}
}

func TestRegions(t *testing.T) {
	a, b := canvas(700, 400), canvas(700, 400)
	// Two cards 16px apart, each with a paragraph that changes.
	for i := range 2 {
		x := 20 + i*216
		fill(b, x, 20, 200, 120, blue)
	}
	paragraph(b, 20, 200, 4, 30, 1, ink)
	fill(b, 600, 300, 1, 2, ink) // noise
	r := compare(t, a, b, std)
	want := []*model.Rect{rect(20, 20, 200, 120), rect(236, 20, 200, 120), rect(20, 200, 297, 78)}
	if len(r.Regions) != 3 {
		t.Fatalf("%d regions", len(r.Regions))
	}
	for i, g := range r.Regions {
		if !reflect.DeepEqual(g.Reference, want[i]) || g.ID != "r"+string(rune('1'+i)) {
			t.Errorf("%s %+v", g.ID, g.Reference)
		}
	}
	if r.Raw != r.Changed+2 || r.Mask.GrayAt(600, 300).Y != 0 || r.Mask.GrayAt(20, 20).Y != 255 {
		t.Errorf("noise: raw %d, changed %d", r.Raw, r.Changed)
	}
}

func TestScale(t *testing.T) {
	a := page(800, 1000)
	b := insert(a, 200, 40)
	fill(b, 300, 700, 50, 40, blue)
	o := std
	o.Scale = 2
	r := compare(t, a, b, o)
	if len(r.Regions) != 2 || r.Regions[0].Target.H != 20 ||
		*r.Regions[1].Reference != *rect(150, 330, 25, 20) || *r.Regions[1].Target != *rect(150, 350, 25, 20) {
		t.Errorf("%+v", r.Regions)
	}
}

func TestWidths(t *testing.T) {
	a := page(600, 900)
	b := canvas(650, 900)
	draw.Draw(b, a.Rect, a, image.Point{}, draw.Src)
	r := compare(t, a, b, std)
	if r.Changed != 50*900 || r.Compared != 650*900 || len(r.Regions) != 1 ||
		r.Regions[0].Reference != nil || *r.Regions[0].Target != *rect(600, 0, 50, 900) || r.Raw != r.Changed {
		t.Errorf("changed %d of %d, %+v", r.Changed, r.Compared, r.Regions)
	}
	r = compare(t, insert(b, 200, 30), a, std)
	if r.Changed != 50*900+30 || r.Regions[0].Target != nil {
		t.Errorf("changed %d, %v", r.Changed, r.Bands)
	}
}

func TestIgnore(t *testing.T) {
	a := page(600, 900)
	b := insert(a, 200, 30)
	fill(b, 100, 500, 40, 40, blue) // 470 in the reference
	o := std
	o.IgnoreTarget = []image.Rectangle{image.Rect(90, 490, 150, 550)}
	r := compare(t, a, b, o)
	if r.Changed != 30 || r.Ignored != 3600 || r.Compared != 600*930-3600 || r.RawTotal != 600*930-3600 {
		t.Errorf("target: %d %d %d %d", r.Changed, r.Ignored, r.Compared, r.RawTotal)
	}
	o.IgnoreTarget = nil
	o.IgnoreReference = []image.Rectangle{image.Rect(90, 460, 150, 520), image.Rect(100, 470, 150, 520)}
	if r = compare(t, a, b, o); r.Changed != 30 || r.Ignored != 3600 {
		t.Errorf("reference: %d %d", r.Changed, r.Ignored)
	}
	all := []image.Rectangle{image.Rect(-10, -10, 9999, 9999)}
	o.IgnoreReference, o.IgnoreTarget = all, all
	if r = compare(t, a, b, o); r.Changed != 0 || r.Compared != 0 || r.Raw != 0 || r.RawTotal != 0 {
		t.Errorf("all: %+v", r)
	}
}

func TestCountChanged(t *testing.T) {
	a := page(600, 900)
	b := insert(a, 200, 30)
	fill(b, 100, 500, 40, 40, blue)
	area := image.Rect(80, 440, 200, 520)
	if n := CountChanged(a, b, area, area.Add(image.Pt(0, 30)), std); n == 0 || n > 1600 {
		t.Errorf("moved area: %d", n)
	}
	whole := compare(t, a, b, std)
	if n := CountChanged(a, b, a.Rect, b.Rect, std); n != whole.Raw {
		t.Errorf("full area %d, raw %d", n, whole.Raw)
	}
	out := image.Rect(590, 890, 610, 910)
	if n := CountChanged(a, a, out, out, std); n != 300 {
		t.Errorf("outside: %d", n)
	}
	out = image.Rect(-10, -10, 10, 10)
	if n := CountChanged(a, a, out, out, std); n != 300 {
		t.Errorf("outside at the origin: %d", n)
	}
	o := std
	o.IgnoreReference = []image.Rectangle{image.Rect(0, 0, 5, 10)}
	if n := CountChanged(a, canvas(600, 900), image.Rect(0, 0, 10, 10), image.Rect(0, 0, 10, 10), o); n != 50 {
		t.Errorf("ignored: %d", n)
	}
	if n := CountChanged(a, b, image.Rectangle{}, image.Rectangle{}, std); n != 0 {
		t.Errorf("empty: %d", n)
	}
	far := image.Rect(5000, 5000, 5010, 5010)
	if n := CountChanged(a, b, far, far, std); n != 100 {
		t.Errorf("far outside: %d", n)
	}
}

func TestImageKinds(t *testing.T) {
	a := page(300, 400)
	b := clone(a)
	fill(b, 50, 150, 30, 30, blue)
	want := compare(t, a, b, std).Changed
	rgba := image.NewRGBA(b.Rect)
	draw.Draw(rgba, b.Rect, b, image.Point{}, draw.Src)
	wide := image.NewNRGBA64(b.Rect)
	draw.Draw(wide, b.Rect, b, image.Point{}, draw.Src)
	big := canvas(400, 500)
	draw.Draw(big, image.Rect(60, 70, 360, 470), b, image.Point{}, draw.Src)
	for name, m := range map[string]image.Image{"rgba": rgba, "nrgba64": wide, "sub-image": big.SubImage(image.Rect(60, 70, 360, 470))} {
		if n := compare(t, a, m, std).Changed; n != want {
			t.Errorf("%s: %d, want %d", name, n, want)
		}
		if n := CountChanged(a, m, a.Rect, a.Rect, std); n != want {
			t.Errorf("%s: count %d, want %d", name, n, want)
		}
	}
}

func TestSmall(t *testing.T) {
	for _, s := range [][4]int{{0, 0, 0, 0}, {0, 0, 10, 10}, {10, 10, 0, 0}, {1, 1, 1, 1}, {1, 1, 3, 70}, {70, 3, 1, 1}, {65, 40, 129, 41}} {
		a, b := canvas(s[0], s[1]), canvas(s[2], s[3])
		fill(b, 0, 0, 1, 1, ink)
		compare(t, a, b, std)
	}
}

// TestRandom builds pages by random edits and checks the invariants.
func TestRandom(t *testing.T) {
	base := page(400, 1200)
	for seed := range uint64(12) {
		r := rand.New(rand.NewPCG(seed, 3))
		m := clone(base)
		for range 1 + r.IntN(5) {
			y := r.IntN(m.Rect.Dy() - 100)
			switch r.IntN(4) {
			case 0:
				m = insert(m, y, 1+r.IntN(90))
			case 1:
				fill(m, r.IntN(300), y, 1+r.IntN(200), 1+r.IntN(80), blue)
			case 2:
				text(m, r.IntN(200), y, 12, seed, ink)
			case 3:
				n := 1 + r.IntN(90)
				cut := canvas(m.Rect.Dx(), m.Rect.Dy()-n)
				draw.Draw(cut, image.Rect(0, 0, 400, y), m, image.Point{}, draw.Src)
				draw.Draw(cut, image.Rect(0, y, 400, cut.Rect.Dy()), m, image.Pt(0, y+n), draw.Src)
				m = cut
			}
		}
		p := compare(t, base, m, std)
		q := compare(t, base, m, std)
		if !reflect.DeepEqual(p, q) {
			t.Fatalf("seed %d is not deterministic", seed)
		}
		compare(t, m, base, std)
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := page(600, 900)
	if _, err := Compare(ctx, a, a, std); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestGolden(t *testing.T) {
	a := canvas(360, 420)
	fill(a, 0, 0, 360, 40, blue)
	text(a, 16, 14, 14, 1, paper)
	paragraph(a, 16, 60, 3, 26, 2, ink)
	fill(a, 16, 140, 156, 90, grey)
	fill(a, 188, 140, 156, 90, grey)
	text(a, 30, 160, 10, 9, ink)
	text(a, 202, 160, 10, 10, ink)
	paragraph(a, 16, 260, 5, 26, 20, ink)

	b := insert(a, 245, 24)
	fill(b, 16, 140, 156, 90, blue)
	text(b, 30, 160, 10, 9, paper)
	fill(b, 202, 160, 130, 12, grey)
	text(b, 203, 160, 10, 10, ink)
	fill(b, 16, 306, 330, 12, paper)
	text(b, 16, 306, 26, 21, color.NRGBA{200, 30, 30, 255})

	r := compare(t, b, a, std)
	for name, got := range map[string]image.Image{"diff.png": r.Diff, "heatmap.png": r.Heatmap, "mask.png": r.Mask} {
		path := filepath.Join("testdata", name)
		if *update {
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, got); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if want.Bounds() != got.Bounds() {
			t.Fatalf("%s: size %v", name, want.Bounds())
		}
		// Architectures round floats differently: allow two levels.
		for y := range want.Bounds().Dy() {
			for x := range want.Bounds().Dx() {
				p := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
				q := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
				far := func(u, v uint8) bool { return max(u, v)-min(u, v) > 2 }
				if far(p.R, q.R) || far(p.G, q.G) || far(p.B, q.B) || p.A != q.A {
					t.Fatalf("%s differs at %d,%d: %v, want %v", name, x, y, q, p)
				}
			}
		}
	}
}

func benchmark(b *testing.B, x, y image.Image) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Compare(context.Background(), x, y, std); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIdentical(b *testing.B) { benchmark(b, page(1440, 8000), page(1440, 8000)) }

func BenchmarkShifted(b *testing.B) {
	m := page(1440, 8000)
	benchmark(b, m, insert(insert(m, 3500, 40), 205, 120))
}

func BenchmarkManyOffsets(b *testing.B) {
	m := page(1440, 8000)
	n := m
	for i := range 70 {
		n = insert(n, 205+110*(69-i), 3)
	}
	benchmark(b, m, n)
}

func BenchmarkAllChanged(b *testing.B) {
	noise := func(seed uint64) *image.NRGBA {
		m := canvas(1440, 8000)
		r := rand.New(rand.NewPCG(seed, 1))
		for i := range m.Pix {
			if i%4 != 3 {
				m.Pix[i] = uint8(r.Uint32())
			}
		}
		return m
	}
	benchmark(b, noise(1), noise(2))
}

func BenchmarkCountChanged(b *testing.B) {
	m := page(1440, 8000)
	n := clone(m)
	fill(n, 300, 3000, 200, 100, blue)
	area := image.Rect(200, 2900, 800, 3300)
	for b.Loop() {
		CountChanged(m, n, area, area, std)
	}
}
