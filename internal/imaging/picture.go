package imaging

import (
	"math"
	"slices"
)

// Same picture, different encoding
//
// Compression and resampling change many pixels by a little, in both
// directions. The mean of a small cell hides that, while other content, a
// changed text or a changed colour stays visible in it. A region is Soft only
// when every part of it passes the tests below; in doubt it is not.
//
// A picture drawn up to two pixels larger, or cropped or moved by that much, is
// still the same picture: it is Soft, with a Shift when all of it moved by the
// same amount and without one when it was scaled. The size of the box tells the
// rest. This is accepted only for continuous tones: text and flat drawings that
// moved by a fraction of a pixel are a movement, not an encoding.
//
// When small separate parts of a photograph fail and all the rest passes, such as
// a badge on it, each of them becomes a region of its own that is not Soft.

const (
	softSize    = 16      // CSS pixels, smallest side: less is a glyph or an icon
	softChanged = 64      // pixels: fewer say nothing about the picture
	softCell    = 4       // CSS pixels averaged together
	softMean    = 5.0     // levels between the averaged pictures
	softRatio   = 0.5     // difference of squares of eight cells over the difference of the pixels
	softPattern = 0.98    // correlation of the averaged pictures
	softLocal   = 18.0    // levels, in any square of two cells
	softBias    = 6.0     // levels, in any square of eight cells
	softTone    = 0.4     // share of small steps between neighbours in a photograph
	softPixels  = 1 << 19 // sampled
	badgeShare  = 0.25    // of the region that the separate parts can take
	maxBadges   = 4
	tileCSS     = 64
)

// cells holds the averaged differences of a region.
type cells struct {
	size, step, w, h int
	diff             [][3]float32 // target minus reference
	mean             [][3]float32 // reference
	fine             []float32    // mean difference of the pixels
}

type softness struct{ mean, ratio, pattern, bias float64 }

// pictureBases returns the movements for which a cluster can be the same
// picture, after a cheap look at some cells: most regions stop here.
func (m *motion) pictureBases(k cluster, pts []point, v movement) []movement {
	size := int(softSize * m.o.Scale)
	if k.x1-k.x0 < size || k.y1-k.y0 < size || k.count < softChanged {
		return nil
	}
	var out []movement
	if m.alike(k, pts, movement{}) {
		out = append(out, movement{})
	}
	// Moved and encoded again.
	if max(v.x, -v.x, v.y, -v.y) > 4 && m.tone(pts) >= softTone && m.alike(k, pts, v) {
		out = append(out, v)
	}
	return out
}

// alike tells that the averages of half of the cells around some changed pixels
// are close.
func (m *motion) alike(k cluster, pts []point, v movement) bool {
	size := max(2, int(math.Round(softCell*m.o.Scale)))
	var all []float32
	for _, p := range thin(pts, 48) {
		x0 := max(k.x0, min(int(p.x)-size/2, k.x1-size))
		y0 := max(k.y0, min(int(p.y)-size/2, k.y1-size))
		var d [3]float32
		for y := y0; y < y0+size; y++ {
			for x := x0; x < x0+size; x++ {
				p, q := sample(m.comparison.a, x, m.s.ry+y, movement{}), sample(m.comparison.b, x, m.s.ty+y, v)
				for ch := range d {
					d[ch] += q[ch] - p[ch]
				}
			}
		}
		all = append(all, (max(d[0], -d[0])+max(d[1], -d[1])+max(d[2], -d[2]))/float32(3*size*size))
	}
	slices.Sort(all)
	return all[len(all)/2] <= 2*softMean
}

// samePicture returns the regions for a cluster that shows the same picture, or
// nil.
func (m *motion) samePicture(k cluster, pts []point, base movement) []located {
	photo := m.tone(pts) >= softTone
	if base != (movement{}) && !photo {
		return nil
	}
	c, moves := m.average(k, base, photo)
	bad := c.failing()
	var badges []cluster
	if slices.Contains(bad, true) {
		if !photo {
			return nil
		}
		if badges = m.badges(k, c, bad); badges == nil {
			return nil
		}
	}
	if !c.measure(bad).passes() {
		return nil
	}
	rest := k
	for _, b := range badges {
		rest.count -= b.count
		rest.sum -= b.sum
	}
	if rest.count < max(m.o.MinRegionArea, 1) {
		return nil
	}
	out := []located{{rest, nil, true}}
	if first := moves[0]; first != (movement{}) && !slices.ContainsFunc(moves, func(v movement) bool { return v != first }) {
		out[0].shift = m.moved(first, min(movedResidual, m.residual(pts, first)))
	}
	for _, b := range badges {
		pts := m.changedPoints(b, partSamples)
		v, left := m.explain(pts, m.costs(pts, partTable, b.count))
		out = append(out, located{b, m.moved(v, left), false})
	}
	return out
}

func (s softness) passes() bool {
	return s.mean <= softMean && s.ratio <= softRatio && s.pattern >= softPattern && s.bias <= softBias
}

