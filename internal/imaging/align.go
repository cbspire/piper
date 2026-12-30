package imaging

import (
	"context"
	"math"
	"math/bits"
	"slices"
	"sync"
)

// Alignment
//
// Rows are cut in cells of 64 pixels, each with a hash of its colours and a
// bitmap of the places where the colour changes (the same for a text in another
// colour). Cells that occur rarely in both images vote for vertical offsets. A
// dynamic program then assigns an offset to every reference row, maximising the
// cells that match minus a fixed cost for each change of offset. It is global,
// so a difference inside a row, noise or one shifted column cannot break a band,
// and content that is flat or repeats from row to row weighs little, so blank
// areas are not anchors. The time is linear in rows * offsets.

const (
	cellSize    = 64
	maxOffsets  = 128
	maxRepeats  = 4 // occurrences of a cell on each side that can still vote
	rowScore    = 10
	weightFlat  = 6  // coloured or repeated from the row above
	weightInk   = 20 // carries information
	switchRows  = 16 // CSS px of fully matching content needed to pay for a new band
	blockStep   = 3  // CSS px: a larger change of offset costs only blockRows, so that
	blockRows   = 6  // blocks that are all a little taller are aligned one by one
	hintRows    = 3  // the cost of an offset that the next hint has too
	moveLimit   = 600
	tailLimit   = 100
	nearOffset  = 4
	alwaysMerge = 2
)

type signature struct {
	h, cells int
	hash     []uint64 // h*cells
	edges    []uint64
	weight   []uint8
	row      []uint64 // hash of the entire row
	uniform  []bool   // the entire row has one colour
	bg       uint32   // most common flat colour
}

func mix(h, v uint64) uint64 {
	h = (h ^ v) * 0x9e3779b97f4a7c15
	return h ^ h>>29
}

// uniformHash identifies flat cells of any width.
func uniformHash(c uint32) uint64 { return mix(0x51, uint64(c)) }

// sign computes the signatures over the first w pixels; the row hash covers all.
func sign(ctx context.Context, f *flat, w int) (*signature, error) {
	n := (w + cellSize - 1) / cellSize
	s := &signature{h: f.h, cells: n, hash: make([]uint64, f.h*n), edges: make([]uint64, f.h*n),
		weight: make([]uint8, f.h*n), row: make([]uint64, f.h), uniform: make([]bool, f.h), bg: white}
	var mu sync.Mutex
	colours := map[uint32]int{}
	err := parallel(ctx, f.h, func(y0, y1 int) {
		local := map[uint32]int{}
		for y := y0; y < y1; y++ {
			row := f.row(y, 0, f.w)
			full := uint64(7)
			first := uint32(0)
			if f.w > 0 {
				first = px(row, 0)
			}
			uniform := true
			for c := 0; c*cellSize < f.w; c++ {
				x0, x1 := c*cellSize, min(f.w, (c+1)*cellSize)
				if c == n-1 {
					x1 = min(x1, w) // the rest is hashed below
				}
				h, edges := hashCell(row[x0*4 : x1*4])
				full = mix(full, h)
				uniform = uniform && edges == 0 && px(row, x0) == first
				if c == n-1 && x1 < min(f.w, (c+1)*cellSize) {
					rest, e := hashCell(row[x1*4 : min(f.w, (c+1)*cellSize)*4])
					full = mix(full, rest)
					uniform = uniform && e == 0 && px(row, x1) == first
				}
				if c < n {
					s.hash[y*n+c], s.edges[y*n+c] = h, edges
					if edges == 0 {
						local[px(row, x0)]++
					}
				}
			}
			s.row[y], s.uniform[y] = full, uniform
		}
		mu.Lock()
		for c, k := range local {
			colours[c] += k
		}
		mu.Unlock()
	})
	if err != nil {
		return nil, err
	}
	best := 0
	for c, k := range colours {
		if k > best || k == best && c > s.bg {
			best, s.bg = k, c
		}
	}
	background := uniformHash(s.bg)
	err = parallel(ctx, f.h, func(y0, y1 int) {
		for i := y0 * n; i < y1*n; i++ {
			switch {
			case s.edges[i] == 0 && s.hash[i] == background:
			case s.edges[i] == 0 || i >= n && s.hash[i] == s.hash[i-n]:
				s.weight[i] = weightFlat
			default:
				s.weight[i] = weightInk
			}
		}
	})
	return s, err
}

