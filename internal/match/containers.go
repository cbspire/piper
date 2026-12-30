package match

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

const (
	sampleMax = 32 // matched anchors that vote for the counterpart of a container
	nearMax   = 24 // leftovers compared with each other in the same place
)

type candidate struct {
	r, t    int
	score   float64
	reasons []string
}

func sortCandidates(c []candidate) {
	slices.SortFunc(c, func(x, y candidate) int {
		return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.r, y.r), cmp.Compare(x.t, y.t))
	})
}

// recount fills the number of matched anchors below each node.
func (s *side) recount() []int {
	var matched []int
	clear(s.count)
	for _, i := range s.anchors {
		if s.to[i] >= 0 {
			matched = append(matched, i)
			s.count[i] = 1
		}
	}
	for i := len(s.nodes) - 1; i > 0; i-- {
		if p := s.nodes[i].Parent; p >= 0 && p < i {
			s.count[p] += s.count[i]
		}
	}
	return matched
}

// containers pairs elements whose matched content coincides. Among nested
// wrappers with the same content the one with the closest box is chosen.
func (m *matcher) containers() {
	matched := m.a.recount()
	m.b.recount()
	votes := make([]int, len(m.b.nodes))
	var touched []int
	var all []candidate
	for e := range m.a.nodes {
		if !m.a.in[e] || m.a.count[e] == 0 || m.a.to[e] >= 0 || m.a.nodes[e].Kind != model.KindElement {
			continue
		}
		lo := sort.SearchInts(matched, e)
		in := matched[lo : lo+m.a.count[e]]
		step := (len(in) + sampleMax - 1) / sampleMax
		n := 0
		touched = touched[:0]
		for i := 0; i < len(in); i += step {
			n++
			for p := m.b.nodes[m.a.to[in[i]]].Parent; p >= 0; p = m.b.nodes[p].Parent {
				if votes[p] == 0 {
					touched = append(touched, p)
				}
				votes[p]++
			}
		}
		d := m.shiftOf(in[0])
		for _, c := range touched {
			common := float64(votes[c]) / float64(n) * float64(m.a.count[e])
			votes[c] = 0
			if m.b.to[c] >= 0 || m.b.nodes[c].Kind != model.KindElement {
				continue
			}
			j := common / (float64(m.a.count[e]) + float64(m.b.count[c]) - common)
			if j < 0.5 {
				continue
			}
			// Only part of the content is matched: the amount of text tells a
			// card from the section around it.
			j *= 0.6 + 0.4*ratio(m.a.textLen[e], m.b.textLen[c])
			s, why := m.resemblance(e, c, d)
			all = append(all, candidate{e, c, 0.5*j + 0.5*s, append([]string{ReasonContent}, why...)})
		}
	}
	sortCandidates(all)
	for _, c := range all {
		if m.a.to[c.r] < 0 && m.b.to[c.t] < 0 && c.score >= 0.4 &&
			nested(m.a, m.b, c.r, c.t) && nested(m.b, m.a, c.t, c.r) {
			m.add(c.r, c.t, c.score, c.reasons...)
		}
	}
}

func ratio(a, b int) float64 {
	if a == b {
		return 1
	}
	return float64(min(a, b)) / float64(max(a, b))
}

// resemblance compares the looks of two elements: box, role, tag, paint.
func (m *matcher) resemblance(r, t int, d shift) (float64, []string) {
	a, b := &m.a.nodes[r], &m.b.nodes[t]
	var why []string
	near := closeness(a.Rect, b.Rect, d)
	if near > 0.6 {
		why = append(why, ReasonGeometry)
	}
	s := 0.5 * near
	ra, rb := roleOf(a), roleOf(b)
	switch {
	case ra == rb:
		s += 0.2
		if ra != "" {
			why = append(why, ReasonRole)
		}
	case ra == "" || rb == "":
		s += 0.08
	}
	if a.Tag == b.Tag {
		s += 0.05
	}
	if m.a.paintsBox(r) == m.b.paintsBox(t) {
		s += 0.25
	}
	return s, why
}

// nested refuses a pair that crosses another one along a chain of wrappers
// with the same content.
func nested(s, o *side, i, j int) bool {
	for p := s.nodes[i].Parent; p >= 0 && s.count[p] == s.count[i]; p = s.nodes[p].Parent {
		if s.to[p] >= 0 && !o.isAncestor(s.to[p], j) {
			return false
		}
	}
	for k := i; ; {
		next := -1
		for _, c := range s.kids[k] {
			if s.count[c] == s.count[i] {
				next = c
			}
		}
		if next < 0 {
			return true
		}
		if k = next; s.to[k] >= 0 && !o.isAncestor(j, s.to[k]) {
			return false
		}
	}
}

// leftovers pairs, inside each matched couple, what has no identity in common
// but has the same place and looks: changed texts, decorations, other images.
func (m *matcher) leftovers() {
	m.a.recount()
	m.b.recount()
	queue := slices.Clone(m.pairs)
	slices.SortFunc(queue, func(x, y Pair) int { return cmp.Compare(x.Ref, y.Ref) })
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		refs := m.a.frontier(p.Ref)
		if len(refs) == 0 {
			continue
		}
		tgts := m.b.frontier(p.Tgt)
		if len(tgts) == 0 {
			continue
		}
		slices.SortStableFunc(tgts, func(x, y int) int {
			return cmp.Compare(m.b.nodes[x].Rect.Y, m.b.nodes[y].Rect.Y)
		})
		base := m.shiftOf(p.Ref)
		var all []candidate
		for _, r := range refs {
			shifts := []shift{base, m.bandShift(r)}
			if local, ok := m.localShift(r); ok {
				shifts = append(shifts, local)
			}
			all = m.around(r, tgts, shifts, all)
		}
		sortCandidates(all)
		for _, c := range all {
			if m.a.to[c.r] >= 0 || m.b.to[c.t] >= 0 {
				continue
			}
			up := m.a.nearestMatched(c.r)
			if up < 0 || m.b.nearestMatched(c.t) != m.a.to[up] {
				continue
			}
			m.add(c.r, c.t, c.score, c.reasons...)
			queue = append(queue, m.pairs[len(m.pairs)-1])
		}
	}
}