// tone is the share of the changed pixels that differ a little from the next
// one. Flat drawings and text have equal neighbours or hard edges.
func (m *motion) tone(pts []point) float64 {
	count := func(f *flat, top int) int {
		n := 0
		for _, p := range pts {
			x, y := int(p.x), top+int(p.y)
			if x+1 < f.w {
				if d := farthest(f.at(x, y), f.at(x+1, y)); d > 0 && d <= 24 {
					n++
				}
			}
		}
		return n
	}
	return float64(min(count(m.comparison.a, m.s.ry), count(m.comparison.b, m.s.ty))) / float64(max(1, len(pts)))
}

// sample reads a colour at a half pixel position.
func sample(f *flat, x, y int, v movement) [3]float32 {
	if !v.half() {
		p := f.at(min(f.w-1, max(0, x+v.x/2)), min(f.h-1, max(0, y+v.y/2)))
		return [3]float32{float32(p & 255), float32(p >> 8 & 255), float32(p >> 16 & 255)}
	}
	x0, y0 := x+v.x>>1, y+v.y>>1
	x1, y1 := x0+v.x&1, y0+v.y&1
	x0, x1 = min(f.w-1, max(0, x0)), min(f.w-1, max(0, x1))
	y0, y1 = min(f.h-1, max(0, y0)), min(f.h-1, max(0, y1))
	p, q, r, s := f.at(x0, y0), f.at(x1, y0), f.at(x0, y1), f.at(x1, y1)
	var out [3]float32
	for c := range out {
		out[c] = float32(p>>(8*c)&255+q>>(8*c)&255+r>>(8*c)&255+s>>(8*c)&255) / 4
	}
	return out
}

// average computes the cells of a region. With follow, each tile is first
// moved by up to two pixels to where it fits best.
func (m *motion) average(k cluster, base movement, follow bool) (*cells, []movement) {
	w, h := k.x1-k.x0, k.y1-k.y0
	size := max(2, int(math.Round(softCell*m.o.Scale)))
	c := &cells{size: size, w: w / size, h: h / size}
	c.step = max(1, int(math.Ceil(math.Sqrt(float64(w*h)/softPixels))))
	c.diff = make([][3]float32, c.w*c.h)
	c.mean = make([][3]float32, c.w*c.h)
	c.fine = make([]float32, c.w*c.h)

	tile := int(tileCSS * m.o.Scale)
	tw, th := min(5, max(1, w/tile)), min(5, max(1, h/tile))
	moves := make([]movement, tw*th)
	for i := range moves {
		moves[i] = base
		if follow {
			moves[i] = m.fit(k.x0+i%tw*w/tw, k.y0+i/tw*h/th, w/tw, h/th, base)
		}
	}
	for cy := range c.h {
		for cx := range c.w {
			v := moves[min(th-1, cy*size*th/h)*tw+min(tw-1, cx*size*tw/w)]
			i := cy*c.w + cx
			n := float32(0)
			for y := k.y0 + cy*size; y < k.y0+(cy+1)*size; y += c.step {
				for x := k.x0 + cx*size; x < k.x0+(cx+1)*size; x += c.step {
					p := sample(m.comparison.a, x, m.s.ry+y, movement{})
					q := sample(m.comparison.b, x, m.s.ty+y, v)
					for ch := range p {
						d := q[ch] - p[ch]
						c.diff[i][ch] += d
						c.mean[i][ch] += p[ch]
						c.fine[i] += max(d, -d) / 3
					}
					n++
				}
			}
			for ch := range 3 {
				c.diff[i][ch] /= n
				c.mean[i][ch] /= n
			}
			c.fine[i] /= n
		}
	}
	return c, moves
}

// fit finds the movement of a tile, within two pixels of base.
func (m *motion) fit(x0, y0, w, h int, base movement) movement {
	step := max(1, int(math.Sqrt(float64(w*h)/300)))
	var here [][3]float32
	for y := y0 + step/2; y < y0+h; y += step {
		for x := x0 + step/2; x < x0+w; x += step {
			here = append(here, sample(m.comparison.a, x, m.s.ry+y, movement{}))
		}
	}
	cost := func(v movement, stop float32) float32 {
		sum := float32(0)
		i := 0
		for y := y0 + step/2; y < y0+h; y += step {
			for x := x0 + step/2; x < x0+w; x += step {
				p, q := here[i], sample(m.comparison.b, x, m.s.ty+y, v)
				i++
				for ch := range p {
					sum += max(p[ch]-q[ch], q[ch]-p[ch])
				}
			}
			if sum >= stop {
				break
			}
		}
		return sum
	}
	best := base
	least := cost(base, math.MaxFloat32) * 0.85 // moving must be clearly better
	for y := -4; y <= 4; y++ {
		for x := -4; x <= 4; x++ {
			v := movement{base.x + x, base.y + y}
			if s := cost(v, least); s < least {
				best, least = v, s
			}
		}
	}
	return best
}

