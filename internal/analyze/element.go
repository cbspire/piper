package analyze

import (
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

const (
	htmlMax  = 600
	textMax  = 120
	labelMax = 40
	attrMax  = 120
)

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// elementRef describes a node for the report; nil for a negative index.
func elementRef(p *model.Page, i int) *model.ElementRef {
	if i < 0 {
		return nil
	}
	n := &p.Nodes[i]
	owner := element(p, i)
	e := &model.ElementRef{
		Node: i, Selector: n.Selector, Tag: n.Tag, Kind: n.Kind, Role: n.Role, Name: truncate(n.Name, textMax),
		Text: truncate(textOf(p, i), textMax), Rect: n.Rect,
	}
	if owner >= 0 {
		if n.Kind == model.KindText {
			e.Tag, e.Selector = p.Nodes[owner].Tag, p.Nodes[owner].Selector
		} else if e.Selector == "" {
			e.Selector = p.Nodes[owner].Selector
		}
		e.HTML = outerHTML(p, owner)
		for k := owner; k >= 0; k = p.Nodes[k].Parent {
			e.Breadcrumb = append(e.Breadcrumb, crumb(&p.Nodes[k]))
		}
		slices.Reverse(e.Breadcrumb)
	}
	return e
}

func crumb(n *model.Node) string {
	s := n.Tag
	if id := n.Attrs["id"]; id != "" {
		s += "#" + id
	}
	for _, c := range strings.Fields(n.Attrs["class"]) {
		s += "." + c
	}
	return s
}

// textOf is the visible text of a node and what it contains.
func textOf(p *model.Page, i int) string {
	if p.Nodes[i].Kind != model.KindElement {
		return p.Nodes[i].Text
	}
	var b strings.Builder
	for j := i + 1; j < len(p.Nodes) && b.Len() < 4*textMax && inside(p, i, j); j++ {
		if n := &p.Nodes[j]; n.Kind == model.KindText && n.Visible && n.Text != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strings.TrimSpace(n.Text))
		}
	}
	return b.String()
}

