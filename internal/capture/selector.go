package capture

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chromedp/cdproto/cdp"
)

// testAttributes exist to be found by tools, so they outlive restyling.
var testAttributes = []string{"data-testid", "data-test-id", "data-test", "data-cy", "data-qa"}

// marks is what can tell an element from the others.
type marks struct {
	id      string
	tests   []string // [name="value"]
	classes []string // those that look written by a person
	all     []string
}

func marksOf(attr func(name string) string) marks {
	m := marks{id: attr("id")}
	for _, a := range testAttributes {
		if v := attr(a); v != "" && !strings.ContainsAny(v, "\"\\\n") {
			m.tests = append(m.tests, "["+a+`="`+v+`"]`)
		}
	}
	for _, c := range strings.Fields(attr("class")) {
		if slices.Contains(m.all, c) {
			continue
		}
		m.all = append(m.all, c)
		if stable(c) {
			m.classes = append(m.classes, c)
		}
	}
	return m
}

// scope counts what the elements of one document or shadow root have in
// common, to know which selectors are unique without asking the browser.
type scope struct {
	prefix                    string // selector of the frame or host, with " >>> "
	ids, tests, classes, tags map[string]int
}

func (b *builder) scopeOf(tree int) *scope {
	if s := b.scopes[tree]; s != nil {
		return s
	}
	s := &scope{ids: map[string]int{}, tests: map[string]int{}, classes: map[string]int{}, tags: map[string]int{}}
	var walk func(n int)
	walk = func(n int) {
		for _, k := range b.raw[n].elements {
			r := &b.raw[k]
			if r.marks.id != "" {
				s.ids[strings.ToLower(r.marks.id)]++
			}
			for _, t := range r.marks.tests {
				s.tests[t]++
			}
			for _, c := range r.marks.all {
				s.classes[r.name+"."+strings.ToLower(c)]++
			}
			s.tags[r.name]++
			walk(k)
		}
	}
	walk(tree)
	if host := b.raw[tree].up; host >= 0 {
		s.prefix = b.nodeSelector(host) + " >>> "
	}
	b.scopes[tree] = s
	return s
}

// relink replaces the relations between nodes with those of the DOM, and adds
// the nodes that the flattened snapshot does not have.
func (b *builder) relink(document *cdp.Node) {
	known := make(map[int64]int, len(b.raw))
	for i := range b.raw {
		known[b.raw[i].backend] = i
		b.raw[i].elements = nil
	}
	var visit func(n *cdp.Node, up, tree int) int
	visit = func(n *cdp.Node, up, tree int) int {
		i, ok := known[int64(n.BackendNodeID)]
		if !ok {
			i = len(b.raw)
			b.raw = append(b.raw, rawNode{
				backend: int64(n.BackendNodeID), parent: up, shadow: -1, frame: -1, node: -1, name: strings.ToLower(n.NodeName),
				marks: marksOf(func(name string) string {
					for k := 0; k+1 < len(n.Attributes); k += 2 {
						if strings.EqualFold(n.Attributes[k], name) {
							return n.Attributes[k+1]
						}
					}
					return ""
				}),
			})
		}
		if tree < 0 {
			tree = i
		}
		b.raw[i].up, b.raw[i].tree = up, tree
		for _, k := range n.Children {
			if k.NodeType == 1 {
				at := visit(k, i, tree)
				b.raw[i].elements = append(b.raw[i].elements, at)
			}
		}
		for _, k := range n.ShadowRoots {
			if k.ShadowRootType != cdp.ShadowRootTypeUserAgent {
				at := visit(k, i, -1)
				b.raw[i].shadow = at
			}
		}
		if n.ContentDocument != nil {
			visit(n.ContentDocument, -1, -1)
		}
		return i
	}
	visit(document, -1, -1)
}

// selector returns a selector that matches only this element, the shortest
// kind that should survive a change of the page.
func (b *builder) selector(raw int) string {
	r := &b.raw[raw]
	m, s := r.marks, b.scopeOf(r.tree)
	tag := r.name
	if !identifier.MatchString(tag) { // such as svg:foo
		tag = "*"
	}
	if s.ids[strings.ToLower(m.id)] == 1 && stable(m.id) {
		return s.prefix + "#" + m.id
	}
	for _, t := range m.tests {
		if s.tests[t] == 1 {
			return s.prefix + t
		}
	}
	for _, c := range m.classes {
		if s.classes[r.name+"."+strings.ToLower(c)] == 1 {
			return s.prefix + tag + "." + c
		}
	}
	if s.tags[r.name] == 1 && tag != "*" {
		return s.prefix + tag
	}

	siblings := b.raw[r.up].elements
	step := ""
	for _, c := range m.classes {
		if b.unique(siblings, r.name, c) {
			step = tag + "." + c
			break
		}
	}
	if step == "" {
		nth, same := 0, 0
		for _, k := range siblings {
			if b.raw[k].name == r.name {
				same++
				if k == raw {
					nth = same
				}
			}
		}
		step = tag
		if tag == "*" {
			step = "*:nth-child(" + strconv.Itoa(slices.Index(siblings, raw)+1) + ")"
		} else if same > 1 {
			step += ":nth-of-type(" + strconv.Itoa(nth) + ")"
		}
	}
	if r.up == r.tree {
		return s.prefix + step + ":not(* *)"
	}
	return b.nodeSelector(r.up) + " > " + step
}

func (b *builder) unique(siblings []int, tag, class string) bool {
	n := 0
	for _, k := range siblings {
		if b.raw[k].name == tag && slices.ContainsFunc(b.raw[k].marks.all, func(c string) bool { return strings.EqualFold(c, class) }) {
			n++
		}
	}
	return n == 1
}

func (b *builder) nodeSelector(raw int) string {
	if k := b.raw[raw].node; k >= 0 {
		return b.nodes[k].Selector
	}
	return ""
}

var (
	identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	generated  = regexp.MustCompile(`^(css|sc|jsx|jss|emotion|svelte|chakra|radix|headlessui|mui|ember|react|ng|yui)[-_]|__[a-zA-Z0-9]*[0-9][a-zA-Z0-9]*$|[0-9]{5,}`)
	word       = regexp.MustCompile(`^([a-z]+|[A-Z]+|([A-Z]?[a-z]+)+)[0-9]{0,4}$|^[0-9]{1,4}$`)
	state      = regexp.MustCompile(`^(is|has)-|^(active|open|show|hover|focus|visible|loaded|selected|current|in|animated)$`)
)

// stable tells names a person wrote from generated ones and from states.
func stable(name string) bool {
	if name == "" || len(name) > 50 || !identifier.MatchString(name) || generated.MatchString(name) || state.MatchString(name) {
		return false
	}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }) {
		if !word.MatchString(part) && len(part) > 3 {
			return false
		}
	}
	return true
}