func hashCell(row []byte) (hash, edges uint64) {
	prev := px(row, 0)
	hash = 0x1234567
	for x := 0; x < len(row)/4; x++ {
		p := px(row, x)
		if p != prev {
			edges |= 1 << x
		}
		hash = (hash ^ uint64(p)) * 0x9e3779b97f4a7c15
		hash ^= hash >> 32
		prev = p
	}
	if edges == 0 {
		return uniformHash(prev), 0
	}
	return hash, edges
}

// textured tells that a bitmap of colour changes is specific enough to
// recognise content: photographs change at every pixel.
func textured(edges uint64) bool { return edges != 0 && bits.OnesCount64(edges) <= cellSize/2 }

// offsets returns the vertical offsets worth trying, in ascending order.
func offsets(ctx context.Context, a, b *signature) ([]int, error) {
	var mu sync.Mutex
	votes := map[int]float64{}
	type entry struct {
		key uint64
		y   int
	}
	collect := func(s *signature, c int, shape bool) []entry {
		var list []entry
		for y := range s.h {
			i := y*s.cells + c
			if s.weight[i] != weightInk {
				continue
			}
			if !shape {
				list = append(list, entry{s.hash[i], y})
			} else if textured(s.edges[i]) && bits.OnesCount64(s.edges[i]) >= 6 {
				list = append(list, entry{s.edges[i], y})
			}
		}
		slices.SortFunc(list, func(p, q entry) int {
			if p.key != q.key {
				if p.key < q.key {
					return -1
				}
				return 1
			}
			return p.y - q.y
		})
		return list
	}
	var wg sync.WaitGroup
	for c := range a.cells {
		wg.Go(func() {
			if ctx.Err() != nil {
				return
			}
			local := map[int]float64{}
			for _, shape := range []bool{false, true} {
				la, lb := collect(a, c, shape), collect(b, c, shape)
				for i, j := 0, 0; i < len(la) && j < len(lb); {
					if la[i].key != lb[j].key {
						if la[i].key < lb[j].key {
							i++
						} else {
							j++
						}
						continue
					}
					i1, j1 := i, j
					for i1 < len(la) && la[i1].key == la[i].key {
						i1++
					}
					for j1 < len(lb) && lb[j1].key == lb[j].key {
						j1++
					}
					if n, m := i1-i, j1-j; n <= maxRepeats && m <= maxRepeats {
						for _, p := range la[i:i1] {
							for _, q := range lb[j:j1] {
								local[q.y-p.y] += 1 / float64(n*m)
							}
						}
					}
					i, j = i1, j1
				}
			}
			mu.Lock()
			for d, v := range local {
				votes[d] += v
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	list := make([]int, 0, len(votes))
	for d, v := range votes {
		if v >= 3 && d != 0 && d != b.h-a.h {
			list = append(list, d)
		}
	}
	slices.SortFunc(list, func(p, q int) int {
		// Votes are sums in any order: round them to stay deterministic.
		if vp, vq := int(votes[p]*64+0.5), int(votes[q]*64+0.5); vp != vq {
			return vq - vp
		}
		return p - q
	})
	list = append(list[:min(len(list), maxOffsets)], 0)
	if b.h != a.h {
		list = append(list, b.h-a.h)
	}
	slices.Sort(list)
	return list, ctx.Err()
}

// similarity scores a pair of rows, 0 to weightInk*rowScore.
func similarity(a, b *signature, i, j int) int16 {
	n := a.cells
	ha, hb := a.hash[i*n:(i+1)*n], b.hash[j*n:(j+1)*n]
	wa, wb := a.weight[i*n:(i+1)*n], b.weight[j*n:(j+1)*n]
	sum, got, top := 0, 0, 0
	for c := range ha {
		w := int(max(wa[c], wb[c]))
		if w == 0 {
			continue
		}
		sum += w
		top = max(top, w)
		if ha[c] == hb[c] {
			got += w * rowScore
		} else if e := a.edges[i*n+c]; e == b.edges[j*n+c] && textured(e) {
			got += w * rowScore * 6 / 10
		}
	}
	if sum == 0 {
		if a.bg == b.bg {
			return rowScore
		}
		return 0
	}
	return int16(top * got / sum)
}

// segment pairs the reference rows r0 to r1 with the target rows at offset d.
type segment struct{ r0, r1, d int }

// align returns the paired segments in order. Rows out of any segment exist on
// one side only.
func align(ctx context.Context, fa, fb *flat, a, b *signature, hints []Hint, scale float64) ([]segment, error) {
	if a.h == 0 || b.h == 0 {
		return nil, ctx.Err()
	}
	if slices.Equal(a.row, b.row) {
		return []segment{{0, a.h, 0}}, ctx.Err()
	}
	off, err := offsets(ctx, a, b)
	if err != nil {
		return nil, err
	}
	hints = slices.DeleteFunc(slices.Clone(hints), func(h Hint) bool {
		return h.H <= 0 || h.RefY < 0 || h.TgtY < 0 || h.RefY >= a.h || h.TgtY >= b.h
	})
	votes := map[int]float32{}
	for _, h := range hints {
		votes[h.TgtY-h.RefY] += float32(h.H)
	}
	off = append(off, mostVoted(votes)...)
	slices.Sort(off)
	off = slices.Compact(off)
	segs, err := bestPath(ctx, a, b, off, hints, scale, nil)
	if err != nil {
		return nil, err
	}
	if rows, d, enough := poor(a, b, segs); enough {
		p, q, err := profiles(ctx, fa, fb, min(fa.w, fb.w))
		if err != nil {
			return nil, err
		}
		more, err := places(ctx, p, q, rows, d, scale)
		if err != nil {
			return nil, err
		}
		off = append(off, more...)
		slices.Sort(off)
		off = slices.Compact(off)
		segs, err = bestPath(ctx, a, b, off, hints, scale, func(i, j int) int16 { return p.score(q, i, j) })
		if err != nil {
			return nil, err
		}
	}
	slide(a, b, segs)
	segs = mergeMoved(a, b, segs, scale)
	slide(a, b, segs)
	return segs, nil
}

// bestPath runs the dynamic program. other, when not nil, is a second score for
// a pair of rows; the higher one counts. A band costs less when the next hint
// below its first row has its offset, and still has to earn that with its pixels.
// It costs the same wherever it starts above the hint: a hint tells that the
// offset is likely, not at which row it begins. Were it cheaper at the hint
// alone, the band would start there and miss the content just above it.
func bestPath(ctx context.Context, a, b *signature, off []int, hints []Hint, scale float64, other func(i, j int) int16) ([]segment, error) {
	const none = -1 << 30
	price := func(rows float64) int32 { return int32(rows * weightInk * rowScore * scale) }
	cost, cheap, hinted := price(switchRows), price(blockRows), price(hintRows)
	far := int(math.Round(blockStep * scale))
	starts := make([][]int, a.h) // offsets of the hints at the first row with one, from each row
	for _, h := range hints {
		starts[h.RefY] = append(starts[h.RefY], h.TgtY-h.RefY)
	}
	for i := a.h - 2; i >= 0; i-- {
		if starts[i] == nil {
			starts[i] = starts[i+1]
		}
	}
	k := len(off)
	score := make([]int16, a.h*k)
	if err := parallel(ctx, a.h, func(y0, y1 int) {
		for i := y0; i < y1; i++ {
			for c, d := range off {
				if j := i + d; j >= 0 && j < b.h {
					s := similarity(a, b, i, j)
					if other != nil {
						s = max(s, other(i, j))
					}
					score[i*k+c] = s
				}
			}
		}
	}); err != nil {
		return nil, err
	}
	type best struct {
		value int32
		state int32
	}
	back := make([]int32, a.h*k)
	byTarget := make([]best, b.h) // best path that ends at a target row
	for j := range byTarget {
		byTarget[j].value = none
	}
	// The same without the last rows: only changes of offset of far or more.
	farTarget := slices.Clone(byTarget)
	recent := make([]int32, (far+1)*k) // values of the last rows
	prev, cur := make([]int32, k), make([]int32, k)
	for c := range prev {
		prev[c] = none
	}
	end := best{none, -1}
	endOffset := 0
	for i := range a.h {
		if i%256 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if r := i - 1 - far; r >= 0 {
			for c, d := range off {
				if v := recent[r%(far+1)*k+c]; v > none && v >= farTarget[r+d].value {
					farTarget[r+d] = best{v, int32(r*k + c)}
				}
			}
		}
		inserted := best{none, -1} // best path that ends at the previous row with a smaller offset
		farInserted, f := best{none, -1}, 0
		here := starts[i]
		for c, d := range off {
			j := i + d
			stay := best{prev[c], int32((i-1)*k + c)}
			v := stay
			cur[c] = none
			for ; off[f] <= d-far; f++ {
				if prev[f] > none && prev[f] >= farInserted.value {
					farInserted = best{prev[f], int32((i-1)*k + f)}
				}
			}
			take := func(o best, cost int32) {
				// On a tie the change of offset happens as late as possible.
				if o.value > none && o.value-cost >= v.value {
					v = best{o.value - cost, o.state}
				}
			}
			if j >= 0 && j < b.h {
				near := cost
				if slices.Contains(here, d) {
					near = hinted
				}
				take(inserted, near)
				take(farInserted, min(near, cheap))
				if j > 0 {
					take(byTarget[j-1], near)
					take(farTarget[j-1], min(near, cheap))
				}
				if i == 0 || j == 0 {
					start := best{0, -1}
					if d != 0 {
						start.value = -cost
					}
					if start.value > v.value {
						v = start
					}
				}
				if v.value > none {
					cur[c] = v.value + int32(score[i*k+c])
					back[i*k+c] = v.state
					if i == a.h-1 || j == b.h-1 {
						if cur[c] > end.value || cur[c] == end.value && max(d, -d) < max(endOffset, -endOffset) {
							end, endOffset = best{cur[c], int32(i*k + c)}, d
						}
					}
				}
			}
			if stay.value > none && stay.value >= inserted.value {
				inserted = stay
			}
		}
		for c, d := range off {
			if j := i + d; cur[c] > none && cur[c] >= byTarget[j].value {
				byTarget[j] = best{cur[c], int32(i*k + c)}
			}
		}
		copy(recent[i%(far+1)*k:], cur)
		prev, cur = cur, prev
	}
	var segs []segment
	for s := end.state; s >= 0; s = back[s] {
		i, d := int(s)/k, off[int(s)%k]
		if n := len(segs); n > 0 && segs[n-1].d == d {
			segs[n-1].r0 = i
		} else {
			segs = append(segs, segment{i, i + 1, d})
		}
	}
	slices.Reverse(segs)
	return segs, nil
}

// slide moves each one-sided strip between two segments, among the positions
// that give the same pairs of rows, to the one after the largest blank gap: an
// inserted card then starts at its top and not in the middle of the previous one.
// Content of one side that faces blank space on the other goes below the strip,
// with what follows it.
func slide(a, b *signature, segs []segment) {
	for i := 1; i < len(segs); i++ {
		p, q := &segs[i-1], &segs[i]
		s, from, to := a, p.r1, q.r0
		other, at := b, p.r1+p.d // the row of the other side where the strip is
		if from == to {
			s, from, to = b, p.r1+p.d, q.r0+q.d
			other, at = a, p.r1
		}
		if from >= to {
			continue
		}
		up, down := 0, 0
		last := p.r1 + q.r1 // no limit
		for up < p.r1-p.r0-1 && s.row[from-up-1] == s.row[to-up-1] {
			up++
			if s.uniform[from-up] && !other.uniform[at-up] {
				last = -up
			}
		}
		for down < q.r1-q.r0-1 && s.row[from+down] == s.row[to+down] &&
			(!s.uniform[from+down] || other.uniform[at+down]) {
			down++
		}
		gap, bestGap, bestMove := 0, -1, 0
		for y := from - up - 1; y >= 0 && s.uniform[y]; y-- {
			gap++
		}
		for move := -up; move <= min(down, last); move++ {
			y := from + move
			value := gap
			if s.uniform[y] {
				value = 0
				gap++
			} else {
				gap = 0
			}
			if value >= bestGap {
				bestGap, bestMove = value, move
			}
		}
		p.r1 += bestMove
		q.r0 += bestMove
	}
}

// contentless tells that a strip only stretches what is around it.
func contentless(s *signature, from, to int) bool {
	if from >= to {
		return true
	}
	for y := from; y < to; y++ {
		if s.row[y] != s.row[from] {
			return false
		}
	}
	return from > 0 && s.row[from-1] == s.row[from] || to < s.h && s.row[to] == s.row[from] ||
		s.uniform[from] && s.hash[from*s.cells] == uniformHash(s.bg)
}

// mergeMoved undoes the bands that only hide an element that moved while the
// content around it did not: short bands after which the offset goes back.
func mergeMoved(a, b *signature, segs []segment, scale float64) []segment {
	px := func(css float64) int { return int(css*scale + 0.5) }
	limit := min(px(moveLimit), min(a.h, b.h)*2/5)
	// Empty segments stand for the top and the bottom of the page.
	segs = append([]segment{{0, 0, 0}}, segs...)
	segs = append(segs, segment{a.h, a.h, b.h - a.h})
	// extent is the height of the content of a segment without blank margins.
	extent := func(s segment) int {
		r0, r1 := s.r0, s.r1
		for r0 < r1 && a.uniform[r0] && b.uniform[r0+s.d] {
			r0++
		}
		for r1 > r0 && a.uniform[r1-1] && b.uniform[r1-1+s.d] {
			r1--
		}
		return r1 - r0
	}
	soft := func(p, q segment) bool {
		return max(q.d-p.d, p.d-q.d) <= px(alwaysMerge) ||
			contentless(a, p.r1, q.r0) && contentless(b, p.r1+p.d, q.r0+q.d)
	}
	for i := 0; i+2 < len(segs); i++ {
		total := 0
		for j := i + 1; j < len(segs) && soft(segs[j-1], segs[j]); j++ {
			if j > i+1 && segs[j].d == segs[i].d {
				segs[i].r1 = segs[j].r1
				segs = slices.Delete(segs, i+1, j+1)
				j = i
				total = 0
				continue
			}
			total += extent(segs[j])
			if total > limit || j+2 == len(segs) && total > px(tailLimit) {
				break
			}
		}
	}
	// The same next to a real insertion: 0, 41, 40 is one insertion of 40 and an
	// element one pixel off.
	for i := 1; i+1 < len(segs); i++ {
		p, s, q := &segs[i-1], segs[i], &segs[i+1]
		before, after := s.d-p.d, q.d-s.d
		if before*after >= 0 || extent(s) > limit {
			continue
		}
		switch {
		case max(after, -after) <= px(nearOffset) && q.r1 > q.r0:
			q.r0 = max(p.r1, p.r1+p.d-q.d)
		case max(before, -before) <= px(nearOffset) && p.r1 > p.r0:
			p.r1 = min(q.r0, q.r0+q.d-p.d)
		default:
			continue
		}
		segs = slices.Delete(segs, i, i+1)
		i--
		i = max(i, 0)
	}
	return slices.DeleteFunc(segs, func(s segment) bool { return s.r0 >= s.r1 })
}
