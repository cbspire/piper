package match

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

const (
	contextSteps = 24    // anchors looked at around a repeated one
	contextMax   = 4     // matched neighbours used, in each direction
	alignMax     = 40000 // cells of the largest alignment of a repeated group
)

// group is every unmatched anchor of both pages with the same identity, in
// document order. Only members in scope get a pair; the others tell whether an
// anchor is really unique.
type group struct {
	reason   string
	ref, tgt []int
}

func (s *side) anchorKey(i int) (string, string) {
	switch nd := &s.nodes[i]; {
	case s.text[i] != "":
		return "t " + s.text[i], ReasonText
	case isControl(nd):
		return "c " + controlKey(nd), ReasonControl
	default:
		return "i " + s.image[i], ReasonImage
	}
}

// link is the address the node leads to, when it is specific enough.
func (s *side) link(i int) string {
	for k := 0; i >= 0 && k < 5; k++ {
		if s.nodes[i].Tag == "a" {
			if h := hrefKey(s.nodes[i].Attrs["href"]); h != "#" {
				return h
			}
			return ""
		}
		i = s.nodes[i].Parent
	}
	return ""
}

// anchors pairs texts, images and controls with the same identity.
func (m *matcher) anchors() {
	index := make(map[string]*group)
	var groups []*group
	// Groups start from what is in scope; the rest of the page only joins them.
	for _, s := range [...]*side{m.a, m.b} {
		for _, i := range s.anchors {
			if s.in[i] {
				key, reason := s.anchorKey(i)
				if index[key] == nil {
					index[key] = &group{reason: reason}
					groups = append(groups, index[key])
				}
			}
		}
	}
	for _, i := range m.a.anchors {
		key, _ := m.a.anchorKey(i)
		if g := index[key]; g != nil {
			g.ref = append(g.ref, i)
		}
	}
	for _, i := range m.b.anchors {
		key, _ := m.b.anchorKey(i)
		if g := index[key]; g != nil {
			g.tgt = append(g.tgt, i)
		}
	}

	var repeated []*group
	for _, g := range groups {
		switch {
		case len(g.ref) == 0 || len(g.tgt) == 0:
		case len(g.ref) == 1 && len(g.tgt) == 1:
			m.addAnchor(g.ref[0], g.tgt[0], 0.9, g.reason)
		default:
			repeated = append(repeated, g)
		}
	}
	for _, g := range repeated {
		m.byLink(g)
	}
	// Small groups are the least ambiguous and give context to the others.
	slices.SortStableFunc(repeated, func(x, y *group) int {
		return cmp.Compare(len(x.ref)*len(x.tgt), len(y.ref)*len(y.tgt))
	})
	for _, g := range repeated {
		m.byContext(g)
	}
	for _, g := range repeated {
		m.byContext(g)
		m.byPlace(g)
	}
}

// addAnchor adds what agrees around the pair to its reasons and score. A
// partner found out of scope brings its ancestors in.
func (m *matcher) addAnchor(r, t int, score float64, reasons ...string) {
	if m.fit(r, t) > 0.7 {
		reasons = append(reasons, ReasonGeometry)
		score += 0.05
	}
	if a, b := m.a.contextRole(r), m.b.contextRole(t); a == b {
		if a != "" {
			reasons = append(reasons, ReasonRole)
		}
		score += 0.04
	}
	m.a.keep(r)
	m.b.keep(t)
	m.add(r, t, score, reasons...)
}

// contextRole is the role of the closest element that has one.
func (s *side) contextRole(i int) string {
	for k := 0; i >= 0 && k < 4; k++ {
		if r := roleOf(&s.nodes[i]); r != "" {
			return r
		}
		i = s.nodes[i].Parent
	}
	return ""
}

// bandShift is the displacement of the aligned screenshots at a node.
func (m *matcher) bandShift(r int) shift {
	y := m.a.nodes[r].Rect.Y
	return shift{0, TargetY(m.bands, y) - y}
}

// localShift is the displacement of the closest matched anchor around a node.
func (m *matcher) localShift(r int) (shift, bool) {
	k := sort.SearchInts(m.a.anchors, r)
	for d := 1; d <= contextSteps; d++ {
		if i := k - d; i >= 0 && m.a.to[m.a.anchors[i]] >= 0 {
			return m.shiftOf(m.a.anchors[i]), true
		}
		if i := k + d; i < len(m.a.anchors) && m.a.to[m.a.anchors[i]] >= 0 {
			return m.shiftOf(m.a.anchors[i]), true
		}
	}
	return shift{}, false
}

func (m *matcher) shiftOf(r int) shift {
	a, b := m.a.nodes[r].Rect, m.b.nodes[m.a.to[r]].Rect
	return shift{b.X - a.X, b.Y - a.Y}
}

