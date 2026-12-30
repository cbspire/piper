package match

import (
	"math"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

// side is one page with everything the matcher looks up, by node index.
type side struct {
	page  *model.Page
	nodes []model.Node
	kids  [][]int
	depth []int
	to    []int    // partner on the other side, -1 when unmatched
	text  []string // normalised text of text nodes and pseudo-elements
	image []string // normalised image identity
	seed  []bool   // inside a region
	in    []bool   // in scope: a seed, an ancestor or context
	box   []int8   // paints a box of its own: 0 unknown, 1 yes, -1 no

	// Hash and length of the whole rendered text below, without spaces.
	textHash, textPow []uint64
	textLen           []int

	anchors []int // nodes that are anchors, in document order
	order   []int // node -> index in anchors, -1
	count   []int // matched anchors in the subtree
	last    []int // highest index in the subtree
}

const hashBase = 1099511628211

func newSide(p *model.Page) *side {
	n := len(p.Nodes)
	s := &side{
		page: p, nodes: p.Nodes, kids: make([][]int, n), depth: make([]int, n), to: make([]int, n),
		text: make([]string, n), image: make([]string, n), seed: make([]bool, n), in: make([]bool, n), box: make([]int8, n),
		textHash: make([]uint64, n), textPow: make([]uint64, n), textLen: make([]int, n),
		order: make([]int, n), count: make([]int, n), last: make([]int, n),
	}
	for i := range s.nodes {
		nd := &s.nodes[i]
		s.to[i], s.order[i], s.textPow[i], s.last[i] = -1, -1, 1, i
		if nd.Parent >= 0 && nd.Parent < i {
			s.kids[nd.Parent] = append(s.kids[nd.Parent], i)
			s.depth[i] = s.depth[nd.Parent] + 1
		}
		if !nd.Visible {
			continue
		}
		switch nd.Kind {
		case model.KindText:
			s.text[i] = normText(nd.Text)
		default:
			if nd.Kind == model.KindPseudo {
				s.text[i] = normText(strings.Trim(nd.Text, `"`))
			}
			s.image[i] = imageKey(nd)
		}
		if s.text[i] != "" || s.image[i] != "" || isControl(nd) {
			s.order[i] = len(s.anchors)
			s.anchors = append(s.anchors, i)
		}
	}
	// Children come after their parent, so a backward pass sees them first.
	for i := n - 1; i >= 0; i-- {
		h, pw, ln := uint64(0), uint64(1), 0
		if s.nodes[i].Kind == model.KindText {
			for _, r := range s.text[i] {
				if r == ' ' {
					continue
				}
				h = h*hashBase + uint64(r) + 1
				pw *= hashBase
				ln++
			}
		}
		for _, k := range s.kids[i] {
			h = h*s.textPow[k] + s.textHash[k]
			pw *= s.textPow[k]
			ln += s.textLen[k]
			s.last[i] = max(s.last[i], s.last[k])
		}
		s.textHash[i], s.textPow[i], s.textLen[i] = h, pw, ln
	}
	return s
}

// paintsBox tells whether the element paints a background, border or shadow.
func (s *side) paintsBox(i int) bool {
	if s.box[i] == 0 {
		s.box[i] = -1
		if n := &s.nodes[i]; n.Visible && n.Kind != model.KindText && n.Rect.W > 0 && n.Rect.H > 0 && cssdiff.PaintsBox(n) {
			s.box[i] = 1
		}
	}
	return s.box[i] > 0
}

// paints tells whether the node itself puts something on the screen.
func (s *side) paints(i int) bool {
	n := &s.nodes[i]
	return n.Visible && (s.text[i] != "" || s.image[i] != "" || isControl(n) || isMedia(n.Tag) || s.paintsBox(i))
}

func (s *side) first(tag string) int {
	for i := range s.nodes {
		if s.nodes[i].Tag == tag {
			return i
		}
	}
	return -1
}

func (s *side) sameText(i int, o *side, j int) bool {
	return s.textLen[i] == o.textLen[j] && s.textHash[i] == o.textHash[j]
}

func (s *side) nearestMatched(i int) int {
	for p := s.nodes[i].Parent; p >= 0; p = s.nodes[p].Parent {
		if s.to[p] >= 0 {
			return p
		}
	}
	return -1
}

func (s *side) isAncestor(a, i int) bool {
	for i >= 0 && s.depth[i] > s.depth[a] {
		i = s.nodes[i].Parent
	}
	return i == a
}

// lca returns the lowest common ancestor, -1 when there is none.
func (s *side) lca(i, j int) int {
	for i != j {
		if i < 0 || j < 0 {
			return -1
		}
		if s.depth[i] >= s.depth[j] {
			i = s.nodes[i].Parent
		} else {
			j = s.nodes[j].Parent
		}
	}
	return i
}

func normText(t string) string {
	var b strings.Builder
	b.Grow(len(t))
	space := false
	for _, r := range t {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff', '\u00ad':
			continue
		case '’', '‘', '`':
			r = '\''
		case '“', '”':
			r = '"'
		case '–', '—', '‑':
			r = '-'
		}
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

var (
	sizeSuffix = regexp.MustCompile(`([-_.]\d{1,5}x\d{0,5}|@\dx|[-_]\dx|-scaled|[-_]\d{2,4}w|[-_](small|medium|large|thumb|thumbnail))$`)
	hashSuffix = regexp.MustCompile(`[-_.][0-9a-f]{8,}$`)
	styleURL   = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
)

// imageKey identifies an image whatever host, size or format serves it.
func imageKey(n *model.Node) string {
	src := n.Image
	if src == "" {
		if bg := n.Style["background-image"]; bg != "" && bg != "none" {
			if m := styleURL.FindStringSubmatch(bg); m != nil {
				src = m[1]
			}
		}
	}
	return ImageKey(src)
}

// ImageKey normalises an image address: no host, query, size or format.
func ImageKey(src string) string {
	if src == "" || strings.HasPrefix(src, "svg:") || strings.HasPrefix(src, "data:") {
		return src
	}
	u, err := url.Parse(src)
	if err != nil {
		return strings.ToLower(src)
	}
	// Image proxies carry the real address in a parameter.
	if inner := u.Query().Get("url"); inner != "" {
		if v, err := url.Parse(inner); err == nil && v.Path != "" {
			u = v
		}
	}
	base := strings.ToLower(path.Base(u.Path))
	for range 2 {
		if ext := path.Ext(base); len(ext) > 1 && len(ext) <= 5 && !isDigits(ext[1:]) {
			base = strings.TrimSuffix(base, ext)
		}
		for {
			next := hashSuffix.ReplaceAllString(sizeSuffix.ReplaceAllString(base, ""), "")
			if next == base || next == "" {
				break
			}
			base = next
		}
	}
	return base
}

func isDigits(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}

func isControl(n *model.Node) bool {
	switch n.Tag {
	case "input":
		return n.Attrs["type"] != "hidden"
	case "textarea", "select":
		return true
	}
	return false
}

func isMedia(tag string) bool {
	switch tag {
	case "img", "video", "canvas", "iframe", "svg", "object", "embed", "audio":
		return true
	}
	return false
}

// controlKey identifies a form field.
func controlKey(n *model.Node) string {
	if !isControl(n) {
		return ""
	}
	kind := n.Tag
	if kind == "input" {
		if kind = n.Attrs["type"]; kind == "" {
			kind = "text"
		}
	}
	for _, v := range [...]string{n.Attrs["name"], n.Name, n.Attrs["aria-label"], n.Attrs["placeholder"]} {
		if v != "" {
			return kind + " " + normText(v)
		}
	}
	return kind
}

// hrefKey is the path of a link, without host and query.
func hrefKey(h string) string {
	if h == "" {
		return ""
	}
	u, err := url.Parse(h)
	if err != nil {
		return h
	}
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return h
	}
	return strings.ToLower(strings.TrimSuffix(u.Path, "/")) + "#" + u.Fragment
}

// roleOf groups the roles that people use for the same thing.
func roleOf(n *model.Node) string {
	r := strings.ToLower(n.Role)
	switch r {
	case "", "generic", "none", "presentation", "statictext", "genericcontainer":
		r = ""
	}
	switch n.Tag {
	case "a", "button", "summary":
		return "action"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return "heading"
	case "img", "svg", "picture":
		return "image"
	case "nav":
		return "navigation"
	case "li":
		return "listitem"
	case "ul", "ol":
		return "list"
	case "header":
		return "banner"
	case "footer":
		return "contentinfo"
	}
	switch r {
	case "link", "button":
		return "action"
	case "img", "graphics-document":
		return "image"
	}
	return r
}

// expected moves a rectangle by the displacement of a matched neighbour.
type shift struct{ x, y float64 }

// closeness compares two boxes, 1 when equal, tending to 0 when far apart.
func closeness(r, t model.Rect, d shift) float64 {
	pos := math.Abs(t.X-r.X-d.x) + math.Abs(t.Y-r.Y-d.y)
	size := math.Abs(t.W-r.W) + math.Abs(t.H-r.H)
	scale := 60 + 0.25*(r.W+r.H+t.W+t.H)/2
	return math.Exp(-(0.7*pos + size) / scale)
}
