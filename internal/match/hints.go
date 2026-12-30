package match

import (
	"cmp"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/cbspire/piper/internal/model"
)

// Anchor is something that both pages show once, at its height on each page.
type Anchor struct {
	RefY, TgtY float64 // top edges, in CSS pixels
	H          float64 // the smaller of the two heights
	Section    bool    // it starts a section: a heading, or the first content of one
}

const (
	anchorTextMin  = 6  // letters under which a text says little
	anchorImageMin = 40 // side of an image that is not an icon
)

// Anchors finds unique texts and images of two pages, from top to bottom, for
// the alignment of the screenshots. It needs no pixels and no earlier match.
// Pairs that would cross others are left out: what is kept is the longest
// chain that goes down on both pages.
func Anchors(ref, tgt *model.Page) []Anchor {
	if ref == nil || tgt == nil {
		return nil
	}
	type mark struct {
		node  int
		count int
	}
	collect := func(p *model.Page) map[string]mark {
		out := map[string]mark{}
		for i := range p.Nodes {
			n := &p.Nodes[i]
			if !n.Visible || n.Fixed || n.Rect.W < 1 || n.Rect.H < 1 || n.Rect.X >= p.Width || n.Rect.X+n.Rect.W <= 0 {
				continue
			}
			key := ""
			switch {
			case n.Kind == model.KindText:
				if t := normText(n.Text); utf8.RuneCountInString(t) >= anchorTextMin {
					key = "t" + t
				}
			case n.Kind == model.KindElement && n.Image != "" && n.Rect.W >= anchorImageMin && n.Rect.H >= anchorImageMin:
				if k := ImageKey(n.Image); k != "" {
					key = "i" + k
				}
			}
			if key != "" {
				m := out[key]
				out[key] = mark{i, m.count + 1}
			}
		}
		return out
	}
	a, b := collect(ref), collect(tgt)
	var all []Anchor
	for key, x := range a {
		y, ok := b[key]
		if !ok || x.count != 1 || y.count != 1 {
			continue
		}
		r, t := ref.Nodes[x.node].Rect, tgt.Nodes[y.node].Rect
		all = append(all, Anchor{RefY: r.Y, TgtY: t.Y, H: math.Min(r.H, t.H), Section: startsSection(ref, x.node) && startsSection(tgt, y.node)})
	}
	slices.SortFunc(all, func(p, q Anchor) int {
		return cmp.Or(cmp.Compare(p.RefY, q.RefY), cmp.Compare(p.TgtY, q.TgtY), cmp.Compare(p.H, q.H), compareBool(p.Section, q.Section))
	})
	return outliers(chain(all))
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// startsSection tells whether a node is in a heading, or the first content of a
// section.
func startsSection(p *model.Page, i int) bool {
	for q, n := p.Nodes[i].Parent, 0; q >= 0 && n < 6; q, n = p.Nodes[q].Parent, n+1 {
		switch p.Nodes[q].Tag {
		case "h1", "h2", "h3":
			return true
		case "section", "header", "footer", "nav", "article", "aside", "form":
			for j := q + 1; j < i; j++ {
				if n := &p.Nodes[j]; n.Visible && (n.Image != "" || n.Kind == model.KindText && n.Text != "") {
					return false
				}
			}
			return true
		}
	}
	return false
}

// chain keeps the longest subsequence that does not go up on the target.
func chain(all []Anchor) []Anchor {
	var tails []int // index of the last anchor of the best chain of each length
	before := make([]int, len(all))
	for i := range all {
		at, _ := slices.BinarySearchFunc(tails, all[i].TgtY, func(k int, y float64) int {
			if all[k].TgtY <= y {
				return -1
			}
			return 1
		})
		before[i] = -1
		if at > 0 {
			before[i] = tails[at-1]
		}
		if at == len(tails) {
			tails = append(tails, i)
		} else {
			tails[at] = i
		}
	}
	if len(tails) == 0 {
		return nil
	}
	var out []Anchor
	for i := tails[len(tails)-1]; i >= 0; i = before[i] {
		out = append(out, all[i])
	}
	slices.Reverse(out)
	return out
}

// outliers drops the anchors whose shift agrees with no neighbour while the
// neighbours on the two sides agree with each other: one thing that moved
// inside a part of the page that did not.
func outliers(in []Anchor) []Anchor {
	shift := func(i int) float64 { return in[i].TgtY - in[i].RefY }
	var out []Anchor
	for i := range in {
		if i > 0 && i < len(in)-1 && math.Abs(shift(i-1)-shift(i+1)) < 8 && math.Abs(shift(i)-shift(i-1)) > 40 && math.Abs(shift(i)-shift(i+1)) > 40 {
			continue
		}
		out = append(out, in[i])
	}
	return out
}