// fit compares the boxes of two nodes once displaced like the screenshots or
// like the closest matched neighbour, whichever fits better.
func (m *matcher) fit(r, t int) float64 {
	a, b := m.a.nodes[r].Rect, m.b.nodes[t].Rect
	v := closeness(a, b, m.bandShift(r))
	if d, ok := m.localShift(r); ok {
		v = max(v, closeness(a, b, d))
	}
	return v
}

func (g *group) compact(m *matcher) {
	g.ref = slices.DeleteFunc(g.ref, func(i int) bool { return m.a.to[i] >= 0 })
	g.tgt = slices.DeleteFunc(g.tgt, func(i int) bool { return m.b.to[i] >= 0 })
}

// byLink separates repeated texts that lead to different addresses.
func (m *matcher) byLink(g *group) {
	if g.reason == ReasonControl {
		return
	}
	collect := func(s *side, list []int) map[string][]int {
		out := map[string][]int{}
		for _, i := range list {
			if l := s.link(i); l != "" {
				out[l] = append(out[l], i)
			}
		}
		return out
	}
	refs, tgts := collect(m.a, g.ref), collect(m.b, g.tgt)
	if len(refs) < 2 && len(tgts) < 2 {
		return
	}
	for _, i := range slices.Clone(g.ref) {
		l := m.a.link(i)
		if l != "" && len(refs[l]) == 1 && len(tgts[l]) == 1 && (m.a.in[i] || m.b.in[tgts[l][0]]) {
			m.addAnchor(i, tgts[l][0], 0.9, g.reason, ReasonLink)
		}
	}
	g.compact(m)
}

// within counts the members inside a subtree and returns the first.
func (s *side) within(members []int, root int) (n, first int) {
	lo := sort.SearchInts(members, root)
	hi := sort.SearchInts(members, s.last[root]+1)
	if lo == hi {
		return 0, -1
	}
	return hi - lo, members[lo]
}

// byContext pairs a repeated anchor through a matched neighbour that shares
// with it a container holding no other member of the group, such as the title
// of the same card.
func (m *matcher) byContext(g *group) {
	if len(g.ref) == 0 || len(g.tgt) == 0 {
		return
	}
	found := false
	for _, r := range g.ref {
		if !m.a.in[r] {
			continue
		}
		votes := map[int]int{}
		n := 0
		// consider returns false once the neighbours are out of the container.
		consider := func(a int) bool {
			top := m.a.lca(r, a)
			if top < 0 {
				return false
			}
			if c, _ := m.a.within(g.ref, top); c != 1 {
				return false
			}
			for p := m.a.to[a]; p >= 0; p = m.b.nodes[p].Parent {
				c, t := m.b.within(g.tgt, p)
				if c == 0 {
					continue
				}
				// The container must have a comparable amount of content.
				if c == 1 && m.b.to[t] < 0 && comparable(m.a.textLen[top], m.b.textLen[p]) {
					votes[t]++
					n++
				}
				return true
			}
			return true
		}
		k := m.a.order[r]
		for _, dir := range [...]int{-1, 1} {
			seen := 0
			for d := 1; d <= contextSteps && seen < contextMax; d++ {
				i := k + dir*d
				if i < 0 || i >= len(m.a.anchors) {
					break
				}
				if a := m.a.anchors[i]; m.a.to[a] >= 0 {
					seen++
					if !consider(a) {
						break
					}
				}
			}
		}
		for t, c := range votes {
			if 2*c > n { // a majority is unique
				m.addAnchor(r, t, 0.86, g.reason, ReasonContext)
				found = true
			}
		}
	}
	if found {
		g.compact(m)
	}
}

func comparable(a, b int) bool {
	return float64(min(a, b)+20) > 0.4*float64(max(a, b)+20)
}

