package imaging

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/cbspire/piper/internal/model"
)

// Two facts help to explain a region: whether its content only moved, and
// whether both sides show the same picture compressed or resampled differently.
//
// The work is bounded. A movement is searched with a few dozen of the changed
// pixels on images reduced to one pixel per CSS pixel, and only the best
// candidates are measured on the real ones. A region that needs to be split pays
// one search for each part. The parts and the area of the pictures come out of
// budgets for the whole comparison, spent on the largest regions of each band
// first; past them Shift and Soft are left out. They count work and not time, so
// the result does not depend on the machine.

const (
	shiftX        = 16 // CSS pixels searched on each side
	shiftY        = 12
	tableSamples  = 96 // changed pixels that choose the candidates of a region
	partTable     = 32 // the same for a part
	searchSamples = 300
	countSamples  = 1500
	partSamples   = 120
	candidates    = 4
	movedResidual = 0.5  // above this a movement explains too little
	halfResidual  = 0.25 // the same for a move of a fraction of a pixel, which is easier to fit
	goodResidual  = 0.1
	exactResidual = 0.03 // everything moved: look no further
	splitGap      = 1    // CSS pixels without changes that can separate two parts
	maxParts      = 24
	splitPromise  = 0.7 // a split is tried when the best movement of each part leaves less than this

	searchBudget  = 4000    // searches in one comparison
	pictureBudget = 8 << 20 // pixels compared as pictures
)

type point struct{ x, y int32 }

// movement is a translation in half pixels.
type movement struct{ x, y int }

func (m movement) half() bool { return m.x&1 != 0 || m.y&1 != 0 }

// reduced is an image with a pixel for each block of size pixels.
func reduced(ctx context.Context, f *flat, size int) (*flat, error) {
	if size == 1 {
		return f, nil
	}
	out := &flat{w: f.w / size, h: f.h / size}
	out.stride = out.w * 4
	out.pix = make([]byte, out.stride*out.h)
	err := parallel(ctx, out.h, func(y0, y1 int) {
		sum := make([]uint32, out.w*3)
		for y := y0; y < y1; y++ {
			clear(sum)
			for i := range size {
				row := f.row(y*size+i, 0, out.w*size)
				for x := range out.w {
					for j := range size {
						p := row[(x*size+j)*4:][:3]
						sum[x*3] += uint32(p[0])
						sum[x*3+1] += uint32(p[1])
						sum[x*3+2] += uint32(p[2])
					}
				}
			}
			row, n := out.row(y, 0, out.w), uint32(size*size)
			for x := range out.w {
				row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = byte(sum[x*3]/n), byte(sum[x*3+1]/n), byte(sum[x*3+2]/n), 255
			}
		}
	})
	return out, err
}

// studies is what the bands of a comparison share.
type studies struct {
	size             int   // pixels of the images for one of the reduced ones
	a, b             *flat // reduced
	order            []movement
	zero             int // index in order of no movement
	searches, pixels int // left in the budgets
}

func (c *comparison) newStudies(ctx context.Context) (*studies, error) {
	st := &studies{size: max(1, int(math.Round(c.o.Scale))), searches: searchBudget, pixels: pictureBudget}
	for y := -shiftY; y <= shiftY; y++ {
		for x := -shiftX; x <= shiftX; x++ {
			st.order = append(st.order, movement{x, y})
		}
	}
	slices.SortStableFunc(st.order, func(p, q movement) int { return p.x*p.x + p.y*p.y - q.x*q.x - q.y*q.y })
	var err error
	if st.a, err = reduced(ctx, c.a, st.size); err != nil {
		return nil, err
	}
	st.b, err = reduced(ctx, c.b, st.size)
	return st, err
}

// motion studies the regions of one band.
type motion struct {
	*comparison
	*studies
	s     strip
	shift int // rows between the two reduced images
	rest  int // pixels that shift is short of the offset of the band
}

func (c *comparison) newMotion(s strip) *motion {
	d := s.ty - s.ry
	m := &motion{comparison: c, studies: c.studies, s: s, shift: int(math.Floor(float64(d) / float64(c.studies.size)))}
	m.rest = m.shift*m.size - d
	return m
}

// changedPoints lists about n changed pixels in the box of a cluster.
func (m *motion) changedPoints(k cluster, n int) []point {
	step := (k.count + n - 1) / n
	out := make([]point, 0, min(k.count, n)+1)
	i := 0
	for y := k.y0; y < k.y1; y++ {
		for x, v := range m.delta[(m.s.ry+y)*m.comparison.a.w:][k.x0:k.x1] {
			if v == 0 {
				continue
			}
			if i%step == 0 {
				out = append(out, point{int32(k.x0 + x), int32(y)})
			}
			i++
		}
	}
	return out
}

