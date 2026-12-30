package imaging

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

// photo renders a scene with soft shading, hard edges and fine texture at any
// size. dx moves the main object, as a second shot of the same scene would.
func photo(w, h int, seed uint64, dx float64) *image.NRGBA {
	r := rand.New(rand.NewPCG(seed, 9))
	type blob struct{ x, y, s, r, g, b float64 }
	blobs := make([]blob, 14)
	for i := range blobs {
		blobs[i] = blob{r.Float64(), r.Float64(), 0.05 + r.Float64()*0.25, r.Float64()*160 - 80, r.Float64()*160 - 80, r.Float64()*160 - 80}
	}
	waves := make([][3]float64, 12)
	for i := range waves {
		waves[i] = [3]float64{r.Float64()*120 - 60, r.Float64()*120 - 60, r.Float64() * 6}
	}
	at := func(u, v float64) (out [3]float64) {
		out = [3]float64{120 + 40*v, 125 + 30*v, 135 - 20*v}
		for _, b := range blobs {
			k := math.Exp(-((u-b.x)*(u-b.x) + (v-b.y)*(v-b.y)) / (2 * b.s * b.s))
			out[0], out[1], out[2] = out[0]+b.r*k, out[1]+b.g*k, out[2]+b.b*k
		}
		if x := u - 0.5 - dx; x*x/0.09+(v-0.55)*(v-0.55)/0.03 < 1 { // the object
			out = [3]float64{70 + 90*x, 40 + 60*v, 60}
			if x := math.Abs(x) - 0.15; x*x+(v-0.65)*(v-0.65)*0.5 < 0.003 {
				out = [3]float64{25, 25, 28}
			}
		}
		texture := 0.0
		for _, k := range waves {
			texture += math.Sin(k[0]*u+k[1]*v+k[2]) * 3
		}
		for c := range out {
			out[c] += texture
		}
		return
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	const over = 2
	for y := range h {
		for x := range w {
			var sum [3]float64
			for i := range over * over {
				p := at((float64(x)+(float64(i%over)+0.5)/over)/float64(w), (float64(y)+(float64(i/over)+0.5)/over)/float64(h))
				for c := range sum {
					sum[c] += p[c] / (over * over)
				}
			}
			b := func(v float64) uint8 { return uint8(min(255, max(0, v+0.5))) }
			m.SetNRGBA(x, y, color.NRGBA{b(sum[0]), b(sum[1]), b(sum[2]), 255})
		}
	}
	return m
}

func encoded(t testing.TB, m image.Image, quality int) *image.NRGBA {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	d, err := jpeg.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewNRGBA(image.Rect(0, 0, d.Bounds().Dx(), d.Bounds().Dy()))
	draw.Draw(out, out.Rect, d, d.Bounds().Min, draw.Src)
	return out
}

// scaled resamples with bilinear interpolation, like a browser does.
func scaled(m *image.NRGBA, w, h int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	sw, sh := m.Rect.Dx(), m.Rect.Dy()
	for y := range h {
		for x := range w {
			u, v := (float64(x)+0.5)*float64(sw)/float64(w)-0.5, (float64(y)+0.5)*float64(sh)/float64(h)-0.5
			x0, y0 := math.Floor(u), math.Floor(v)
			fx, fy := u-x0, v-y0
			at := func(x, y float64) color.NRGBA {
				return m.NRGBAAt(min(sw-1, max(0, int(x))), min(sh-1, max(0, int(y))))
			}
			a, b, c, d := at(x0, y0), at(x0+1, y0), at(x0, y0+1), at(x0+1, y0+1)
			f := func(a, b, c, d uint8) uint8 {
				return uint8((float64(a)*(1-fx)+float64(b)*fx)*(1-fy) + (float64(c)*(1-fx)+float64(d)*fx)*fy + 0.5)
			}
			out.SetNRGBA(x, y, color.NRGBA{f(a.R, b.R, c.R, d.R), f(a.G, b.G, c.G, d.G), f(a.B, b.B, c.B, d.B), 255})
		}
	}
	return out
}

// on puts a picture in a page at 40,120.
func on(m image.Image) *image.NRGBA {
	p := canvas(420, 420)
	text(p, 40, 40, 20, 77, ink)
	text(p, 40, 380, 20, 78, ink)
	draw.Draw(p, m.Bounds().Add(image.Pt(40, 120)), m, image.Point{}, draw.Src)
	return p
}

func TestSoft(t *testing.T) {
	shot := photo(300, 220, 1, 0)
	high := encoded(t, shot, 92)
	with := func(m *image.NRGBA, f func(*image.NRGBA)) *image.NRGBA {
		m = clone(m)
		f(m)
		return m
	}
	badge := func(m *image.NRGBA) {
		fill(m, 16, 16, 60, 22, color.NRGBA{220, 30, 40, 255})
		text(m, 22, 21, 4, 5, paper)
	}
	label := func(seed uint64) func(*image.NRGBA) {
		return func(m *image.NRGBA) { text(m, 30, 180, 8, seed, paper) }
	}
	tint := func(d int) func(*image.NRGBA) {
		return func(m *image.NRGBA) {
			for i := range m.Pix {
				if i%4 == 2 {
					m.Pix[i] = uint8(min(255, int(m.Pix[i])+d))
				}
			}
		}
	}
	tests := []struct {
		name     string
		a, b     *image.NRGBA
		soft     bool // the picture is reported as Soft
		separate bool // with other regions that are not
	}{
		{"JPEG at two qualities", high, encoded(t, shot, 60), true, false},
		{"JPEG at a low quality", high, encoded(t, shot, 35), true, false},
		{"resampled from a larger and a smaller file", scaled(encoded(t, photo(600, 440, 1, 0), 85), 300, 220), scaled(encoded(t, photo(220, 161, 1, 0), 85), 300, 220), true, false},
		{"drawn 2px larger", high, encoded(t, photo(302, 222, 1, 0), 75), true, false},
		{"cropped by 1px", high, encoded(t, photo(302, 222, 1, 0), 80).SubImage(image.Rect(1, 1, 301, 221)).(*image.NRGBA), true, false},
		{"badge added", high, with(encoded(t, shot, 60), badge), true, true},
		{"badge added in the same file", high, encoded(t, with(shot, badge), 70), true, true},
		{"label changed", encoded(t, with(shot, label(1)), 92), encoded(t, with(shot, label(2)), 70), true, true},
		{"second shot of the same scene", high, encoded(t, photo(300, 220, 1, 0.03), 85), false, false},
		{"other photo", high, encoded(t, photo(300, 220, 2, 0), 92), false, false},
		{"tint", high, with(high, tint(9)), false, false},
		{"tint and JPEG", high, with(encoded(t, shot, 60), tint(14)), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.b.Rect.Min != (image.Point{}) {
				c := image.NewNRGBA(image.Rect(0, 0, tt.b.Rect.Dx(), tt.b.Rect.Dy()))
				draw.Draw(c, c.Rect, tt.b, tt.b.Rect.Min, draw.Src)
				tt.b = c
			}
			r := compare(t, on(tt.a), on(tt.b), std)
			soft, other := 0, 0
			for _, g := range r.Regions {
				t.Logf("%s %+v soft %v shift %+v, %d pixels", g.ID, *g.Reference, g.Soft, g.Shift, g.ChangedPixels)
				if g.Soft {
					soft++
					if g.Reference.W < 250 {
						t.Errorf("%s is not the picture", g.ID)
					}
				} else if g.ChangedPixels > 60 { // the added edge of a larger picture may stand alone
					other++
				}
			}
			if (soft == 1) != tt.soft || tt.soft && (other > 0) != tt.separate {
				t.Errorf("%d soft regions and %d others", soft, other)
			}
			if tt.separate {
				for _, g := range r.Regions {
					if !g.Soft && g.Reference.W*g.Reference.H > 120*50 {
						t.Errorf("the separate part is too large: %+v", *g.Reference)
					}
				}
			}
		})
	}
}

