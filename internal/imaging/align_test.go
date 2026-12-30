package imaging

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

// column draws blocks from top to bottom and records where each one starts.
type column struct {
	m  *image.NRGBA
	dx int
	y  int
	at []int
}

func (c *column) block(h int, f func(m *image.NRGBA, dx, y int)) {
	c.at = append(c.at, c.y)
	f(c.m, c.dx, c.y)
	c.y += h
}

func words(x, lines, n int, seed uint64, col color.NRGBA) func(*image.NRGBA, int, int) {
	return func(m *image.NRGBA, dx, y int) { paragraph(m, x+dx, y, lines, n, seed, col) }
}

// accordion has a header, eight boxes with a line each and a long footer. The
// boxes are more pixels taller and everything is dx to the right.
func accordion(more, dx, extra int) *column {
	c := &column{m: canvas(800, 2100+8*more+extra), dx: dx, y: 20}
	c.block(120, words(60, 4, 50, 1, ink))
	for i := range 8 {
		c.block(84+more, func(m *image.NRGBA, dx, y int) {
			h := 72 + more
			fill(m, 60+dx, y, 680, h, color.NRGBA{190, 190, 195, 255})
			fill(m, 61+dx, y+1, 678, h-2, paper)
			text(m, 80+dx, y+h/2-6, 14+i*3, uint64(100+i), ink)
			fill(m, 700+dx, y+h/2-1, 14, 2, ink)
		})
	}
	c.y += extra
	for i := range 8 { // the footer
		c.block(140, func(m *image.NRGBA, dx, y int) {
			fill(m, 40+dx, y, 720, 1, color.NRGBA{190, 190, 195, 255})
			text(m, 60+dx, y+14, 10+i, uint64(200+i), ink)
			paragraph(m, 60+dx, y+50, 3, 14+(i*5)%9, uint64(300+i*5), ink)
			paragraph(m, 420+dx, y+50, 2, 20-i, uint64(400+i*5), ink)
		})
	}
	return c
}

// misplaced checks that the middle of each block of a is paired with the same block
// of b, within some pixels, and returns how many are not.
func misplaced(t *testing.T, r *Result, a, b *column, half, slack int, more func(i int) int) (n int) {
	t.Helper()
	for i, y := range a.at {
		want := b.at[i] - y + more(i)
		mid := float64(y + half)
		for _, s := range r.Bands {
			if s.ReferenceY < 0 || mid < s.ReferenceY || mid >= s.ReferenceY+s.H {
				continue
			}
			if d := int(s.TargetY - s.ReferenceY); s.TargetY < 0 || d < want-slack || d > want+slack {
				t.Logf("block %d: offset %d, want %d", i, d, want)
				n++
			}
		}
	}
	return n
}

func TestAccordion(t *testing.T) {
	a := accordion(0, 0, 0)
	for _, tt := range []struct {
		name            string
		more, dx, extra int
	}{
		{"taller rows", 4, 0, 0},
		{"shorter rows", -4, 0, 0},
		{"displaced", 0, 7, 0},
		{"displaced, with an insertion", 0, 7, 90},
		{"displaced and taller, with an insertion", 4, 7, 90},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := accordion(tt.more, tt.dx, tt.extra)
			r := compare(t, a.m, b.m, std)
			// The text of a box is in its middle, so half of the difference is above it.
			// The first and the last step are of 2px, not worth a band.
			inside := func(i int) int {
				if i > 0 && i < 9 {
					return tt.more / 2
				}
				return 0
			}
			if n := misplaced(t, r, a, b, 36, 2, inside); n > 2 {
				t.Errorf("%d blocks out of place: %v", n, r.Bands)
			}
			if r.Raw < r.Changed {
				t.Errorf("changed %d, raw %d", r.Changed, r.Raw)
			}
			t.Logf("changed %d, raw %d, %d bands", r.Changed, r.Raw, len(r.Bands))
		})
	}
}

// sections are blocks of different content, each followed by a growing space.
func sections(grow int, col color.NRGBA) *column {
	c := &column{m: canvas(700, 1500+15*grow), y: 30}
	for i := range 6 {
		c.block(230+i*grow, func(m *image.NRGBA, dx, y int) {
			text(m, 40, y, 12+i, uint64(500+i), col)
			paragraph(m, 40, y+40, 5, 20+i*4, uint64(600+i*10), col)
		})
	}
	return c
}

func hintsOf(a, b *column, h, wrong int) []Hint {
	var out []Hint
	for i, y := range a.at {
		out = append(out, Hint{y, b.at[i] + wrong, h})
	}
	return out
}

func TestHints(t *testing.T) {
	a, b := sections(0, ink), sections(9, ink)
	plain := compare(t, a.m, b.m, std)
	if n := misplaced(t, plain, a, b, 50, 0, func(int) int { return 0 }); n > 0 || len(plain.Regions) != 5 {
		t.Errorf("without hints: %d out of place, %d regions, %v", n, len(plain.Regions), plain.Bands)
	}
	for _, g := range plain.Regions {
		if g.Reference != nil {
			t.Errorf("a section is reported: %+v", *g.Reference)
		}
	}
	lists := map[string][]Hint{
		"correct":       hintsOf(a, b, 130, 0),
		"wrong":         hintsOf(a, b, 130, 17),
		"wrong by 1px":  hintsOf(a, b, 130, 1),
		"of other rows": {{30, 720, 100}, {720, 30, 100}, {500, 500, 40}, {490, 1100, 300}},
		"out of range":  {{-5, 10, 10}, {10, -5, 10}, {99999, 0, 10}, {0, 99999, 10}, {10, 10, 0}, {1400, 3, 9999}},
	}
	for name, hints := range lists {
		o := std
		o.Hints = hints
		r := compare(t, a.m, b.m, o)
		if r.Changed != plain.Changed || r.Raw != plain.Raw || len(r.Regions) != len(plain.Regions) {
			t.Errorf("%s hints: changed %d, want %d, %v", name, r.Changed, plain.Changed, r.Bands)
		}
	}
}