// byPlace pairs what context could not separate: same rank when both pages
// have as many, otherwise by an alignment on geometry that keeps the order.
func (m *matcher) byPlace(g *group) {
	if len(g.ref) == 0 || len(g.tgt) == 0 {
		return
	}
	defer g.compact(m)
	if len(g.ref) == len(g.tgt) {
		for i, r := range g.ref {
			if t := g.tgt[i]; m.a.in[r] || m.b.in[t] {
				m.addAnchor(r, t, 0.72, g.reason, ReasonOrder)
			}
		}
		return
	}
	scoped := func(s *side, list []int) (out []int) {
		for _, i := range list {
			if s.in[i] {
				out = append(out, i)
			}
		}
		return out
	}
	refs, tgts := scoped(m.a, g.ref), scoped(m.b, g.tgt)
	n, k := len(refs), len(tgts)
	if n == 0 || k == 0 {
		return
	}
	if n*k > alignMax {
		for i := range min(n, k) {
			m.addAnchor(refs[i], tgts[i], 0.55, g.reason, ReasonOrder)
		}
		return
	}
	const (
		take = iota
		skipRef
		skipTgt
	)
	best, step := make([]float64, (n+1)*(k+1)), make([]uint8, (n+1)*(k+1))
	for i := n - 1; i >= 0; i-- {
		role := m.a.contextRole(refs[i])
		for j := k - 1; j >= 0; j-- {
			v := 0.1 + m.fit(refs[i], tgts[j]) + best[(i+1)*(k+1)+j+1]
			if role == m.b.contextRole(tgts[j]) {
				v += 0.15
			}
			at := i*(k+1) + j
			best[at], step[at] = v, take
			if w := best[(i+1)*(k+1)+j]; w > best[at] {
				best[at], step[at] = w, skipRef
			}
			if w := best[at+1]; w > best[at] {
				best[at], step[at] = w, skipTgt
			}
		}
	}
	type couple struct{ r, t int }
	var out []couple
	for i, j := 0, 0; i < n && j < k; {
		switch step[i*(k+1)+j] {
		case take:
			out = append(out, couple{refs[i], tgts[j]})
			i, j = i+1, j+1
		case skipRef:
			i++
		default:
			j++
		}
	}
	for _, c := range out {
		m.addAnchor(c.r, c.t, 0.66, g.reason, ReasonOrder)
	}
}

// fragments pairs texts that are cut differently: one string on a side, several
// nodes on the other. The smallest elements with the same whole text are paired
// and their pieces are attached by containment.
func (m *matcher) fragments() {
	type key struct {
		hash uint64
		n    int
	}
	// inner is a child element that holds the whole text of i.
	inner := func(s *side, i int) int {
		for _, c := range s.kids[i] {
			if s.nodes[c].Kind == model.KindElement && s.textLen[c] == s.textLen[i] {
				return c
			}
		}
		return -1
	}
	loose := func(s *side, i int) (out []int) {
		for j := i + 1; j <= s.last[i]; j++ {
			if s.nodes[j].Kind == model.KindText && s.text[j] != "" && s.to[j] < 0 {
				out = append(out, j)
			}
		}
		return out
	}
	index := make(map[key][]int)
	for i := range m.b.nodes {
		if m.b.nodes[i].Kind == model.KindElement && m.b.textLen[i] > 0 && m.b.to[i] < 0 && inner(m.b, i) < 0 {
			k := key{m.b.textHash[i], m.b.textLen[i]}
			index[k] = append(index[k], i)
		}
	}
	for _, r := range m.a.anchors {
		if !m.a.in[r] || m.a.nodes[r].Kind != model.KindText || m.a.to[r] >= 0 {
			continue
		}
		for e, up := m.a.nodes[r].Parent, 0; e >= 0 && up < 6 && m.a.to[e] < 0; e, up = m.a.nodes[e].Parent, up+1 {
			best, score := -1, -1.0
			for _, c := range index[key{m.a.textHash[e], m.a.textLen[e]}] {
				if m.b.to[c] < 0 {
					if v := m.fit(e, c); v > score {
						best, score = c, v
					}
				}
			}
			if best < 0 {
				continue
			}
			if parts := loose(m.b, best); len(parts) > 0 {
				for c := inner(m.a, e); c >= 0 && m.a.to[c] < 0; c = inner(m.a, e) {
					e = c
				}
				m.b.keep(best)
				m.add(e, best, 0.88, ReasonText, ReasonContent)
				m.attach(loose(m.a, e), parts)
			}
			break
		}
	}
}

// attach pairs the pieces of one text, largest overlap first.
func (m *matcher) attach(refs, tgts []int) {
	type piece struct{ r, t, n int }
	var all []piece
	for _, r := range refs {
		for _, t := range tgts {
			a, b := m.a.text[r], m.b.text[t]
			if strings.Contains(a, b) || strings.Contains(b, a) {
				all = append(all, piece{r, t, min(len(a), len(b))})
			}
		}
	}
	slices.SortStableFunc(all, func(x, y piece) int { return cmp.Compare(y.n, x.n) })
	for _, p := range all {
		if m.a.to[p.r] < 0 && m.b.to[p.t] < 0 {
			share := float64(p.n) / float64(max(len(m.a.text[p.r]), len(m.b.text[p.t])))
			m.a.keep(p.r)
			m.b.keep(p.t)
			m.add(p.r, p.t, 0.55+0.35*share, ReasonTextPart)
		}
	}
}