func TestNeverSoft(t *testing.T) {
	base := canvas(500, 300)
	paragraph(base, 40, 60, 5, 30, 1, ink)
	tests := map[string]func(m *image.NRGBA){
		"other text": func(m *image.NRGBA) { fill(m, 0, 0, 500, 300, paper); paragraph(m, 40, 60, 5, 30, 50, ink) },
		"other colour": func(m *image.NRGBA) {
			fill(m, 0, 0, 500, 300, paper)
			paragraph(m, 40, 60, 5, 30, 1, color.NRGBA{70, 70, 75, 255})
		},
		"text moved by 1px": func(m *image.NRGBA) { fill(m, 0, 0, 500, 300, paper); paragraph(m, 41, 60, 5, 30, 1, ink) },
		"background":        func(m *image.NRGBA) { fill(m, 20, 200, 400, 80, color.NRGBA{250, 250, 250, 255}) },
		"block":             func(m *image.NRGBA) { fill(m, 20, 200, 400, 80, blue) },
	}
	for name, edit := range tests {
		m := clone(base)
		edit(m)
		r := compare(t, base, m, std)
		if len(r.Regions) == 0 {
			t.Errorf("%s: no region", name)
		}
		for _, g := range r.Regions {
			if g.Soft {
				t.Errorf("%s is soft", name)
			}
		}
	}
}