func TestHintsHelp(t *testing.T) {
	// One line of text after each change of space: too little to pay for a band
	// without the DOM.
	draw := func(grow int) *column {
		c := &column{m: canvas(700, 700+grow*5), y: 30}
		for i := range 5 {
			c.block(120+grow*(i%2*2-1)*2, words(40, 1, 6, uint64(700+i), ink))
		}
		return c
	}
	a, b := draw(0), draw(1)
	plain := compare(t, a.m, b.m, std)
	o := std
	o.Hints = hintsOf(a, b, 12, 0)
	r := compare(t, a.m, b.m, o)
	if r.Changed > plain.Changed {
		t.Errorf("changed %d with the hints, %d without", r.Changed, plain.Changed)
	}

	// An element that moved alone stays a difference, whatever the DOM says.
	x := page(600, 900)
	y := clone(x)
	fill(y, 0, 310, 600, 80, paper)
	paragraph(y, 20, 321, 3, 40, 1020, ink)
	o.Hints = []Hint{{100, 100, 60}, {210, 210, 60}, {320, 321, 60}, {430, 430, 60}, {540, 540, 60}}
	if r := compare(t, x, y, o); len(r.Bands) != 1 || len(r.Regions) != 1 {
		t.Errorf("a moved element was absorbed: %v", r.Bands)
	}
}

func TestSectionThatGrew(t *testing.T) {
	// The strip between two sections is one region, also when all is displaced.
	grown := func(extra, dx int) *image.NRGBA {
		m := canvas(700, 900+extra)
		paragraph(m, 40+dx, 30, 8, 40, 1, ink)
		fill(m, 40+dx, 230, 600, 100+extra, grey)
		paragraph(m, 60+dx, 250, 3, 30, 30, ink)
		paragraph(m, 40+dx, 380+extra, 20, 40, 60, ink)
		return m
	}
	for _, dx := range []int{0, 7} {
		r := compare(t, grown(0, 0), grown(60, dx), std)
		strips := []*model.Rect{}
		for _, g := range r.Regions {
			if g.Reference == nil {
				strips = append(strips, g.Target)
			}
		}
		if len(strips) != 1 || strips[0].H != 60 {
			t.Errorf("displaced by %d: %d strips, %v", dx, len(strips), r.Bands)
		}
	}
	// Other photographs at the same place are not worth a band.
	a, b := canvas(700, 900), canvas(700, 900)
	for _, m := range []*image.NRGBA{a, b} {
		paragraph(m, 40, 20, 4, 40, 1, ink)
		paragraph(m, 40, 600, 10, 40, 60, ink)
	}
	draw.Draw(a, image.Rect(40, 130, 640, 560), photo(600, 430, 1, 0), image.Point{}, draw.Src)
	draw.Draw(b, image.Rect(40, 130, 640, 560), photo(600, 430, 2, 0), image.Point{}, draw.Src)
	if r := compare(t, a, b, std); len(r.Bands) != 1 {
		t.Errorf("another photograph: %v", r.Bands)
	}
}

func TestHintDoesNotDelayABand(t *testing.T) {
	// A list with one more item, a button of another colour and a heading. The
	// label of the button makes the wrong offset almost as good as the right one,
	// and the band must not wait for the hint of the heading for that.
	draw := func(more int, button color.NRGBA) *image.NRGBA {
		m := canvas(1440, 1340+more)
		words(40, 1, 6, 900, ink)(m, 0, 30)
		fill(m, 20, 100, 432, 216+more, grey)
		fill(m, 36, 200, 400, 100+more, color.NRGBA{128, 128, 128, 255})
		fill(m, 20, 356+more, 164, 48, button)
		for y := range 20 {
			for k := range 10 {
				fill(m, 60+k*8+y%5, 366+more+y, 3+k%3, 1, paper)
			}
		}
		words(20, 1, 5, 901, ink)(m, 0, 466+more)
		paragraph(m, 20, 510+more, 4, 40, 902, ink)
		fill(m, 0, 640+more, 1440, 700, color.NRGBA{228, 235, 226, 255})
		return m
	}
	signed := func(m *image.NRGBA) *signature {
		f, err := flatten(t.Context(), m, m.Rect)
		if err != nil {
			t.Fatal(err)
		}
		s, err := sign(t.Context(), f, f.w)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	const more = 37
	a, b := signed(draw(0, color.NRGBA{11, 105, 163, 255})), signed(draw(more, color.NRGBA{179, 38, 30, 255}))
	hints := []Hint{{30, 30, 12}, {466, 466 + more, 12}, {510, 510 + more, 60}}
	for _, h := range [][]Hint{nil, hints} {
		segs, err := bestPath(t.Context(), a, b, []int{0, more}, h, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(segs) != 2 || segs[1].d != more || segs[1].r0 > 300 {
			t.Errorf("with %d hints the lower part starts too late: %v", len(h), segs)
		}
	}
}
