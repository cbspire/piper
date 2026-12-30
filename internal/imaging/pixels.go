package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

const (
	opaque    = 0xff000000
	white     = 0xffffffff
	maxYIQ    = 35215.0 // largest weighted squared YIQ distance between two sRGB colours
	aaMaxMove = 0.4     // part of the local contrast an anti-aliased pixel may change
)

// flat is an opaque image with 4 bytes per pixel, R first. Coordinates start at
// 0,0; only the area it was made for can be read.
type flat struct {
	pix    []byte
	base   int // index of pixel 0,0; negative when pix holds only an inner area
	stride int
	w, h   int
}

func (f *flat) at(x, y int) uint32 {
	return binary.LittleEndian.Uint32(f.pix[f.base+y*f.stride+x*4:])
}

// row returns the bytes of the pixels x0 to x1 of a row.
func (f *flat) row(y, x0, x1 int) []byte {
	i := f.base + y*f.stride
	return f.pix[i+x0*4 : i+x1*4]
}

func px(row []byte, x int) uint32 { return binary.LittleEndian.Uint32(row[x*4:]) }

// flatten gives access to an area of an image, composited on white. Opaque
// NRGBA and RGBA images are used in place.
func flatten(ctx context.Context, img image.Image, area image.Rectangle) (*flat, error) {
	b := img.Bounds()
	f := &flat{w: b.Dx(), h: b.Dy()}
	area = area.Intersect(image.Rect(0, 0, f.w, f.h))
	if area.Empty() {
		return f, ctx.Err()
	}
	var src []byte
	var stride int
	switch m := img.(type) {
	case *image.NRGBA:
		src, stride = m.Pix[m.PixOffset(b.Min.X, b.Min.Y):], m.Stride
	case *image.RGBA:
		src, stride = m.Pix[m.PixOffset(b.Min.X, b.Min.Y):], m.Stride
	}
	if src != nil {
		direct := &flat{pix: src, stride: stride, w: f.w, h: f.h}
		var translucent atomic.Bool
		err := parallel(ctx, area.Dy(), func(y0, y1 int) {
			for y := area.Min.Y + y0; y < area.Min.Y+y1 && !translucent.Load(); y++ {
				all := uint32(opaque)
				row := direct.row(y, area.Min.X, area.Max.X)
				for x := 0; x < len(row); x += 4 {
					all &= binary.LittleEndian.Uint32(row[x:])
				}
				if all&opaque != opaque {
					translucent.Store(true)
				}
			}
		})
		if err != nil || !translucent.Load() {
			return direct, err
		}
	}
	f.stride = area.Dx() * 4
	f.pix = make([]byte, f.stride*area.Dy())
	f.base = -area.Min.Y*f.stride - area.Min.X*4
	nrgba, _ := img.(*image.NRGBA)
	err := parallel(ctx, area.Dy(), func(y0, y1 int) {
		for y := area.Min.Y + y0; y < area.Min.Y+y1; y++ {
			out := f.row(y, area.Min.X, area.Max.X)
			for x := area.Min.X; x < area.Max.X; x++ {
				var c color.NRGBA
				if nrgba != nil {
					c = nrgba.NRGBAAt(b.Min.X+x, b.Min.Y+y)
				} else {
					c = color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
				}
				a := uint32(c.A)
				over := func(v uint8) byte { return byte((uint32(v)*a + 255*(255-a) + 127) / 255) }
				i := (x - area.Min.X) * 4
				out[i], out[i+1], out[i+2], out[i+3] = over(c.R), over(c.G), over(c.B), 255
			}
		}
	})
	return f, err
}

// yiq is the squared perceptual distance of two colours, 0 to maxYIQ.
func yiq(a, b uint32) float32 {
	if a == b {
		return 0
	}
	r := float32(int(a&255) - int(b&255))
	g := float32(int(a>>8&255) - int(b>>8&255))
	bl := float32(int(a>>16&255) - int(b>>16&255))
	y := r*0.29889531 + g*0.58662247 + bl*0.11448223
	i := r*0.59597799 - g*0.27417610 - bl*0.32180189
	q := r*0.21147017 - g*0.52261711 + bl*0.31114694
	return 0.5053*y*y + 0.299*i*i + 0.1957*q*q
}

func luma(a uint32) float32 {
	return float32(a&255)*0.29889531 + float32(a>>8&255)*0.58662247 + float32(a>>16&255)*0.11448223
}

// The distance shown to users is the square root of the linear YIQ distance:
// 0 for equal colours, 1 for the most distant ones, and 0.1 for one percent of
// the range (under 3 grey levels), about the smallest step an eye can see
// between two flat areas. A linear scale would put common design differences,
// such as white and #fafafa, at 0.02.

// limitFor converts a threshold on that distance in one on yiq.
func limitFor(threshold float64) float32 {
	return float32(maxYIQ * math.Pow(max(threshold, 0), 4))
}

// quantise stores a distance in a byte. A changed pixel is never 0.
func quantise(d float32) uint8 {
	v := math.Sqrt(math.Sqrt(float64(d) / maxYIQ))
	return uint8(min(255, max(1, math.Round(v*255))))
}

// comparer holds the colour rule shared by Compare and CountChanged.
type comparer struct {
	a, b             *flat
	limit            float32
	aa               bool
	ignoreA, ignoreB []image.Rectangle
}

func newComparer(a, b *flat, o Options) *comparer {
	return &comparer{a: a, b: b, limit: limitFor(o.Threshold), aa: o.AntiAliasing,
		ignoreA: o.IgnoreReference, ignoreB: o.IgnoreTarget}
}