func TestShift(t *testing.T) {
	// A line with an icon and a text, on a flat colour.
	line := func(ix, iy, tx, ty int) *image.NRGBA {
		m := canvas(400, 200)
		fill(m, 0, 60, 400, 60, grey)
		for y := range 16 {
			for x := range 16 {
				if d := (x-8)*(x-8) + (y-8)*(y-8); d < 60 && d > 20 {
					over(m, 40+ix+x, 80+iy+y, ink, 255)
				}
			}
		}
		text(m, 66+tx, 82+ty, 16, 3, ink)
		return m
	}
	// The same text rasterised between two pixels.
	half := func(m *image.NRGBA) *image.NRGBA {
		out := clone(m)
		for y := range m.Rect.Dy() {
			for x := 1; x < m.Rect.Dx(); x++ {
				p, q := m.NRGBAAt(x, y), m.NRGBAAt(x-1, y)
				f := func(a, b uint8) uint8 { return uint8((int(a) + int(b)) / 2) }
				out.SetNRGBA(x, y, color.NRGBA{f(p.R, q.R), f(p.G, q.G), f(p.B, q.B), 255})
			}
		}
		return out
	}
	base := line(0, 0, 0, 0)
	recoloured := clone(base)
	for i := range recoloured.Pix {
		if i%4 == 0 && recoloured.Pix[i] < 100 {
			recoloured.Pix[i] = 200
		}
	}
	other := canvas(400, 200)
	fill(other, 0, 60, 400, 60, grey)
	text(other, 66, 82, 16, 40, ink)
	blank := canvas(400, 200)
	fill(blank, 0, 60, 400, 60, grey)
	text(blank, 66, 82, 16, 3, ink)

	tests := []struct {
		name string
		a, b *image.NRGBA
		want []*model.Shift // of each region, left to right; residuals are upper bounds
	}{
		{"1px to the right", base, line(1, 0, 1, 0), []*model.Shift{{X: 1, Residual: 0.02}}},
		{"1px up", base, line(0, -1, 0, -1), []*model.Shift{{Y: -1, Residual: 0.02}}},
		{"2px and 1px", base, line(-2, 1, -2, 1), []*model.Shift{{X: -2, Y: 1, Residual: 0.02}}},
		{"far", base, line(14, -9, 14, -9), []*model.Shift{{X: 14, Y: -9, Residual: 0.02}}},
		{"parts that moved differently", base, line(0, -2, 3, 0), []*model.Shift{{Y: -2, Residual: 0.02}, {X: 3, Residual: 0.02}}},
		{"half a pixel", base, half(base), []*model.Shift{{X: 0.5, Residual: 0.15}}},
		{"a pixel and a half", base, half(line(1, 0, 1, 0)), []*model.Shift{{X: 1.5, Residual: 0.1}}},
		{"colour", base, recoloured, []*model.Shift{nil}},
		{"other text", blank, other, []*model.Shift{nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := compare(t, tt.a, tt.b, std)
			if len(r.Regions) != len(tt.want) {
				t.Errorf("%d regions, want %d", len(r.Regions), len(tt.want))
			}
			byX := map[float64]bool{}
			for _, g := range r.Regions {
				t.Logf("%s %+v %+v", g.ID, *g.Reference, g.Shift)
				byX[g.Reference.X] = true
				found := false
				for _, w := range tt.want {
					found = found || w == nil && g.Shift == nil ||
						w != nil && g.Shift != nil && w.X == g.Shift.X && w.Y == g.Shift.Y && g.Shift.Residual <= w.Residual
				}
				if !found || g.Soft {
					t.Errorf("%s: %+v, soft %v", g.ID, g.Shift, g.Soft)
				}
			}
		})
	}
}

func TestShiftRowsAndScale(t *testing.T) {
	// A title 2px higher and a caption 2px lower, close enough to be one region.
	draw := func(d int) *image.NRGBA {
		m := canvas(400, 200)
		text(m, 40, 80-d, 12, 1, ink)
		text(m, 40, 102+d, 12, 2, ink)
		return m
	}
	o := std
	o.Scale = 2
	r := compare(t, draw(0), draw(2), o)
	if len(r.Regions) != 2 || r.Regions[0].Shift == nil || r.Regions[1].Shift == nil ||
		*r.Regions[0].Shift != (model.Shift{Y: -1}) || *r.Regions[1].Shift != (model.Shift{Y: 1}) {
		for _, g := range r.Regions {
			t.Errorf("%+v %+v", *g.Reference, g.Shift)
		}
	}
}