func thin(p []point, n int) []point {
	if len(p) <= n {
		return p
	}
	out := make([]point, 0, n)
	for i := range n {
		out = append(out, p[i*len(p)/n])
	}
	return out
}

func inside(f *flat, x, y int) bool { return x >= 0 && y >= 0 && x < f.w && y < f.h }

// table is the cost of each movement of studies.order for some points.
type table []float32

const costLimit = 160 // of the 1020 levels of colourCost

func colourCost(p, q uint32) int32 {
	d := func(s int) int32 {
		v := int32(p>>s&255) - int32(q>>s&255)
		return (v ^ v>>31) - v>>31
	}
	return min(costLimit, d(0)+2*d(8)+d(16))
}

// costs compares n of the points on the reduced images. A changed pixel is
// explained when its reference colour is found further in the target and its
// target colour comes from the reference. The costs are for weight pixels.
func (m *motion) costs(pts []point, n, weight int) table {
	type spot struct {
		x, ry, ty int
		p, q      uint32
	}
	spots := make([]spot, 0, n)
	free := true // no movement leaves the images
	for _, p := range thin(pts, n) {
		s := spot{x: int(p.x) / m.size, ry: (m.s.ry + int(p.y)) / m.size}
		s.ty = s.ry + m.shift
		if !inside(m.a, s.x, s.ry) || !inside(m.b, s.x, s.ty) {
			continue
		}
		s.p, s.q = m.a.at(s.x, s.ry), m.b.at(s.x, s.ty)
		free = free && inside(m.a, s.x-shiftX, s.ry-shiftY) && inside(m.a, s.x+shiftX, s.ry+shiftY) &&
			inside(m.b, s.x-shiftX, s.ty-shiftY) && inside(m.b, s.x+shiftX, s.ty+shiftY)
		spots = append(spots, s)
	}
	out := make(table, len(m.order))
	if len(spots) == 0 {
		return out
	}
	scale := float32(weight) / float32(len(spots))
	fa, fb := m.a, m.b
	for i, v := range m.order {
		sum := int32(0)
		for j := range spots {
			s := &spots[j]
			if free || inside(fb, s.x+v.x, s.ty+v.y) {
				sum += colourCost(s.p, fb.at(s.x+v.x, s.ty+v.y))
			} else {
				sum += costLimit
			}
			if free || inside(fa, s.x-v.x, s.ry-v.y) {
				sum += colourCost(fa.at(s.x-v.x, s.ry-v.y), s.q)
			} else {
				sum += costLimit
			}
		}
		out[i] = float32(sum) * scale
	}
	return out
}

// least is the lowest cost over the one of no movement.
func (m *motion) least(t table) (best, zero float32) { return slices.Min(t), t[m.zero] }

// near lists the movements to measure on the real images, in half pixels and
// the closest first: the best of the table and what the reduction can hide.
func (m *motion) near(t table) []movement {
	var top [candidates]int
	n := 0
	for i, c := range t {
		j := n
		for j > 0 && c < t[top[j-1]] {
			j--
		}
		if j == candidates {
			continue
		}
		n = min(n+1, candidates)
		copy(top[j+1:n], top[j:n-1])
		top[j] = i
	}
	var out []movement
	reach := m.size - 1
	for _, i := range top[:n] {
		for y := -reach; y <= reach; y++ {
			for x := -reach; x <= reach; x++ {
				v := movement{2 * (m.order[i].x*m.size + x), 2 * (m.order[i].y*m.size + m.rest + y)}
				if v != (movement{}) {
					out = append(out, v)
				}
			}
		}
	}
	slices.SortFunc(out, func(p, q movement) int {
		return cmp.Or(p.x*p.x+p.y*p.y-q.x*q.x-q.y*q.y, p.y-q.y, p.x-q.x)
	})
	return slices.Compact(out)
}

