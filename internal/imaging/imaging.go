// Package imaging compares two screenshots. It knows nothing about the DOM.
package imaging

import (
	"context"
	"image"
	"sync/atomic"

	"github.com/cbspire/piper/internal/model"
)

// Options for Compare. Rectangles are in device pixels.
type Options struct {
	Threshold       float64
	AntiAliasing    bool
	MinRegionArea   int
	IgnoreReference []image.Rectangle
	IgnoreTarget    []image.Rectangle
	Scale           float64 // device pixels per CSS pixel, for the rectangles in the result
	SkipStudy       bool    // leave Shift and Soft out, for callers that only count pixels
	MaskOnly        bool    // draw no Diff and no Heatmap, each as large as the reference
	Hints           []Hint  // places that are likely to correspond, optional
}

// Hint says that H rows of the reference from RefY probably show the same
// content as those of the target from TgtY, in device pixels. Hints propose
// offsets and make it easier to start a band there; the pixels decide.
type Hint struct{ RefY, TgtY, H int }

// Result of a comparison. Images are in reference coordinates, except that
// strips that exist only in the target are not in them.
//
// Bands and Regions are in CSS pixels; the counts are device pixels.
//
// Changed is the sum of ChangedPixels over Regions: clusters smaller than
// MinRegionArea are noise and are removed from the count and from the images
// too. Raw is not filtered.
//
// A strip that exists on one side only is one region. Its changed pixels are
// those that are not plain background, that is, not the page background nor the
// colour right above or below the strip. Blank space is a visible difference
// but has no such pixels, so a strip counts at least one pixel for each row; the
// region of a blank strip covers all of it, with a MeanDelta of 0. All pixels of
// a strip are in Compared. Columns past the width of the narrower image are
// changed entirely.
type Result struct {
	Bands    []model.Band
	Regions  []model.Region
	Changed  int
	Raw      int
	RawTotal int
	Compared int
	Ignored  int
	Diff     *image.NRGBA
	Heatmap  *image.NRGBA
	Mask     *image.Gray
}

// strip is a band in device pixels. Its y is -1 on the side where it is absent.
// top is its position in the canvas that holds the strips of both sides.
type strip struct{ ry, ty, h, top int }

func strips(segs []segment, refH, tgtH int) []strip {
	var out []strip
	r, t, top := 0, 0, 0
	add := func(ry, ty, h int) {
		if h > 0 {
			out = append(out, strip{ry, ty, h, top})
			top += h
		}
	}
	for _, s := range append(segs, segment{refH, refH, tgtH - refH}) {
		add(r, -1, s.r0-r)
		add(-1, t, s.r0+s.d-t)
		add(s.r0, s.r0+s.d, s.r1-s.r0)
		r, t = s.r1, s.r1+s.d
	}
	return out
}