// skips marks the ignored pixels of a pair of rows, or of one row when the
// other is negative. It returns nil when there are none. shiftA and shiftB are
// the x of the first pixel on each side.
func (c *comparer) skips(ay, by, shiftA, shiftB, n int, buf []bool) ([]bool, int) {
	found := false
	mark := func(rects []image.Rectangle, y, shift int) {
		for _, r := range rects {
			if y < r.Min.Y || y >= r.Max.Y {
				continue
			}
			x0, x1 := max(0, r.Min.X-shift), min(n, r.Max.X-shift)
			if x0 >= x1 {
				continue
			}
			if !found {
				clear(buf[:n])
				found = true
			}
			for x := x0; x < x1; x++ {
				buf[x] = true
			}
		}
	}
	if ay >= 0 {
		mark(c.ignoreA, ay, shiftA)
	}
	if by >= 0 {
		mark(c.ignoreB, by, shiftB)
	}
	if !found {
		return nil, 0
	}
	count := 0
	for _, s := range buf[:n] {
		if s {
			count++
		}
	}
	return buf[:n], count
}

// diffRow compares n pixels of a row of each image. When out is not nil it
// receives the quantised distance of the changed pixels.
func (c *comparer) diffRow(ay, by, ax, bx, n int, skip []bool, out []uint8) int {
	ra, rb := c.a.row(ay, ax, ax+n), c.b.row(by, bx, bx+n)
	if bytes.Equal(ra, rb) {
		return 0
	}
	changed := 0
	for x := 0; x < n; x++ {
		if x+1 < n && binary.LittleEndian.Uint64(ra[x*4:]) == binary.LittleEndian.Uint64(rb[x*4:]) {
			x++
			continue
		}
		p, q := px(ra, x), px(rb, x)
		if p == q || skip != nil && skip[x] {
			continue
		}
		d := yiq(p, q)
		if d <= c.limit || c.aa && c.antialiased(ax+x, ay, bx+x, by, d) {
			continue
		}
		changed++
		if out != nil {
			out[x] = quantise(d)
		}
	}
	return changed
}

// antialiased tells that a difference is only a different smoothing of the same
// edge. The neighbour test alone would also hide text moved by a whole pixel,
// since each soft pixel of a glyph is on an edge. A move of one pixel changes
// at least one pixel across each edge by half of the contrast or more, so
// larger changes than aaMaxMove are always kept.
func (c *comparer) antialiased(ax, ay, bx, by int, d float32) bool {
	if d > aaMaxMove*aaMaxMove*maxYIQ {
		return false
	}
	return softEdge(c.a, c.b, ax, ay, bx, by, d) || softEdge(c.b, c.a, bx, by, ax, ay, d)
}

func softEdge(f, g *flat, x, y, gx, gy int, d float32) bool {
	centre := f.at(x, y)
	yc := luma(centre)
	equal := 0
	if x == 0 || y == 0 || x == f.w-1 || y == f.h-1 {
		equal = 1
	}
	var lo, hi float32
	var lx, ly, hx, hy int
	for ny := max(0, y-1); ny <= min(f.h-1, y+1); ny++ {
		for nx := max(0, x-1); nx <= min(f.w-1, x+1); nx++ {
			if nx == x && ny == y {
				continue
			}
			delta := luma(f.at(nx, ny)) - yc
			switch {
			case delta == 0:
				if equal++; equal > 2 {
					return false
				}
			case delta < lo:
				lo, lx, ly = delta, nx, ny
			case delta > hi:
				hi, hx, hy = delta, nx, ny
			}
		}
	}
	if lo == 0 || hi == 0 {
		return false
	}
	if d > aaMaxMove*aaMaxMove*yiq(f.at(lx, ly), f.at(hx, hy)) {
		return false
	}
	return siblings(f, lx, ly) && siblings(g, gx+lx-x, gy+ly-y) ||
		siblings(f, hx, hy) && siblings(g, gx+hx-x, gy+hy-y)
}

// siblings tells that a pixel is part of a flat area.
func siblings(f *flat, x, y int) bool {
	if x < 0 || y < 0 || x >= f.w || y >= f.h {
		return false
	}
	equal := 0
	if x == 0 || y == 0 || x == f.w-1 || y == f.h-1 {
		equal = 1
	}
	v := f.at(x, y)
	for ny := max(0, y-1); ny <= min(f.h-1, y+1); ny++ {
		for nx := max(0, x-1); nx <= min(f.w-1, x+1); nx++ {
			if (nx != x || ny != y) && f.at(nx, ny) == v {
				if equal++; equal > 2 {
					return true
				}
			}
		}
	}
	return false
}

// parallel runs fn over blocks of [0,n) and stops early when ctx is done.
func parallel(ctx context.Context, n int, fn func(from, to int)) error {
	return each(ctx, n, 32, fn)
}

// each is parallel with a chosen block size.
func each(ctx context.Context, n, block int, fn func(from, to int)) error {
	workers := min(runtime.GOMAXPROCS(0), (n+block-1)/block)
	var next atomic.Int64
	work := func() {
		for ctx.Err() == nil {
			from := int(next.Add(int64(block))) - block
			if from >= n {
				return
			}
			fn(from, min(n, from+block))
		}
	}
	var wg sync.WaitGroup
	for range workers - 1 {
		wg.Go(work)
	}
	work()
	wg.Wait()
	return ctx.Err()
}
