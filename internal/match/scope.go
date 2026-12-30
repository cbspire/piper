package match

import (
	"math"
	"sort"

	"github.com/cbspire/piper/internal/model"
)

const (
	bucketH       = 128.0 // rows of the spatial index, in CSS pixels
	contextAround = 6     // anchors kept before and after a region, in document order
	siblingsMax   = 12    // siblings kept on each side of an element in scope
)

// scope marks the nodes that take part in the matching.
func (m *matcher) scope(s Scope) {
	refRects, tgtRects := make([]model.Rect, 0, len(s.Regions)), make([]model.Rect, 0, len(s.Regions))
	var refEdges, tgtEdges []float64
	for _, r := range s.Regions {
		if r.Reference != nil {
			refRects = append(refRects, *r.Reference)
			if r.Target == nil {
				tgtEdges = append(tgtEdges, TargetY(s.Bands, r.Reference.Y))
			}
		}
		if r.Target != nil {
			tgtRects = append(tgtRects, *r.Target)
			if r.Reference == nil {
				refEdges = append(refEdges, ReferenceY(s.Bands, r.Target.Y))
			}
		}
		m.a.hit(s.RefHits[r.ID])
		m.b.hit(s.TgtHits[r.ID])
	}
	m.a.enter(refRects, refEdges)
	m.b.enter(tgtRects, tgtEdges)
}

func (s *side) hit(nodes []int) {
	for _, i := range nodes {
		if i >= 0 && i < len(s.nodes) {
			s.seed[i] = true
		}
	}
}

// enter marks what is in the rectangles as seeds, then brings in ancestors and
// context. An edge is a row where the other side has a strip that is missing
// here: what is right above and below it can explain the strip.
func (s *side) enter(rects []model.Rect, edges []float64) {
	buckets := make(map[int][]int)
	for i := range s.nodes {
		r := s.nodes[i].Rect
		if !s.nodes[i].Visible || r.W <= 0 || r.H <= 0 {
			continue
		}
		// Tall wrappers are ancestors of what they contain: their edges are
		// enough to find those that hold nothing.
		lo, hi := int(math.Floor(r.Y/bucketH)), int(math.Floor((r.Y+r.H)/bucketH))
		for b := lo; b <= min(hi, lo+64); b++ {
			buckets[b] = append(buckets[b], i)
		}
	}
	for _, q := range rects {
		for b := int(math.Floor((q.Y - 1) / bucketH)); b <= int(math.Floor((q.Y+q.H+1)/bucketH)); b++ {
			for _, i := range buckets[b] {
				if !s.seed[i] && intersects(s.nodes[i].Rect, q, 1) {
					s.seed[i] = true
				}
			}
		}
	}
	for i, in := range s.seed {
		if in {
			s.keep(i)
		}
	}
	for _, y := range edges {
		above, below := -1, -1
		for _, i := range s.anchors {
			r := s.nodes[i].Rect
			if r.Y+r.H <= y+1 && (above < 0 || r.Y+r.H > s.nodes[above].Rect.Y+s.nodes[above].Rect.H) {
				above = i
			}
			if r.Y >= y-1 && (below < 0 || r.Y < s.nodes[below].Rect.Y) {
				below = i
			}
		}
		for _, i := range [...]int{above, below} {
			if i >= 0 {
				s.keep(i)
			}
		}
	}
	s.context()
}

func intersects(a, b model.Rect, slack float64) bool {
	return a.X < b.X+b.W+slack && b.X < a.X+a.W+slack && a.Y < b.Y+b.H+slack && b.Y < a.Y+a.H+slack
}

// keep brings a node and its ancestors in scope.
func (s *side) keep(i int) {
	for ; i >= 0 && !s.in[i]; i = s.nodes[i].Parent {
		s.in[i] = true
	}
}

// context adds the anchors around those in scope and the siblings of the
// elements in scope, each with an anchor or two that identify it.
func (s *side) context() {
	near := make([]bool, len(s.anchors))
	for k, i := range s.anchors {
		if s.in[i] {
			for j := max(0, k-contextAround); j <= min(len(s.anchors)-1, k+contextAround); j++ {
				near[j] = true
			}
		}
	}
	var extra []int
	for i := range s.nodes {
		if !s.in[i] {
			continue
		}
		first, last := -1, -1
		for k, c := range s.kids[i] {
			if s.in[c] {
				if first < 0 {
					first = k
				}
				last = k
			}
		}
		if first < 0 {
			continue
		}
		for k := max(0, first-siblingsMax); k <= min(len(s.kids[i])-1, last+siblingsMax); k++ {
			c := s.kids[i][k]
			if s.in[c] {
				continue
			}
			extra = append(extra, c)
			lo, hi := sort.SearchInts(s.anchors, c), sort.SearchInts(s.anchors, s.last[c]+1)
			if lo < hi {
				near[lo], near[hi-1] = true, true
			}
		}
	}
	for _, i := range extra {
		s.keep(i)
	}
	for k, ok := range near {
		if ok {
			s.keep(s.anchors[k])
		}
	}
}