// inside tells whether j is below i. Nodes are in document order.
func inside(p *model.Page, i, j int) bool {
	for j > i {
		j = p.Nodes[j].Parent
	}
	return i == j
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true,
	"link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

func outerHTML(p *model.Page, i int) string {
	var b strings.Builder
	// Children are found by scanning forward: the budget bounds the scan.
	var write func(i int)
	write = func(i int) {
		n := &p.Nodes[i]
		switch n.Kind {
		case model.KindText:
			b.WriteString(html.EscapeString(n.Text))
			return
		case model.KindPseudo:
			return
		}
		b.WriteString("<" + n.Tag)
		names := make([]string, 0, len(n.Attrs))
		for k := range n.Attrs {
			names = append(names, k)
		}
		slices.SortFunc(names, func(x, y string) int {
			if d := attrRank(x) - attrRank(y); d != 0 {
				return d
			}
			return strings.Compare(x, y)
		})
		for _, k := range names {
			if v, ok := safeAttr(n, k); ok {
				fmt.Fprintf(&b, ` %s="%s"`, k, html.EscapeString(truncate(v, attrMax)))
			}
		}
		b.WriteByte('>')
		if voidTags[n.Tag] {
			return
		}
		for j := i + 1; j < len(p.Nodes) && b.Len() < htmlMax; j++ {
			if p.Nodes[j].Parent == i {
				write(j)
			} else if p.Nodes[j].Parent < i {
				break
			}
		}
		b.WriteString("</" + n.Tag + ">")
	}
	write(i)
	return truncate(b.String(), htmlMax)
}

func attrRank(name string) int {
	switch name {
	case "id":
		return 0
	case "class":
		return 1
	}
	return 2
}

var secretWords = []string{"token", "csrf", "xsrf", "nonce", "secret", "password", "passwd", "session", "apikey", "api-key", "api_key", "auth", "signature", "credential"}

func secretName(s string) bool {
	s = strings.ToLower(s)
	return s != "autocomplete" && slices.ContainsFunc(secretWords, func(w string) bool { return strings.Contains(s, w) })
}

// safeAttr drops what can hold a secret: values of password and hidden fields,
// tokens, nonces, and the query of an address.
func safeAttr(n *model.Node, name string) (string, bool) {
	v := n.Attrs[name]
	if secretName(name) {
		return "", false
	}
	switch name {
	case "value", "content":
		kind := strings.ToLower(n.Attrs["type"])
		if kind == "password" || kind == "hidden" || secretName(n.Attrs["name"]) || secretName(n.Attrs["id"]) || secretName(n.Attrs["autocomplete"]) {
			return "", false
		}
	case "srcdoc":
		return "", false
	case "href", "src", "srcset", "action", "formaction", "poster", "data", "data-src", "data-href", "data-url":
		if strings.HasPrefix(v, "data:") {
			return truncate(v, 40), true
		}
		if q := strings.IndexByte(v, '?'); q >= 0 && secretName(v[q:]) {
			return v[:q], true
		}
	}
	return v, true
}

// label names an element for a person: its text, its accessible name or, for
// lack of better, its tag and class.
func label(p *model.Page, i int) string {
	n := &p.Nodes[i]
	for _, s := range [...]string{textOf(p, i), n.Name, n.Attrs["alt"], n.Attrs["aria-label"], n.Attrs["placeholder"]} {
		if s = strings.Trim(strings.TrimSpace(s), `"`); s != "" {
			return "'" + truncate(s, labelMax) + "'"
		}
	}
	if o := element(p, i); o >= 0 {
		return shortName(&p.Nodes[o])
	}
	return "the page"
}

var landmarks = map[string]string{"header": "the header", "footer": "the footer", "nav": "the navigation", "main": "the main content", "form": "the form", "body": "the page", "html": "the page"}

// inHeading tells whether a node is in a heading below an element.
func inHeading(p *model.Page, top, i int) bool {
	for q := p.Nodes[i].Parent; q > top; q = p.Nodes[q].Parent {
		if t := p.Nodes[q].Tag; len(t) == 2 && t[0] == 'h' && t[1] >= '1' && t[1] <= '6' {
			return true
		}
	}
	return false
}

// boxLabel names something in a title by what a person sees: its text, the
// first text of a container, or the text next to an icon. Classes are the last
// resort.
func boxLabel(p *model.Page, i int) string {
	i = element(p, i)
	if i < 0 {
		return "the page"
	}
	n := &p.Nodes[i]
	if n.Tag == "body" || n.Tag == "html" {
		return "the page"
	}
	texts, images, first, heading := 0, 0, "", ""
	for j := i + 1; j < len(p.Nodes) && inside(p, i, j); j++ {
		if m := &p.Nodes[j]; m.Kind == model.KindText && m.Visible && clean(m.Text) != "" {
			t := clean(m.Text)
			texts++
			if heading == "" && inHeading(p, i, j) {
				heading = t
			}
			if first == "" && len([]rune(t)) >= 3 {
				first = t
			}
		} else if m.Kind != model.KindText && m.Visible && m.Image != "" {
			images++
		}
	}
	switch {
	case texts > 1 && landmarks[n.Tag] != "":
		return landmarks[n.Tag]
	case texts > 1 && first == "":
		return "the block " + shortName(n)
	case texts == 1 && images < 2 || texts > 1 && len([]rune(textOf(p, i))) <= labelMax:
		return "'" + truncate(textOf(p, i), labelMax) + "'"
	case heading != "":
		return "the block of '" + truncate(heading, labelMax) + "'"
	case first != "":
		return "the block of '" + truncate(first, labelMax) + "'"
	}
	for _, s := range [...]string{n.Name, n.Attrs["alt"], n.Attrs["aria-label"], n.Attrs["placeholder"]} {
		if s = strings.TrimSpace(s); s != "" {
			return "'" + truncate(s, labelMax) + "'"
		}
	}
	what := "the box"
	switch {
	case strings.HasPrefix(n.Image, "svg:") || n.Tag == "svg":
		what = "the icon"
	case n.Image != "" || n.Tag == "img":
		what = "the image"
	}
	for q, k := n.Parent, 0; q >= 0 && k < 5; q, k = p.Nodes[q].Parent, k+1 {
		if t := textOf(p, q); t != "" && len([]rune(t)) <= 2*labelMax {
			return what + " by '" + truncate(t, labelMax) + "'"
		}
		if m := &p.Nodes[q]; m.Name != "" && m.Tag != "body" && m.Tag != "html" {
			return what + " in '" + truncate(m.Name, labelMax) + "'"
		}
	}
	if len(stableClasses(n)) > 0 || n.Attrs["id"] != "" {
		return what + " " + shortName(n)
	}
	return what
}

func shortName(n *model.Node) string {
	if id := n.Attrs["id"]; id != "" {
		return n.Tag + "#" + id
	}
	if c := stableClasses(n); len(c) > 0 {
		return n.Tag + "." + c[0]
	}
	if n.Name != "" {
		return n.Tag + " '" + truncate(n.Name, labelMax) + "'"
	}
	return n.Tag
}