// Compare aligns the two images vertically and compares the aligned content.
func Compare(ctx context.Context, ref, tgt image.Image, o Options) (*Result, error) {
	if o.Scale <= 0 {
		o.Scale = 1
	}
	a, err := flatten(ctx, ref, image.Rect(0, 0, ref.Bounds().Dx(), ref.Bounds().Dy()))
	if err != nil {
		return nil, err
	}
	b, err := flatten(ctx, tgt, image.Rect(0, 0, tgt.Bounds().Dx(), tgt.Bounds().Dy()))
	if err != nil {
		return nil, err
	}
	common := min(a.w, b.w)
	sa, err := sign(ctx, a, common)
	if err != nil {
		return nil, err
	}
	sb, err := sign(ctx, b, common)
	if err != nil {
		return nil, err
	}
	segs, err := align(ctx, a, b, sa, sb, o.Hints, o.Scale)
	if err != nil {
		return nil, err
	}

	run := &comparison{comparer: newComparer(a, b, o), o: o, sa: sa, sb: sb,
		delta: make([]uint8, a.w*a.h), sameOffset: make([]bool, a.h)}
	res := &Result{}
	for _, s := range strips(segs, a.h, b.h) {
		res.Bands = append(res.Bands, model.Band{ReferenceY: css(s.ry, o.Scale), TargetY: css(s.ty, o.Scale), H: float64(s.h) / o.Scale})
		if s.ry >= 0 && s.ty >= 0 {
			err = run.paired(ctx, s)
		} else {
			err = run.oneSided(ctx, s)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := run.rawRows(ctx); err != nil {
		return nil, err
	}
	res.Regions = run.sorted()
	for _, r := range res.Regions {
		res.Changed += r.ChangedPixels
	}
	res.Raw, res.RawTotal = int(run.raw.Load()), int(run.rawTotal.Load())
	res.Compared, res.Ignored = int(run.compared.Load()), int(run.ignored.Load())
	if err := run.render(ctx, res); err != nil {
		return nil, err
	}
	return res, nil
}

// css converts a coordinate and keeps the -1 of an absent side.
func css(v int, scale float64) float64 {
	if v < 0 {
		return -1
	}
	return float64(v) / scale
}

// comparison is the state of one call to Compare.
type comparison struct {
	*comparer
	o          Options
	sa, sb     *signature
	delta      []uint8 // distance of the changed pixels, in reference coordinates
	sameOffset []bool  // rows already counted in raw
	blank      []strip // blank strips of the reference
	regions    []placed
	studies    *studies // made for the first band with changes

	raw, rawTotal, compared, ignored atomic.Int64
}

// paired compares a band that exists on both sides.
func (c *comparison) paired(ctx context.Context, s strip) error {
	wa, common, wide := c.a.w, min(c.a.w, c.b.w), max(c.a.w, c.b.w)
	extra := cluster{x0: wide, y0: s.h}
	rows := make([]cluster, s.h) // changed pixels of the columns that only one image has
	err := parallel(ctx, s.h, func(y0, y1 int) {
		buf := make([]bool, wide)
		for y := y0; y < y1; y++ {
			ay, by := s.ry+y, s.ty+y
			skip, n := c.skips(ay, by, 0, 0, common, buf)
			changed := c.diffRow(ay, by, 0, 0, common, skip, c.delta[ay*wa:ay*wa+common])
			total := common - n
			c.ignored.Add(int64(n))
			if wide > common {
				f, bg, sy, qa, qb := c.a, c.sa.bg, ay, ay, -1
				if c.b.w == wide {
					f, bg, sy, qa, qb = c.b, c.sb.bg, by, -1, by
				}
				skip, n := c.skips(qa, qb, common, common, wide-common, buf)
				c.ignored.Add(int64(n))
				row := f.row(sy, common, wide)
				r := &rows[y]
				*r = cluster{x0: wide, y0: y, y1: y + 1}
				for x := range wide - common {
					if skip != nil && skip[x] {
						continue
					}
					d := quantise(yiq(px(row, x), bg))
					r.count++
					r.sum += int(d)
					r.x0, r.x1 = min(r.x0, common+x), common+x+1
					if f == c.a {
						c.delta[ay*wa+common+x] = d
					}
				}
				changed += r.count
				total += r.count
			}
			c.compared.Add(int64(total))
			if ay == by {
				c.sameOffset[ay] = true
				c.raw.Add(int64(changed))
				c.rawTotal.Add(int64(total))
			}
		}
	})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.count > 0 {
			extra.merge(r)
		}
	}
	if extra.count > 0 {
		c.place(s, extra, wa == wide, wa != wide)
	}
	list, err := c.clusters(ctx, s, common)
	if err != nil {
		return err
	}
	if c.o.SkipStudy {
		for _, k := range list {
			c.place(s, k, true, true)
		}
		return nil
	}
	if c.studies == nil && len(list) > 0 {
		if c.studies, err = c.newStudies(ctx); err != nil {
			return err
		}
	}
	found, err := c.describe(ctx, s, list)
	for _, r := range found {
		p := c.place(s, r.cluster, true, true)
		p.Shift, p.Soft = r.shift, r.soft
	}
	return err
}

// oneSided measures a strip that has no counterpart.
func (c *comparison) oneSided(ctx context.Context, s strip) error {
	f, sig, y := c.a, c.sa, s.ry
	inRef := s.ry >= 0
	if !inRef {
		f, sig, y = c.b, c.sb, s.ty
	}
	var above, below []byte
	if y > 0 {
		above = f.row(y-1, 0, f.w)
	}
	if y+s.h < f.h {
		below = f.row(y+s.h, 0, f.w)
	}
	rows := make([]cluster, s.h)
	var visible atomic.Int64
	err := parallel(ctx, s.h, func(y0, y1 int) {
		buf := make([]bool, f.w)
		for i := y0; i < y1; i++ {
			fy := y + i
			ay, by := fy, -1
			if !inRef {
				ay, by = -1, fy
			}
			skip, n := c.skips(ay, by, 0, 0, f.w, buf)
			c.ignored.Add(int64(n))
			c.compared.Add(int64(f.w - n))
			if n < f.w {
				visible.Add(1)
			}
			row := f.row(fy, 0, f.w)
			r := &rows[i]
			*r = cluster{x0: f.w, y0: i, y1: i + 1}
			for x := range f.w {
				p := px(row, x)
				if p == sig.bg || skip != nil && skip[x] {
					continue
				}
				d := yiq(p, sig.bg)
				if d <= c.limit || above != nil && yiq(p, px(above, x)) <= c.limit ||
					below != nil && yiq(p, px(below, x)) <= c.limit {
					continue
				}
				r.count++
				r.sum += int(quantise(d))
				r.x0, r.x1 = min(r.x0, x), x+1
				if inRef {
					c.delta[fy*f.w+x] = quantise(d)
				}
			}
		}
	})
	if err != nil || visible.Load() == 0 {
		return err
	}
	all := cluster{x0: f.w, y0: s.h}
	for _, r := range rows {
		if r.count > 0 {
			all.merge(r)
		}
	}
	if all.count == 0 {
		all = cluster{x1: f.w, y1: s.h}
		if inRef {
			c.blank = append(c.blank, s)
		}
	}
	all.floor = int(visible.Load())
	c.place(s, all, inRef, !inRef)
	return nil
}

// rawRows compares the same coordinates where the alignment did not.
func (c *comparison) rawRows(ctx context.Context) error {
	common, wide := min(c.a.w, c.b.w), max(c.a.w, c.b.w)
	return parallel(ctx, max(c.a.h, c.b.h), func(y0, y1 int) {
		buf := make([]bool, wide)
		for y := y0; y < y1; y++ {
			inA, inB := y < c.a.h, y < c.b.h
			if inA && c.sameOffset[y] {
				continue
			}
			ay, by, n := -1, -1, 0
			if inA {
				ay, n = y, c.a.w
			}
			if inB {
				by, n = y, max(n, c.b.w)
			}
			skip, ignored := c.skips(ay, by, 0, 0, n, buf)
			changed := n - ignored
			if inA && inB {
				changed = c.diffRow(y, y, 0, 0, common, skip, nil)
				for x := common; x < n; x++ {
					if skip == nil || !skip[x] {
						changed++
					}
				}
			}
			c.raw.Add(int64(changed))
			c.rawTotal.Add(int64(n - ignored))
		}
	})
}

// CountChanged compares two areas of equal size without alignment and returns
// the number of changed pixels. Pixels outside an image count as changed.
//
// It applies the same colour, anti-aliasing and ignore rules as Compare, but not
// MinRegionArea. The areas are relative to the top left of each image.
func CountChanged(ref, tgt image.Image, refRect, tgtRect image.Rectangle, o Options) int {
	ctx := context.Background()
	w, h := max(refRect.Dx(), tgtRect.Dx()), max(refRect.Dy(), tgtRect.Dy())
	if w <= 0 || h <= 0 {
		return 0
	}
	// The neighbour test reads two pixels around.
	a, _ := flatten(ctx, ref, refRect.Inset(-2))
	b, _ := flatten(ctx, tgt, tgtRect.Inset(-2))
	c := newComparer(a, b, o)
	ra, rb := refRect.Min, tgtRect.Min
	// Columns that exist on both sides.
	x0 := max(0, -ra.X, -rb.X)
	x1 := min(refRect.Dx(), tgtRect.Dx(), a.w-ra.X, b.w-rb.X)
	var total atomic.Int64
	_ = parallel(ctx, h, func(y0, y1 int) {
		buf := make([]bool, w)
		for y := y0; y < y1; y++ {
			skip, n := c.skips(ra.Y+y, rb.Y+y, ra.X, rb.X, w, buf)
			ay, by := ra.Y+y, rb.Y+y
			if x0 >= x1 || ay < 0 || by < 0 || ay >= a.h || by >= b.h || y >= refRect.Dy() || y >= tgtRect.Dy() {
				total.Add(int64(w - n))
				continue
			}
			outside := 0
			for x := range w {
				if (x < x0 || x >= x1) && (skip == nil || !skip[x]) {
					outside++
				}
			}
			var inner []bool
			if skip != nil {
				inner = skip[x0:x1]
			}
			total.Add(int64(outside + c.diffRow(ay, by, ra.X+x0, rb.X+x0, x1-x0, inner, nil)))
		}
	})
	return int(total.Load())
}