// search returns the movement of a list with the least colour distance.
func (m *motion) search(pts []point, list []movement) (best movement, ok bool) {
	const limit = maxYIQ * 0.03
	// It must do clearly better than no movement.
	least := float32(0)
	for _, p := range pts {
		least += 2 * 0.7 * min(limit, yiq(m.comparison.a.at(int(p.x), m.s.ry+int(p.y)), m.comparison.b.at(int(p.x), m.s.ty+int(p.y))))
	}
	for _, v := range list {
		dx, dy := v.x/2, v.y/2
		sum := float32(0)
		for _, p := range pts {
			x, ry, ty := int(p.x), m.s.ry+int(p.y), m.s.ty+int(p.y)
			if inside(m.comparison.b, x+dx, ty+dy) {
				sum += min(limit, yiq(m.comparison.a.at(x, ry), m.comparison.b.at(x+dx, ty+dy)))
			} else {
				sum += limit
			}
			if inside(m.comparison.a, x-dx, ry-dy) {
				sum += min(limit, yiq(m.comparison.a.at(x-dx, ry-dy), m.comparison.b.at(x, ty)))
			} else {
				sum += limit
			}
			if sum >= least {
				break
			}
		}
		if sum < least {
			least, best, ok = sum, v, true
		}
	}
	return best, ok
}

// residual is the share of the points that a movement does not explain.
func (m *motion) residual(pts []point, v movement) float64 {
	left := 0
	for _, p := range pts {
		x, ry, ty := int(p.x), m.s.ry+int(p.y), m.s.ty+int(p.y)
		var same bool
		if v.half() {
			p, q := m.comparison.a.at(x, ry), m.comparison.b.at(x, ty)
			// Glyph rasterisation overshoots, but the slack must not hide the change.
			slack := min(12, farthest(p, q)/4)
			same = between(p, m.comparison.b, x, ty, v.x, v.y, slack) && between(q, m.comparison.a, x, ry, -v.x, -v.y, slack)
		} else {
			dx, dy := v.x/2, v.y/2
			same = m.equal(x, ry, x+dx, ty+dy) && m.equal(x-dx, ry-dy, x, ty)
		}
		if !same {
			left++
		}
	}
	return float64(left) / float64(max(1, len(pts)))
}

func (m *motion) equal(ax, ay, bx, by int) bool {
	if !inside(m.comparison.a, ax, ay) || !inside(m.comparison.b, bx, by) {
		return false
	}
	d := yiq(m.comparison.a.at(ax, ay), m.comparison.b.at(bx, by))
	return d <= m.limit || m.antialiased(ax, ay, bx, by, d)
}

// farthest is the largest difference of a channel, in levels.
func farthest(p, q uint32) int {
	d := 0
	for s := 0; s < 24; s += 8 {
		u, v := int(p>>s&255), int(q>>s&255)
		d = max(d, u-v, v-u)
	}
	return d
}

// between tells that a colour can be an interpolation of the two or four pixels
// around a point given in half pixels from x, y.
func between(p uint32, f *flat, x, y, hx, hy, slack int) bool {
	x0, y0 := x+hx>>1, y+hy>>1
	x1, y1 := x0+hx&1, y0+hy&1
	if !inside(f, x0, y0) || !inside(f, x1, y1) {
		return false
	}
	q := [4]uint32{f.at(x0, y0), f.at(x1, y0), f.at(x0, y1), f.at(x1, y1)}
	for s := 0; s < 24; s += 8 {
		v := int(p >> s & 255)
		lo, hi := 255, 0
		for _, c := range q {
			lo, hi = min(lo, int(c>>s&255)), max(hi, int(c>>s&255))
		}
		if v < lo-slack || v > hi+slack {
			return false
		}
	}
	return true
}

// explain returns the best movement of some points and its residual, 1 when
// there is none.
func (m *motion) explain(pts []point, t table) (movement, float64) {
	if len(pts) < 16 {
		return movement{}, 1 // so few pixels match by chance somewhere
	}
	v, ok := m.search(thin(pts, searchSamples), m.near(t))
	if !ok {
		return v, 1
	}
	left := m.residual(pts, v)
	if left <= goodResidual {
		return v, left
	}
	best, least := v, left
	for _, d := range []movement{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
		h := movement{v.x + d.x, v.y + d.y}
		if r := m.residual(pts, h); r <= halfResidual && r < least*0.6 && r < left*0.6 {
			best, least = h, r
		}
	}
	return best, least
}

// located is a cluster with what was found about it.
type located struct {
	cluster
	shift *model.Shift
	soft  bool
}

func (m *motion) moved(v movement, left float64) *model.Shift {
	if left > movedResidual {
		return nil
	}
	return &model.Shift{X: float64(v.x) / 2 / m.o.Scale, Y: float64(v.y) / 2 / m.o.Scale, Residual: left}
}

