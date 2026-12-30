// Package match pairs the elements of two pages that look or mean the same,
// whatever markup implements them.
//
// Only what the changed regions need is matched: the elements in the regions,
// their ancestors and a little context around them. Rendered texts, images and
// form controls are the anchors and are paired first, through indexes. The
// containers are then paired bottom-up when they hold the same anchors, and
// what is left is paired top-down by place and looks.
package match

import (
	"cmp"
	"slices"

	"github.com/cbspire/piper/internal/model"
)

// Pair is a matched couple of nodes, as indexes into Page.Nodes.
type Pair struct {
	Ref, Tgt int
	Score    float64  // 0..1
	Reasons  []string // signals that agreed, e.g. "text", "role", "geometry"
}

// Result of matching two pages. Only nodes that paint something inside a
// region are listed as unmatched.
type Result struct {
	Pairs   []Pair
	RefTo   map[int]int // reference node -> index in Pairs
	TgtTo   map[int]int // target node -> index in Pairs
	OnlyRef []int
	OnlyTgt []int
}

// Scope says where the pages look different.
type Scope struct {
	Regions []model.Region
	Bands   []model.Band
	// Region id -> node indexes found by browser hit-testing, topmost first.
	RefHits, TgtHits map[string][]int
}

// Reasons that say how a pair was made.
const (
	ReasonText        = "text"         // same rendered text
	ReasonTextPart    = "text-part"    // one is a fragment of the other's text
	ReasonTextSimilar = "text-similar" // the texts look alike
	ReasonTextChanged = "text-changed" // different text in the same place
	ReasonImage       = "image"
	ReasonControl     = "control"
	ReasonLink        = "link"    // same address
	ReasonContent     = "content" // containers with the same content
	ReasonContext     = "context" // the surroundings agree
	ReasonOrder       = "order"   // same position among identical items
	ReasonGeometry    = "geometry"
	ReasonRole        = "role"
	ReasonRoot        = "root"
)

// Within matches two captures in the given scope.
func Within(ref, tgt *model.Page, s Scope) *Result {
	if len(s.Regions) == 0 || ref == nil || tgt == nil {
		return &Result{RefTo: map[int]int{}, TgtTo: map[int]int{}}
	}
	m := &matcher{a: newSide(ref), b: newSide(tgt), bands: s.Bands}
	m.scope(s)
	m.roots()
	m.anchors()
	m.fragments()
	m.containers()
	m.leftovers()
	m.places()
	return m.result()
}

// TargetY maps a reference row on the target through the aligned bands. A row
// without counterpart maps to the place where it would be.
func TargetY(bands []model.Band, y float64) float64 {
	return mapY(bands, y, func(b model.Band) (float64, float64) { return b.ReferenceY, b.TargetY })
}

// ReferenceY is the inverse of TargetY.
func ReferenceY(bands []model.Band, y float64) float64 {
	return mapY(bands, y, func(b model.Band) (float64, float64) { return b.TargetY, b.ReferenceY })
}

func mapY(bands []model.Band, y float64, get func(model.Band) (from, to float64)) float64 {
	out := y
	for _, b := range bands {
		from, to := get(b)
		if from < 0 || to < 0 {
			continue
		}
		if y < from {
			break
		}
		out = to + min(y-from, b.H)
	}
	return out
}

type matcher struct {
	a, b  *side
	bands []model.Band
	pairs []Pair
}

func (m *matcher) add(r, t int, score float64, reasons ...string) {
	m.a.to[r], m.b.to[t] = t, r
	m.pairs = append(m.pairs, Pair{Ref: r, Tgt: t, Score: min(score, 1), Reasons: reasons})
}

// roots pairs html and body, whatever they contain.
func (m *matcher) roots() {
	for _, tag := range [...]string{"html", "body"} {
		r, t := m.a.first(tag), m.b.first(tag)
		if r >= 0 && t >= 0 {
			m.add(r, t, 1, ReasonRoot)
		}
	}
}

func (m *matcher) result() *Result {
	slices.SortFunc(m.pairs, func(x, y Pair) int { return cmp.Compare(x.Ref, y.Ref) })
	res := &Result{
		Pairs: m.pairs, RefTo: make(map[int]int, len(m.pairs)), TgtTo: make(map[int]int, len(m.pairs)),
	}
	for i, p := range m.pairs {
		res.RefTo[p.Ref], res.TgtTo[p.Tgt] = i, i
	}
	res.OnlyRef = unmatched(m.a, m.b)
	res.OnlyTgt = unmatched(m.b, m.a)
	return res
}

// unmatched lists what paints something in a region and has no counterpart.
// Fragments of a text that exists as a whole on the other side are not missing.
func unmatched(s, o *side) []int {
	var out []int
	for i := range s.nodes {
		if !s.seed[i] || s.to[i] >= 0 || !s.paints(i) {
			continue
		}
		if s.nodes[i].Kind == model.KindText || (s.textLen[i] > 0 && !s.paintsBox(i)) {
			if p := s.nearestMatched(i); p >= 0 && s.textLen[p] > 0 && s.sameText(p, o, s.to[p]) {
				continue
			}
		}
		out = append(out, i)
	}
	return out
}
