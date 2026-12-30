package analyze

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// settle makes the boxes of the two pages comparable where the markup alone
// changes them: a text node that starts or ends with a space is wider than the
// same words without it, and a drawing can be split into several elements. The
// pages are copied before anything is changed.
func settle(in Input) Input {
	copied := [2]bool{}
	set := func(side int, i int, r model.Rect) {
		p := &in.Ref
		if side == 1 {
			p = &in.Tgt
		}
		if !copied[side] {
			c := **p
			c.Nodes = slices.Clone(c.Nodes)
			*p, copied[side] = &c, true
		}
		n := &(*p).Nodes[i]
		if len(n.LineRects) == 1 {
			n.LineRects = []model.Rect{r}
		}
		n.Rect = r
	}
	refKid, tgtKid := children(in.Ref), children(in.Tgt)
	m := *in.Match
	for _, p := range in.Match.Pairs {
		r, t := &in.Ref.Nodes[p.Ref], &in.Tgt.Nodes[p.Tgt]
		if !r.Visible || !t.Visible {
			continue
		}
		dw := t.Rect.W - r.Rect.W
		switch {
		case r.Kind == model.KindText && t.Kind == model.KindText:
			size, _ := cssdiff.Px(r.Style["font-size"])
			if math.Abs(dw) < 0.12*size || math.Abs(dw) > 0.5*size || len(r.LineRects) > 1 || len(t.LineRects) > 1 || clean(r.Text) != clean(t.Text) || !sameMetrics(r, t) {
				continue
			}
			side, page, kids, i := 0, in.Ref, refKid, p.Ref
			if dw > 0 {
				side, page, kids, i = 1, in.Tgt, tgtKid, p.Tgt
			}
			q, d := page.Nodes[i].Rect, math.Abs(dw)
			// The space is where the text meets something else on its line.
			up := page.Nodes[i].Parent
			at := slices.Index(kids[up], i)
			switch {
			case at > 0:
				q.X, q.W = q.X+d, q.W-d
			case at == 0 && len(kids[up]) > 1:
				q.W -= d
			case inlineBox(&page.Nodes[up]):
				// Alone in an inline element: the same around that one.
				if k := slices.Index(kids[page.Nodes[up].Parent], up); k > 0 {
					q.X, q.W = q.X+d, q.W-d
				}
			}
			set(side, i, q)
		case r.Image != "" && t.Image != "" && (math.Min(r.Rect.W, t.Rect.W) < 0.6*math.Max(r.Rect.W, t.Rect.W) || math.Min(r.Rect.H, t.Rect.H) < 0.6*math.Max(r.Rect.H, t.Rect.H)):
			side, page, only, i, whole := 1, in.Tgt, &m.OnlyTgt, p.Tgt, r.Rect
			if t.Rect.W*t.Rect.H > r.Rect.W*r.Rect.H {
				side, page, only, i, whole = 0, in.Ref, &m.OnlyRef, p.Ref, t.Rect
			}
			part := page.Nodes[i].Rect
			var pieces []int
			all := part
			for _, o := range *only {
				if n := &page.Nodes[o]; n.Image != "" && near(n.Rect, whole, part) {
					pieces = append(pieces, o)
					all = *union(&all, &n.Rect)
				}
			}
			if len(pieces) == 0 || math.Abs(all.W-whole.W) > 0.15*whole.W || math.Abs(all.H-whole.H) > 0.4*whole.H {
				continue
			}
			set(side, i, all)
			*only = slices.DeleteFunc(slices.Clone(*only), func(o int) bool { return slices.Contains(pieces, o) })
		}
	}
	in.Match = &m
	return in
}

// near tells whether a piece belongs to a drawing that has the size of whole
// and contains part.
func near(piece, whole, part model.Rect) bool {
	return math.Abs(piece.X+piece.W/2-part.X-part.W/2) <= whole.W && math.Abs(piece.Y+piece.H/2-part.Y-part.H/2) <= whole.H/2 &&
		contains(grow(whole, math.Max(4, whole.H)), piece)
}

func sameMetrics(r, t *model.Node) bool {
	for _, p := range [...]string{"font-family", "font-size", "font-weight", "font-style", "letter-spacing", "text-transform"} {
		if normal(r.Style[p]) != normal(t.Style[p]) {
			return false
		}
	}
	return true
}