// part is a piece of a cluster that is not cut further.
type part struct {
	cluster
	pts   []point
	table table
}

// group is one or more parts that moved together.
type group struct {
	cluster
	parts []part
	table table
	v     movement
	left  float64
}

// lines returns the parts of a cluster between its rows or columns without
// changes, or nil when there is one or another region is in the same box. The
// parts hold every pixel of the cluster.
func (m *motion) lines(k cluster, byRow bool) []cluster {
	n := k.x1 - k.x0
	if byRow {
		n = k.y1 - k.y0
	}
	lines := make([]cluster, n)
	total := 0
	for y := k.y0; y < k.y1; y++ {
		for i, v := range m.delta[(m.s.ry+y)*m.comparison.a.w:][k.x0:k.x1] {
			if v == 0 {
				continue
			}
			l := &lines[i%n]
			if byRow {
				l = &lines[y-k.y0]
			}
			if l.count == 0 {
				l.x0, l.y0, l.x1 = k.x0+i, y, k.x0+i+1
			}
			l.x0, l.x1, l.y1 = min(l.x0, k.x0+i), max(l.x1, k.x0+i+1), y+1
			l.count++
			l.sum += int(v)
			total++
		}
	}
	if total != k.count {
		return nil
	}
	for gap := max(2, int(math.Round(splitGap*m.o.Scale))); ; gap += gap/2 + 1 {
		var parts []cluster
		last := 0
		for i, l := range lines {
			if l.count == 0 {
				continue
			}
			if len(parts) > 0 && i-last <= gap {
				parts[len(parts)-1].merge(l)
			} else {
				parts = append(parts, l)
			}
			last = i
		}
		if len(parts) < 2 {
			return nil
		}
		if len(parts) <= maxParts {
			return parts
		}
	}
}

// cut joins again the neighbouring parts that moved together. It returns nil
// when no movement can explain the parts.
func (m *motion) cut(list []cluster) []group {
	parts := make([]part, len(list))
	var best, zero float32
	for i, k := range list {
		pts := m.changedPoints(k, partSamples)
		parts[i] = part{k, pts, m.costs(pts, partTable, k.count)}
		b, z := m.least(parts[i].table)
		best, zero = best+b, zero+z
	}
	if best > splitPromise*zero {
		return nil
	}
	// fits measures a movement on every part. Each of them has to agree.
	fits := func(parts []part, v movement) (left float64, all bool) {
		count := 0
		all = true
		for _, p := range parts {
			r := m.residual(p.pts, v)
			all = all && r <= halfResidual
			left += r * float64(p.count)
			count += p.count
		}
		return left / float64(count), all
	}
	var groups []group
	for _, p := range parts {
		if n := len(groups); n > 0 {
			g := &groups[n-1]
			joined := group{cluster: g.cluster, parts: append(slices.Clone(g.parts), p), v: g.v}
			joined.merge(p.cluster)
			joined.table = slices.Clone(g.table)
			for i, c := range p.table {
				joined.table[i] += c
			}
			if r := m.residual(p.pts, g.v); g.left <= halfResidual && r <= halfResidual {
				joined.left = (g.left*float64(g.count) + r*float64(p.count)) / float64(joined.count)
				*g = joined
				continue
			}
			// A small part fits many movements: the next one tells which is right.
			b, z := m.least(joined.table)
			if b <= splitPromise*z {
				var pts []point
				for _, q := range joined.parts {
					pts = append(pts, q.pts...)
				}
				if v, _ := m.explain(pts, joined.table); v != (movement{}) {
					if left, all := fits(joined.parts, v); all {
						joined.v, joined.left = v, left
						*g = joined
						continue
					}
				}
			}
			v, left := m.explain(p.pts, p.table)
			if left > movedResidual && g.left > movedResidual {
				joined.v, joined.left = v, 1
				*g = joined
				continue
			}
			groups = append(groups, group{p.cluster, []part{p}, p.table, v, left})
			continue
		}
		v, left := m.explain(p.pts, p.table)
		groups = append(groups, group{p.cluster, []part{p}, p.table, v, left})
	}
	return groups
}

