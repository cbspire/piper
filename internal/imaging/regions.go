package imaging

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/cbspire/piper/internal/model"
)

// Changed pixels belong to the same region when the space between them is at
// most this, in CSS pixels: enough for the words of a line and the lines of a
// paragraph, less than the usual gap of 16 between two cards.
const (
	gapX     = 12
	gapY     = 14
	tileSize = 4
)

// cluster is a group of changed pixels with its bounding box, relative to a
// band. floor is the least number of pixels it counts for.
type cluster struct {
	x0, y0, x1, y1 int
	count, sum     int
	floor          int
}

func (c *cluster) merge(o cluster) {
	c.x0, c.y0 = min(c.x0, o.x0), min(c.y0, o.y0)
	c.x1, c.y1 = max(c.x1, o.x1), max(c.y1, o.y1)
	c.count += o.count
	c.sum += o.sum
}

// clusters groups the changed pixels of a band in the first w columns. It
// erases from delta the groups that are too small.
func (c *comparison) clusters(ctx context.Context, s strip, w int) ([]cluster, error) {
	size := max(2, int(math.Round(tileSize*c.o.Scale)))
	dx, dy := int(math.Round(gapX*c.o.Scale)), int(math.Round(gapY*c.o.Scale))
	tw, th := (w+size-1)/size, (s.h+size-1)/size
	tiles := make([]cluster, tw*th)
	stride := c.a.w
	err := parallel(ctx, th, func(t0, t1 int) {
		for y := t0 * size; y < min(s.h, t1*size); y++ {
			row := c.delta[(s.ry+y)*stride:][:w]
			line := tiles[y/size*tw:][:tw]
			for x := 0; x < w; x++ {
				if row[x] == 0 {
					continue
				}
				t := &line[x/size]
				if t.count == 0 {
					*t = cluster{x0: x, y0: y, x1: x + 1, y1: y + 1}
				}
				t.x0, t.x1, t.y1 = min(t.x0, x), max(t.x1, x+1), y+1
				t.count++
				t.sum += int(row[x])
			}
		}
	})
	if err != nil {
		return nil, err
	}

	parent := make([]int32, len(tiles))
	for i := range parent {
		parent[i] = int32(i)
	}
	find := func(i int32) int32 {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	reachX, reachY := dx/size+1, dy/size+1
	for ty := range th {
		if ty%64 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for tx := range tw {
			i := ty*tw + tx
			t := &tiles[i]
			if t.count == 0 {
				continue
			}
			// join returns whether the tile exists and was in reach.
			join := func(nx, ny int) bool {
				if nx < 0 || nx >= tw || ny >= th {
					return false
				}
				j := ny*tw + nx
				o := &tiles[j]
				if o.count == 0 || max(o.x0-t.x1, t.x0-o.x1) > dx || o.y0-t.y1 > dy {
					return false
				}
				if p, q := find(int32(i)), find(int32(j)); p != q {
					parent[max(p, q)] = min(p, q)
				}
				return true
			}
			// Inside a dense area the three neighbours reach everything else.
			right, below := join(tx+1, ty), join(tx, ty+1)
			if left := tx > 0 && tiles[i-1].count > 0; left && right && below {
				continue
			}
			for nx := tx + 2; nx <= tx+reachX && !right; nx++ {
				right = join(nx, ty)
			}
			for ny := ty + 1; ny <= ty+reachY; ny++ {
				for nx := tx - reachX; nx <= tx+reachX; nx++ {
					join(nx, ny)
				}
			}
		}
	}

	groups := map[int32]*cluster{}
	for i := range tiles {
		if tiles[i].count == 0 {
			continue
		}
		root := find(int32(i))
		if g := groups[root]; g != nil {
			g.merge(tiles[i])
		} else {
			t := tiles[i]
			groups[root] = &t
		}
	}
	for i := range tiles {
		if t := tiles[i]; t.count > 0 && groups[find(int32(i))].count < c.o.MinRegionArea {
			for y := t.y0; y < t.y1; y++ {
				clear(c.delta[(s.ry+y)*stride+t.x0 : (s.ry+y)*stride+t.x1])
			}
		}
	}
	var out []cluster
	for _, g := range groups {
		if g.count >= c.o.MinRegionArea {
			out = append(out, *g)
		}
	}
	return out, nil
}

// placed is a region with its position in the canvas of all strips.
type placed struct {
	x, y   int
	w, h   int
	region model.Region
}

// place records a region of a strip.
func (c *comparison) place(s strip, k cluster, inRef, inTgt bool) *model.Region {
	rect := func(y int) *model.Rect {
		f := c.o.Scale
		return &model.Rect{X: float64(k.x0) / f, Y: float64(y+k.y0) / f, W: float64(k.x1-k.x0) / f, H: float64(k.y1-k.y0) / f}
	}
	r := model.Region{ChangedPixels: max(k.count, k.floor)}
	if k.count > 0 {
		r.MeanDelta = float64(k.sum) / float64(k.count) / 255
	}
	if inRef {
		r.Reference = rect(s.ry)
	}
	if inTgt {
		r.Target = rect(s.ty)
	}
	c.regions = append(c.regions, placed{k.x0, s.top + k.y0, k.x1 - k.x0, k.y1 - k.y0, r})
	return &c.regions[len(c.regions)-1].region
}

func (c *comparison) sorted() []model.Region {
	slices.SortFunc(c.regions, func(p, q placed) int {
		if p.y != q.y {
			return p.y - q.y
		}
		if p.x != q.x {
			return p.x - q.x
		}
		if p.region.ChangedPixels != q.region.ChangedPixels {
			return q.region.ChangedPixels - p.region.ChangedPixels
		}
		return p.h*p.w - q.h*q.w
	})
	out := make([]model.Region, len(c.regions))
	for i, p := range c.regions {
		out[i] = p.region
		out[i].ID = "r" + strconv.Itoa(i+1)
	}
	return out
}