// drawing tells an icon from a picture: vector, or small.
func drawing(n *model.Node) bool {
	return strings.HasPrefix(n.Image, "svg:") || n.Rect.W*n.Rect.H <= 64*64
}

func sameImage(r, t *model.Node) bool { return match.ImageKey(r.Image) == match.ImageKey(t.Image) }

var variant = regexp.MustCompile(`([-_@]\d+x\d*|[-_@]\d+w|@\d+x|[-_]scaled)+$`)

// sameName compares the names of two files without their size and format.
func (a *analysis) sameName(r, t *model.Node) bool {
	base := func(s string) string {
		s = strings.ToLower(imageLabel(s))
		return variant.ReplaceAllString(strings.TrimSuffix(s, path.Ext(s)), "")
	}
	x := base(r.Image)
	return !strings.Contains(x, " ") && len(x) >= 4 && x == base(t.Image)
}

// density is the number of device pixels in a CSS pixel.
func (a *analysis) density() float64 {
	if d := a.Ref.Viewport.DPR; d > 0 {
		return d * d
	}
	return 1
}

const iconsTitle = "Icons are drawn differently"

// pictures explains the regions on an image that nothing else accounts for.
// The same picture encoded again or scaled by a hair is one finding for the
// page; a picture with the same name whose pixels really differ is another
// matter and is kept apart, so that neither hides the other.
func (a *analysis) pictures() {
	known := map[int]bool{}
	for _, i := range a.issues {
		for _, r := range i.regions {
			known[r] = true
		}
	}
	soft := &issue{
		kind: "pictures", category: model.CategoryContent, title: "Images are encoded or scaled differently", ownerRef: -1, confidence: 0.8,
		summary: "The pictures are the same and their pixels differ slightly: the files were compressed again, or saved at another size.",
		noFix:   "CSS cannot change it; serve the same files if it matters.",
	}
	other := &issue{
		kind: "pictures", category: model.CategoryContent, title: "The same image has different colours or details", where: "at", ownerRef: -1, confidence: 0.6,
		summary: "The two pages show a picture with the same name in the same place, and its pixels differ by more than compression does.",
		noFix:   "Compare the two files: another version, a colour profile that was lost, or other processing.",
	}
	drawn := &issue{
		kind: "pictures", category: model.CategoryContent, title: iconsTitle, where: "at", ownerRef: -1, confidence: 0.6,
		summary: "The icons are in the same place with the same size, and their edges differ.",
		noFix:   "The difference is in the drawings, not in the CSS.",
	}
	for n := range a.Regions {
		g := &a.Regions[n]
		if known[n] && !g.Soft {
			continue
		}
		best, most := -1, 0.0
		for m := range a.leaves {
			l := &a.leaves[m]
			r, t := a.nodes(l.pair)
			if r.Image == "" || t.Image == "" || !slices.Contains(l.regions, n) {
				continue
			}
			if s := a.share(g, l.pair); s > most+0.01 {
				best, most = m, s
			}
		}
		if best < 0 || most < 0.5 {
			continue
		}
		k := a.leaves[best].pair
		r, t := a.nodes(k)
		to := other
		switch {
		case g.Soft || g.ChangedPixels < 50 && slices.ContainsFunc(a.leaves[best].regions, func(m int) bool { return a.Regions[m].Soft }):
			to = soft
		case drawing(r) && drawing(t):
			to = drawn
		case !sameImage(r, t) && !a.sameName(r, t):
			continue // reported as content
		}
		p := a.Match.Pairs[k]
		if at := (place{p.Ref, p.Tgt}); !slices.Contains(to.places, at) {
			to.places = append(to.places, at)
			if len(to.evidence) < 8 {
				u, v := imageLabel(r.Image), imageLabel(t.Image)
				if u == v {
					to.evidence = append(to.evidence, label(a.Tgt, p.Tgt)+": both pages use "+u)
				} else {
					to.evidence = append(to.evidence, label(a.Tgt, p.Tgt)+": "+u+" in the reference, "+v+" in the target")
				}
			}
		}
		to.regions = append(to.regions, n)
		to.pixels += g.ChangedPixels
	}
	for _, i := range [...]*issue{soft, other, drawn} {
		if len(i.regions) > 0 {
			i.evidence = append([]string{fmt.Sprintf("%d changed pixels in %d regions", i.pixels, len(i.regions))}, i.evidence...)
			slices.Sort(i.regions)
			i.regions = slices.Compact(i.regions)
			a.issues = append(a.issues, i)
		}
	}
}