// frontier lists the unmatched nodes in scope that hang from a matched one.
func (s *side) frontier(root int) []int {
	var out []int
	var walk func(int)
	walk = func(i int) {
		for _, k := range s.kids[i] {
			if s.to[k] >= 0 || !s.in[k] {
				continue
			}
			if s.textLen[k] > 0 || s.paints(k) {
				out = append(out, k)
			}
			walk(k)
		}
	}
	walk(root)
	return out
}

// around scores the leftovers that are near the expected position, for each
// plausible displacement.
func (m *matcher) around(r int, tgts []int, shifts []shift, out []candidate) []candidate {
	y := m.a.nodes[r].Rect.Y
	for i, d := range shifts {
		if slices.ContainsFunc(shifts[:i], func(o shift) bool { return math.Abs(o.x-d.x)+math.Abs(o.y-d.y) < 1 }) {
			continue
		}
		at := sort.Search(len(tgts), func(k int) bool { return m.b.nodes[tgts[k]].Rect.Y >= y+d.y })
		for k := max(0, at-nearMax/2); k < min(len(tgts), at+nearMax/2); k++ {
			if s, why := m.similar(r, tgts[k], d); s > 0 {
				out = append(out, candidate{r, tgts[k], s, why})
			}
		}
	}
	return out
}

// similar scores two leftovers, 0 when they are not the same thing.
func (m *matcher) similar(r, t int, d shift) (float64, []string) {
	a, b := &m.a.nodes[r], &m.b.nodes[t]
	if (a.Kind == model.KindText) != (b.Kind == model.KindText) {
		return 0, nil
	}
	if a.Kind == model.KindText {
		return m.similarText(r, t, d)
	}
	if (m.a.textLen[r] > 0) != (m.b.textLen[t] > 0) || m.a.paints(r) != m.b.paints(t) ||
		isControl(a) != isControl(b) || (m.a.image[r] != "") != (m.b.image[t] != "") {
		return 0, nil
	}
	if (m.a.count[r] > 0 || m.b.count[t] > 0) && !m.shareContent(r, t) {
		return 0, nil
	}
	s, why := m.resemblance(r, t, d)
	if m.a.textLen[r] > 0 {
		s = 0.85*s + 0.15*wordOverlap(m.a.subtreeText(r), m.b.subtreeText(t))
	}
	if s < 0.55 {
		return 0, nil
	}
	return min(0.9*s, 0.8), why
}

func (m *matcher) shareContent(r, t int) bool {
	seen := 0
	for i := r; i <= m.a.last[r] && seen < sampleMax; i++ {
		if m.a.order[i] >= 0 && m.a.to[i] >= 0 {
			seen++
			if p := m.a.to[i]; p > t && p <= m.b.last[t] {
				return true
			}
		}
	}
	return false
}

func (m *matcher) similarText(r, t int, d shift) (float64, []string) {
	a, b := &m.a.nodes[r], &m.b.nodes[t]
	words := wordOverlap(m.a.text[r], m.b.text[t])
	left := b.Rect.X - a.Rect.X - d.x
	right := left + b.Rect.W - a.Rect.W
	x := min(math.Abs(left), math.Abs(right), math.Abs(left+right)/2)
	pos := math.Exp(-(x + math.Abs(b.Rect.Y-a.Rect.Y-d.y)) / 40)
	s := 0.45*pos + 0.35*words
	why := []string{ReasonTextChanged}
	if words >= 0.5 {
		why[0] = ReasonTextSimilar
	}
	if pos > 0.6 {
		why = append(why, ReasonGeometry)
	}
	if ra, rb := m.a.contextRole(r), m.b.contextRole(t); ra == rb {
		s += 0.1
		if ra != "" {
			why = append(why, ReasonRole)
		}
	}
	x1, ok1 := cssdiff.Px(a.Style["font-size"])
	x2, ok2 := cssdiff.Px(b.Style["font-size"])
	if ok1 && ok2 && math.Abs(x1-x2) <= 0.15*x1 {
		s += 0.1
	}
	if s < 0.45 {
		return 0, nil
	}
	return s, why
}

// subtreeText is the beginning of the rendered text of an element.
func (s *side) subtreeText(i int) string {
	var b strings.Builder
	for j := i; j <= s.last[i] && b.Len() < 200; j++ {
		if s.nodes[j].Kind == model.KindText && s.text[j] != "" {
			b.WriteString(s.text[j])
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// wordOverlap is the share of words two texts have in common, 0..1.
func wordOverlap(a, b string) float64 {
	split := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	x, y := strings.FieldsFunc(a, split), strings.FieldsFunc(b, split)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	total := len(x) + len(y)
	common := 0
	for _, w := range x {
		if i := slices.Index(y, w); i >= 0 {
			common++
			y[i] = y[len(y)-1]
			y = y[:len(y)-1]
		}
	}
	return 2 * float64(common) / float64(total)
}