func TestScheduling(t *testing.T) {
	a := on(encoded(t, photo(300, 220, 1, 0), 92))
	b := clone(a)
	draw.Draw(b, image.Rect(40, 120, 340, 340), encoded(t, photo(300, 220, 1, 0), 50), image.Point{}, draw.Src)
	fill(b, 60, 140, 50, 20, blue)
	fill(b, 0, 30, 420, 40, paper)
	text(b, 43, 41, 20, 77, ink)
	want := compare(t, a, b, std)
	for _, n := range []int{1, 2, 7} {
		old := runtime.GOMAXPROCS(n)
		for range 3 {
			if got := compare(t, a, b, std); !reflect.DeepEqual(got, want) {
				t.Errorf("another result with %d processors", n)
			}
		}
		runtime.GOMAXPROCS(old)
	}
}

func BenchmarkPhotos(b *testing.B) {
	large, small := photo(1440, 600, 1, 0), photo(280, 210, 3, 0)
	page := func(quality int, dx int) *image.NRGBA {
		m := page(1440, 8000)
		draw.Draw(m, image.Rect(0, 100, 1440, 700), encoded(b, large, quality), image.Point{}, draw.Src)
		s := encoded(b, small, quality)
		for i := range 40 {
			at := image.Pt(20+i%5*284, 900+i/5*340)
			fill(m, at.X, at.Y, 284, 330, paper)
			draw.Draw(m, s.Rect.Add(at), s, image.Point{}, draw.Src)
			text(m, at.X+dx, at.Y+230, 14, uint64(i), ink)
			text(m, at.X+2*dx, at.Y+290, 14, uint64(i), ink)
		}
		return m
	}
	benchmark(b, page(92, 0), page(60, 1))
}

// longPage is a very tall mobile page at two pixels per CSS pixel, and the same
// page with 150 differences of every kind.
func longPage(tb testing.TB) (a, b *image.NRGBA) {
	double := func(m *image.NRGBA) *image.NRGBA { return scaled(m, m.Rect.Dx()*2, m.Rect.Dy()*2) }
	a = canvas(780, 20000)
	b = canvas(780, 20000)
	shot := photo(300, 44, 1, 0)
	high, low := double(encoded(tb, shot, 92)), double(encoded(tb, shot, 60))
	for i := range 150 {
		y := 20 + i*133
		seed := uint64(i)
		block := func(dx, dy, icon int, seed uint64, c color.NRGBA) *image.NRGBA {
			m := canvas(390, 60)
			fill(m, 14+icon, 10, 14, 14, blue)
			fill(m, 18+icon, 14, 6, 6, paper)
			paragraph(m, 40+dx, 10+dy, 2, 24, seed, c)
			return double(m)
		}
		p, q := block(0, 0, 0, seed, ink), image.Image(nil)
		switch i % 6 {
		case 0:
			q = block(1, 0, 1, seed, ink)
		case 1:
			q = block(3, 1, -1, seed, ink)
		case 2:
			q = block(0, 0, 0, seed+500, ink)
		case 3:
			q = block(0, 0, 0, seed, color.NRGBA{200, 30, 30, 255})
		case 4:
			q = block(-6, -2, 4, seed, ink)
		case 5:
			p, q = high, low
		}
		draw.Draw(a, p.Rect.Add(image.Pt(0, y)), p, image.Point{}, draw.Src)
		draw.Draw(b, q.Bounds().Add(image.Pt(0, y)), q, image.Point{}, draw.Src)
	}
	return a, b
}

func TestSkipStudy(t *testing.T) {
	a, b := longPage(t)
	o := std
	o.Scale = 2
	full := compare(t, a, b, o)
	soft, moved := 0, 0
	for _, g := range full.Regions {
		if g.Soft {
			soft++
		} else if g.Shift != nil {
			moved++
		}
	}
	// Of each kind there are 25; three kinds moved, one of them in two parts.
	if soft != 25 || moved < 75 {
		t.Errorf("%d soft and %d moved regions", soft, moved)
	}
	o.SkipStudy = true
	r := compare(t, a, b, o)
	if r.Changed != full.Changed || r.Raw != full.Raw || r.Compared != full.Compared ||
		!reflect.DeepEqual(r.Bands, full.Bands) || !bytes.Equal(r.Mask.Pix, full.Mask.Pix) {
		t.Errorf("changed %d of %d, want %d of %d", r.Changed, r.Compared, full.Changed, full.Compared)
	}
	for _, g := range r.Regions {
		if g.Shift != nil || g.Soft {
			t.Fatalf("%s was studied", g.ID)
		}
	}
}

func BenchmarkLongPage(b *testing.B) {
	x, y := longPage(b)
	o := std
	o.Scale = 2
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Compare(context.Background(), x, y, o); err != nil {
			b.Fatal(err)
		}
	}
}
