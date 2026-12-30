package imaging

import (
	"context"
	"math"
	"slices"
	"sync"
)

// Profiles
//
// The cells of a signature need the same pixels in the same columns. When the
// content of a page is displaced sideways, resampled or drawn at another
// fraction of a pixel, no row matches. A profile describes a row by the strength
// of its edges in a few wide overlapping zones: it hardly changes with a small
// displacement and does not depend on the colour of the background. It is less
// specific than a cell, so it is used only when cells leave content without a
// counterpart, and it always scores less than they do.

const (
	zones        = 8
	features     = 2 * zones // edges across the row, then edges against the row above
	edgeNoise    = 6         // levels
	edgeTop      = 48
	softFloor    = 0.75 // likeness of rows of unrelated text
	softTop      = 0.9  // of the score of equal cells
	unmatched    = 0.05 // share of the content that makes profiles worth it
	windowRows   = 64   // CSS px of content that look for their place together
	windowStep   = 24
	windowSquash = 4 // CSS px summed in the first pass
	windowReach  = 1500
	windowLike   = 0.75
	windowPeaks  = 3
)

type profile struct {
	v      [][features]float32
	energy []float32
	still  []bool // like the row above: borders, flat sides
}

func profileOf(ctx context.Context, f *flat, w int) (*profile, error) {
	p := &profile{v: make([][features]float32, f.h), energy: make([]float32, f.h), still: make([]bool, f.h)}
	strength := func(a, b uint32) float32 {
		d := luma(a) - luma(b)
		if d = max(d, -d); d < edgeNoise {
			return 0
		}
		return min(d, edgeTop)
	}
	const chunk = 8
	err := parallel(ctx, f.h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			row := f.row(y, 0, w)
			above := row
			if y > 0 {
				above = f.row(y-1, 0, w)
			}
			out := &p.v[y]
			for x0 := 0; x0 < w; x0 += chunk {
				var across, down float32
				for x := x0; x < min(w, x0+chunk); x++ {
					c := px(row, x)
					if x > 0 {
						if l := px(row, x-1); l != c {
							across += strength(c, l)
						}
					}
					if u := px(above, x); u != c {
						down += strength(c, u)
					}
				}
				if across == 0 && down == 0 {
					continue
				}
				pos := (float32(x0)+chunk/2)/float32(w)*zones - 0.5
				z := int(pos+1) - 1
				t := pos - float32(z)
				l, r := max(0, z), min(zones-1, z+1)
				out[l] += across * (1 - t)
				out[r] += across * t
				out[zones+l] += down * (1 - t)
				out[zones+r] += down * t
			}
			for _, e := range out {
				p.energy[y] += e
			}
		}
	})
	if err != nil {
		return nil, err
	}
	for y := 1; y < f.h; y++ {
		p.still[y] = p.energy[y] > 0 && alikeRows(&p.v[y], &p.v[y-1]) > 0.97
	}
	return p, nil
}

// alikeRows is the shared part of two rows, 0 to 1.
func alikeRows(a, b *[features]float32) float32 {
	var low, high float32
	for i := range a {
		low += min(a[i], b[i])
		high += max(a[i], b[i])
	}
	if high == 0 {
		return 1
	}
	return low / high
}

// score rates a pair of rows on the scale of similarity.
func (p *profile) score(q *profile, i, j int) int16 {
	if p.energy[i] == 0 || q.energy[j] == 0 {
		return 0 // blank rows are left to similarity
	}
	like := (alikeRows(&p.v[i], &q.v[j]) - softFloor) / (1 - softFloor)
	if like <= 0 {
		return 0
	}
	weight := float32(weightInk)
	if p.still[i] || q.still[j] {
		weight = weightFlat
	}
	return int16(like * softTop * weight * rowScore)
}

// poor lists the reference rows with content that a path leaves without a good
// counterpart, with the offset the path gives them, and tells whether they are
// enough to look for them again.
func poor(a, b *signature, segs []segment) (rows []bool, d []int, enough bool) {
	rows, d = make([]bool, a.h), make([]int, a.h)
	content, missing, y, last := 0, 0, 0, 0
	visit := func(r int, paired bool) {
		d[r] = last
		if a.uniform[r] {
			return
		}
		content++
		if !paired || int(similarity(a, b, r, r+last)) < weightFlat*rowScore {
			missing++
			rows[r] = true
		}
	}
	for _, s := range segs {
		for ; y < s.r0; y++ {
			visit(y, false)
		}
		last = s.d
		for ; y < s.r1; y++ {
			visit(y, true)
		}
	}
	for ; y < a.h; y++ {
		visit(y, false)
	}
	return rows, d, missing > windowRows && float64(missing) > unmatched*float64(content)
}

