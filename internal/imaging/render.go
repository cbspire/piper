package imaging

import (
	"context"
	"encoding/binary"
	"image"
	"math"
)

const (
	changedColour = opaque | 30<<16 | 0<<8 | 224 // red
	blankTint     = opaque | 208<<16 | 208<<8 | 255
	heatCell      = 4 // CSS pixels
)

// faded returns the pale grey of a reference pixel.
func faded(p uint32) uint32 {
	v := uint32(255 - (255-luma(p))*0.22 + 0.5)
	return opaque | v<<16 | v<<8 | v
}

// render draws the images. Everything is in reference coordinates.
func (c *comparison) render(ctx context.Context, res *Result) error {
	w, h := c.a.w, c.a.h
	box := image.Rect(0, 0, w, h)
	res.Mask = image.NewGray(box)
	if box.Empty() {
		if !c.o.MaskOnly {
			res.Diff, res.Heatmap = image.NewNRGBA(box), image.NewNRGBA(box)
		}
		return ctx.Err()
	}
	if c.o.MaskOnly {
		return parallel(ctx, h, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				mask := res.Mask.Pix[y*res.Mask.Stride:]
				for x, d := range c.delta[y*w:][:w] {
					if d != 0 {
						mask[x] = 255
					}
				}
			}
		})
	}
	res.Diff, res.Heatmap = image.NewNRGBA(box), image.NewNRGBA(box)
	heat, err := c.density(ctx)
	if err != nil {
		return err
	}
	blank := make([]bool, h)
	for _, s := range c.blank {
		for y := s.ry; y < s.ry+s.h; y++ {
			blank[y] = true
		}
	}
	return parallel(ctx, h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			src := c.a.row(y, 0, w)
			delta := c.delta[y*w:][:w]
			diff, hot, mask := res.Diff.Pix[y*res.Diff.Stride:], res.Heatmap.Pix[y*res.Heatmap.Stride:], res.Mask.Pix[y*res.Mask.Stride:]
			row := heat.row(y)
			last, grey := uint32(opaque), faded(opaque)
			for x := range w {
				if p := px(src, x); p != last {
					last, grey = p, faded(p)
				}
				out := grey
				if delta[x] != 0 {
					out = changedColour
					mask[x] = 255
				} else if blank[y] {
					out = blankTint
				}
				binary.LittleEndian.PutUint32(diff[x*4:], out)
				binary.LittleEndian.PutUint32(hot[x*4:], row.blend(x, grey))
			}
		}
	})
}

// density is the mean distance around each cell of a grid, 0 to 1.
type density struct {
	size, w, h int
	v          []float32
}

func (c *comparison) density(ctx context.Context) (*density, error) {
	size := max(2, int(math.Round(heatCell*c.o.Scale)))
	d := &density{size: size, w: (c.a.w + size - 1) / size, h: (c.a.h + size - 1) / size}
	d.v = make([]float32, d.w*d.h)
	tmp := make([]float32, d.w*d.h)
	area := float32(size * size * 255)
	if err := parallel(ctx, d.h, func(t0, t1 int) {
		for y := t0 * size; y < min(c.a.h, t1*size); y++ {
			line := d.v[y/size*d.w:][:d.w]
			for x, v := range c.delta[y*c.a.w:][:c.a.w] {
				if v != 0 {
					line[x/size] += float32(v) / area
				}
			}
		}
	}); err != nil {
		return nil, err
	}
	// Two passes of a small triangle filter in each direction.
	for range 2 {
		if err := parallel(ctx, d.h, func(t0, t1 int) {
			for y := t0; y < t1; y++ {
				in, out := d.v[y*d.w:][:d.w], tmp[y*d.w:][:d.w]
				for x := range in {
					out[x] = (in[max(0, x-1)] + 2*in[x] + in[min(d.w-1, x+1)]) / 4
				}
			}
		}); err != nil {
			return nil, err
		}
		if err := parallel(ctx, d.h, func(t0, t1 int) {
			for y := t0; y < t1; y++ {
				up, mid, down := tmp[max(0, y-1)*d.w:], tmp[y*d.w:], tmp[min(d.h-1, y+1)*d.w:]
				out := d.v[y*d.w:][:d.w]
				for x := range out {
					out[x] = (up[x] + 2*mid[x] + down[x]) / 4
				}
			}
		}); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// densityRow interpolates the grid along a row of pixels.
type densityRow struct {
	d      *density
	r0, r1 []float32
	fy     float32
	empty  bool
}

func (d *density) row(y int) densityRow {
	pos := (float32(y)+0.5)/float32(d.size) - 0.5
	i := int(math.Floor(float64(pos)))
	r := densityRow{d: d, fy: pos - float32(i), empty: true}
	r.r0 = d.v[max(0, i)*d.w:][:d.w]
	r.r1 = d.v[min(d.h-1, i+1)*d.w:][:d.w]
	for x := range r.r0 {
		if r.r0[x] != 0 || r.r1[x] != 0 {
			r.empty = false
			break
		}
	}
	return r
}

func (r *densityRow) blend(x int, grey uint32) uint32 {
	if r.empty {
		return grey
	}
	pos := (float32(x)+0.5)/float32(r.d.size) - 0.5
	i := int(pos+1) - 1
	f := pos - float32(i)
	a, b := max(0, i), min(r.d.w-1, i+1)
	top := r.r0[a]*(1-f) + r.r0[b]*f
	bottom := r.r1[a]*(1-f) + r.r1[b]*f
	v := top*(1-r.fy) + bottom*r.fy
	if v < 0.0005 {
		return grey
	}
	// The square root keeps thin text visible next to solid areas.
	c := heatColours[min(255, int(math.Sqrt(float64(v))*255))]
	mixed := uint32(opaque)
	for s := 0; s < 24; s += 8 {
		g := float32(grey >> s & 255)
		mixed |= uint32(g+(float32(c.rgb>>s&255)-g)*c.alpha+0.5) << s
	}
	return mixed
}

type heatColour struct {
	rgb   uint32
	alpha float32
}

// heatColours goes from pale yellow through orange and magenta to near black.
// Lightness falls steadily, so the order also reads without colour.
var heatColours = func() (table [256]heatColour) {
	stops := [][3]float64{{252, 253, 191}, {254, 176, 120}, {241, 96, 93}, {183, 55, 121}, {114, 31, 129}, {45, 17, 96}}
	for i := range table {
		t := float64(i) / 255
		p := t * float64(len(stops)-1)
		k := min(int(p), len(stops)-2)
		f := p - float64(k)
		for ch := range 3 {
			table[i].rgb |= uint32(stops[k][ch]*(1-f)+stops[k+1][ch]*f+0.5) << (8 * ch)
		}
		table[i].alpha = float32(min(0.92, 0.2+t*4))
	}
	return
}()