// failing marks the cells of the squares whose colour is not the same.
func (c *cells) failing() []bool {
	bad := make([]bool, len(c.diff))
	for y := range c.h - 1 {
		for x := range c.w - 1 {
			i := y*c.w + x
			for ch := range 3 {
				d := (c.diff[i][ch] + c.diff[i+1][ch] + c.diff[i+c.w][ch] + c.diff[i+c.w+1][ch]) / 4
				if max(d, -d) > softLocal {
					bad[i], bad[i+1], bad[i+c.w], bad[i+c.w+1] = true, true, true, true
				}
			}
		}
	}
	return bad
}

// measure summarises the cells that are not excluded.
func (c *cells) measure(skip []bool) softness {
	var s softness
	var coarse, wide, squares, sa, sb, saa, sbb, sab, n float64
	for i, d := range c.diff {
		if skip[i] || c.fine[i] == 0 {
			continue // unchanged background would hide the rest
		}
		n++
		for ch := range 3 {
			p := float64(c.mean[i][ch])
			q := p + float64(d[ch])
			coarse += math.Abs(float64(d[ch])) / 3
			sa, sb = sa+p, sb+q
			saa, sbb, sab = saa+p*p, sbb+q*q, sab+p*q
		}
	}
	if n < 8 {
		return softness{mean: 255, ratio: 1}
	}
	s.mean = coarse / n
	v := 3 * n
	va, vb, cov := saa/v-sa/v*sa/v, sbb/v-sb/v*sb/v, sab/v-sa/v*sb/v
	if va > 1 && vb > 1 {
		s.pattern = cov / math.Sqrt(va*vb)
	}
	// Encoders err in both directions, a changed colour in one.
	big := min(8, c.w, c.h)
	for y := 0; y+big <= c.h; y += big / 2 {
		for x := 0; x+big <= c.w; x += big / 2 {
			var sum [3]float64
			k, pixels := 0.0, 0.0
			for v := y; v < y+big; v++ {
				for u := x; u < x+big; u++ {
					if i := v*c.w + u; !skip[i] {
						k++
						pixels += float64(c.fine[i])
						for ch := range 3 {
							sum[ch] += float64(c.diff[i][ch])
						}
					}
				}
			}
			if k < float64(big*big/2) {
				continue
			}
			squares += pixels / k
			for ch := range 3 {
				d := math.Abs(sum[ch] / k)
				wide += d / 3
				s.bias = max(s.bias, d)
			}
		}
	}
	s.ratio = 1
	if squares > 0 {
		s.ratio = wide / squares
	}
	return s
}

// badges groups the failing cells in boxes and returns the changed pixels of
// each one. It returns nil when they are too many or too large to be separate
// parts, and grows bad to the boxes.
func (m *motion) badges(k cluster, c *cells, bad []bool) []cluster {
	var boxes []cluster
	for i, b := range bad {
		if b {
			x, y := i%c.w, i/c.w
			boxes = append(boxes, cluster{x0: x - 1, y0: y - 1, x1: x + 2, y1: y + 2})
		}
	}
	if len(boxes) > int(badgeShare*float64(len(bad))) {
		return nil
	}
	// Join the boxes that touch until none does.
	for changed := true; changed; {
		changed = false
		var out []cluster
		for _, b := range boxes {
			joined := false
			for i := range out {
				if o := &out[i]; b.x0 <= o.x1 && o.x0 <= b.x1 && b.y0 <= o.y1 && o.y0 <= b.y1 {
					o.merge(b)
					joined, changed = true, true
					break
				}
			}
			if !joined {
				out = append(out, b)
			}
		}
		boxes = out
	}
	area := 0
	for _, b := range boxes {
		area += (b.x1 - b.x0) * (b.y1 - b.y0)
	}
	if len(boxes) > maxBadges || area > int(badgeShare*float64(len(bad))) {
		return nil
	}
	total := 0
	out := make([]cluster, len(boxes))
	for y := k.y0; y < k.y1; y++ {
		for i, v := range m.delta[(m.s.ry+y)*m.comparison.a.w:][k.x0:k.x1] {
			if v == 0 {
				continue
			}
			total++
			cx, cy := i/c.size, (y-k.y0)/c.size
			for j, b := range boxes {
				if cx >= b.x0 && cx < b.x1 && cy >= b.y0 && cy < b.y1 {
					p := cluster{x0: k.x0 + i, y0: y, x1: k.x0 + i + 1, y1: y + 1, count: 1, sum: int(v)}
					if out[j].count == 0 {
						out[j] = p
					} else {
						out[j].merge(p)
					}
					break
				}
			}
		}
	}
	if total != k.count {
		return nil // another region is in the same box
	}
	for i, b := range boxes {
		if out[i].count < max(1, m.o.MinRegionArea) {
			return nil
		}
		for y := max(0, b.y0); y < min(c.h, b.y1); y++ {
			for x := max(0, b.x0); x < min(c.w, b.x1); x++ {
				bad[y*c.w+x] = true
			}
		}
	}
	return out
}