type place struct {
	like float32
	d    int
}

// closest orders places by likeness, then by offset.
func closest(a, b place) int {
	if a.like != b.like {
		if a.like > b.like {
			return -1
		}
		return 1
	}
	return a.d - b.d
}

// places finds offsets for the rows without a counterpart. Windows of the
// reference slide over the target, first with rows summed together and then
// one by one around the best places.
func places(ctx context.Context, p, q *profile, rows []bool, d []int, scale float64) ([]int, error) {
	squash := max(1, int(math.Round(windowSquash*scale)))
	sum := func(p *profile) [][features]float32 {
		out := make([][features]float32, len(p.v)/squash)
		for i := range out {
			for _, r := range p.v[i*squash:][:squash] {
				for c, e := range r {
					out[i][c] += e
				}
			}
		}
		return out
	}
	sp, sq := sum(p), sum(q)
	const size, step = windowRows / windowSquash, windowStep / windowSquash
	reach := max(int(windowReach*scale), (len(q.v)-len(p.v))*3/2, (len(p.v)-len(q.v))*3/2) / squash
	count := max(0, (len(sp)-size)/step+1)
	found := make([][]place, count)
	// around returns the best offset near d for h rows from y0.
	around := func(y0, h, d, near int) place {
		best := place{}
		for o := d - near; o <= d+near; o++ {
			var low, high float32
			for y := y0; y < y0+h; y++ {
				if y+o < 0 || y+o >= len(q.v) {
					high += p.energy[y]
					continue
				}
				u, v := &p.v[y], &q.v[y+o]
				for c := range u {
					low += min(u[c], v[c])
					high += max(u[c], v[c])
				}
			}
			if high > 0 && low/high > best.like {
				best = place{low / high, o}
			}
		}
		return best
	}
	err := each(ctx, count, 4, func(from, to int) {
		for n := from; n < to; n++ {
			i := n * step
			wanted, energy := 0, float32(0)
			for y := i * squash; y < (i+size)*squash; y++ {
				if rows[y] {
					wanted++
				}
				energy += p.energy[y]
			}
			middle := i + d[i*squash]/squash
			j0, j1 := max(0, middle-reach), min(len(sq)-size, middle+reach)
			if wanted < size*squash/8 || energy == 0 || j1 < j0 {
				continue
			}
			curve := make([]float32, j1-j0+1)
			for j := range curve {
				var low, high float32
				for r := range size {
					u, v := &sp[i+r], &sq[j0+j+r]
					for c := range u {
						low += min(u[c], v[c])
						high += max(u[c], v[c])
					}
				}
				curve[j] = low / high
			}
			var peaks []place
			for j, v := range curve {
				if v < windowLike-0.1 || j > 0 && curve[j-1] > v || j+1 < len(curve) && curve[j+1] >= v {
					continue
				}
				peaks = append(peaks, place{v, j0 + j - i})
			}
			slices.SortFunc(peaks, closest)
			for _, k := range peaks[:min(len(peaks), windowPeaks)] {
				// The halves too: a line and the border under it can have moved
				// by different amounts.
				top, half := i*squash, size/2*squash
				for _, w := range [][2]int{{top, 2 * half}, {top, half}, {top + half, half}} {
					if best := around(w[0], w[1], k.d*squash, squash+int(nearOffset*scale)); best.like >= windowLike-0.15 {
						found[n] = append(found[n], best)
					}
				}
			}
		}
	})
	votes := map[int]float32{}
	for _, list := range found {
		for _, k := range list {
			votes[k.d] += k.like * k.like
		}
	}
	return mostVoted(votes), err
}

// mostVoted lists the offsets with the most votes.
func mostVoted(votes map[int]float32) []int {
	all := make([]place, 0, len(votes))
	for d, v := range votes {
		all = append(all, place{v, d})
	}
	slices.SortFunc(all, closest)
	var out []int
	for _, p := range all[:min(len(all), maxOffsets)] {
		out = append(out, p.d)
	}
	return out
}

// profiles computes the profiles of both images.
func profiles(ctx context.Context, a, b *flat, w int) (p, q *profile, err error) {
	var wg sync.WaitGroup
	var other error
	wg.Go(func() { q, other = profileOf(ctx, b, w) })
	p, err = profileOf(ctx, a, w)
	wg.Wait()
	if err == nil {
		err = other
	}
	return p, q, err
}