// split separates the parts of a cluster that moved by different amounts, first
// by rows and then by columns or the other way round. ways holds the parts for
// both.
func (m *motion) split(k cluster, ways [2][]cluster, whole float64) []located {
	var best []group
	least := min(0.35, whole/2)
	for i, list := range ways {
		if list == nil {
			continue
		}
		var groups []group
		for _, g := range m.cut(list) {
			if g.left > goodResidual {
				if again := m.cut(m.lines(g.cluster, i == 0)); again != nil {
					groups = append(groups, again...)
					continue
				}
			}
			groups = append(groups, g)
		}
		remaining, small := 0.0, false
		for _, g := range groups {
			remaining += g.left * float64(g.count) / float64(k.count)
			small = small || g.count < m.o.MinRegionArea
		}
		if len(groups) > 1 && !small && remaining <= least {
			best, least = groups, remaining*0.95
		}
	}
	var out []located
	for _, g := range best {
		out = append(out, located{g.cluster, m.moved(g.v, g.left), false})
	}
	return out
}

// subject is a cluster while it is studied.
type subject struct {
	cluster
	members []int   // clusters inside its box
	all     cluster // with the members
	pts     []point // of all
	bases   []movement
	v       movement
	left    float64
	ways    [2][]cluster // columns and rows
	cost    int          // searches that a split can take
	found   []located
}

// describe studies the clusters of a band: each one gives one region, or more
// when its parts moved by different amounts or when a picture has a part that
// really changed.
func (c *comparison) describe(ctx context.Context, s strip, list []cluster) ([]located, error) {
	if len(list) == 0 {
		return nil, ctx.Err()
	}
	// The order decides who takes the pixels around a picture and the budgets.
	slices.SortFunc(list, func(p, q cluster) int {
		return cmp.Or(q.count-p.count, p.y0-q.y0, p.x0-q.x0, p.y1-q.y1, p.x1-q.x1)
	})
	m := c.newMotion(s)
	work := make([]subject, len(list))
	searched := min(len(list), m.searches)
	m.searches -= searched

	if err := each(ctx, len(list), 1, func(i, _ int) {
		w := &work[i]
		w.cluster, w.all, w.left = list[i], list[i], 1
		w.found = []located{{cluster: w.cluster}}
		if i >= searched {
			return
		}
		pts := m.changedPoints(w.cluster, countSamples)
		w.v, w.left = m.explain(pts, m.costs(pts, tableSamples, w.count))
		w.found[0].shift = m.moved(w.v, w.left)
		// Compression leaves loose pixels in a picture: try it with all of them.
		for j, o := range list {
			if j != i && o.x0 >= w.x0 && o.x1 <= w.x1 && o.y0 >= w.y0 && o.y1 <= w.y1 {
				w.all.merge(o)
				w.members = append(w.members, j)
			}
		}
		if w.left <= exactResidual && w.members == nil {
			return
		}
		if w.pts = pts; w.members != nil {
			w.pts = m.changedPoints(w.all, countSamples)
		}
		w.bases = m.pictureBases(w.all, w.pts, w.v)
	}); err != nil {
		return nil, err
	}

	for i := range work {
		if w := &work[i]; w.bases != nil {
			if area := len(w.bases) * min(softPixels, (w.all.x1-w.all.x0)*(w.all.y1-w.all.y0)); area <= m.pixels {
				m.pixels -= area
			} else {
				w.bases = nil
			}
		}
	}
	pictures := make([][]located, len(list))
	if err := each(ctx, len(list), 1, func(i, _ int) {
		w := &work[i]
		for _, base := range w.bases {
			if pictures[i] = m.samePicture(w.all, w.pts, base); pictures[i] != nil {
				return
			}
		}
		if w.left <= exactResidual || w.count > int(20000*m.o.Scale*m.o.Scale) {
			return
		}
		w.ways = [2][]cluster{m.lines(w.cluster, false), m.lines(w.cluster, true)}
		w.cost = 2 * (len(w.ways[0]) + len(w.ways[1]))
	}); err != nil {
		return nil, err
	}

	taken := make([]bool, len(list))
	for i := range work {
		w := &work[i]
		switch {
		case taken[i]:
			w.found, w.cost = nil, 0
		case pictures[i] != nil:
			w.found, w.cost = pictures[i], 0
			for _, j := range w.members {
				taken[j] = true
			}
		case i >= searched || w.cost > m.searches:
			w.cost = 0
		}
		m.searches -= w.cost
	}
	err := each(ctx, len(list), 1, func(i, _ int) {
		if w := &work[i]; w.cost > 0 {
			if parts := m.split(w.cluster, w.ways, w.left); parts != nil {
				w.found = parts
			}
		}
	})
	var found []located
	for i := range work {
		found = append(found, work[i].found...)
	}
	return found, err
}
