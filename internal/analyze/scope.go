package analyze

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/model"
)

var writtenStep = regexp.MustCompile(`^([a-z][a-z0-9-]*)?(#(?:[\w-]|\\.)+)?((?:\.(?:[\w-]|\\.)+)*)(?::nth-(child|of-type)\((\d+)\))?$`)

// matching lists the target elements that a selector matches. It knows the
// selectors this package writes; ok is false for any other.
func (x *classes) matching(sel string) (found []int, ok bool) {
	type step struct {
		tag, id, nth, at string
		classes          []string
		child            bool // joined to the step before with ">"
	}
	plain := func(s string) string { return strings.ReplaceAll(s, `\`, "") }
	hit := make([]bool, len(x.page.Nodes))
	for _, one := range splitSelectors(sel) {
		var steps []step
		child := false
		for _, f := range strings.Fields(one) {
			if f == ">" {
				child = true
				continue
			}
			m := writtenStep.FindStringSubmatch(f)
			if m == nil || f == "" {
				return nil, false
			}
			s := step{tag: m[1], id: plain(strings.TrimPrefix(m[2], "#")), nth: m[4], at: m[5], child: child}
			for _, c := range classParts(m[3]) {
				s.classes = append(s.classes, plain(c))
			}
			steps, child = append(steps, s), false
		}
		if len(steps) == 0 {
			return nil, false
		}
		fits := func(i int, s *step) bool {
			n := &x.page.Nodes[i]
			if n.Kind != model.KindElement || s.tag != "" && n.Tag != s.tag || s.id != "" && n.Attrs["id"] != s.id {
				return false
			}
			for _, c := range s.classes {
				if !x.has[i][c] {
					return false
				}
			}
			return s.nth == "" || strconv.Itoa(x.position(i, s.nth == "child")) == s.at
		}
		var chain func(i, k int) bool
		chain = func(i, k int) bool {
			if !fits(i, &steps[k]) {
				return false
			}
			if k == 0 {
				return true
			}
			for q := x.page.Nodes[i].Parent; q >= 0; q = x.page.Nodes[q].Parent {
				if chain(q, k-1) {
					return true
				}
				if steps[k].child {
					return false
				}
			}
			return false
		}
		last := &steps[len(steps)-1]
		var pool []int
		switch {
		case len(last.classes) > 0:
			pool = x.byClass[last.classes[0]]
		case last.tag != "":
			pool = x.byTag[last.tag]
		default:
			for i := range x.page.Nodes {
				pool = append(pool, i)
			}
		}
		for _, i := range pool {
			hit[i] = hit[i] || chain(i, len(steps)-1)
		}
	}
	for i, h := range hit {
		if h {
			found = append(found, i)
		}
	}
	return found, true
}

// classParts splits ".a.b\.c" at the points that are not escaped.
func classParts(s string) (out []string) {
	from := -1
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' && (i == 0 || s[i-1] != '\\') {
			if from >= 0 && i > from {
				out = append(out, s[from:i])
			}
			from = i + 1
		}
	}
	return out
}

// position counts an element among its siblings, from 1.
func (x *classes) position(i int, all bool) int {
	n, at := &x.page.Nodes[i], 1
	for j := i - 1; j > n.Parent; j-- {
		if o := &x.page.Nodes[j]; o.Parent == n.Parent && o.Kind == model.KindElement && (all || o.Tag == n.Tag) {
			at++
		}
	}
	return at
}

// scope checks a fix on every element that its selector matches: each one has
// the difference, or has the wanted value already, or is not seen.
func (a *analysis) scope(sel string, i *issue) *model.Scope {
	found, ok := a.sel.matching(sel)
	if !ok {
		// The selectors of the capture are unique in the page.
		if len(i.owners) == 1 && a.Tgt.Nodes[i.owners[0]].Selector == sel {
			return &model.Scope{Matches: 1, Affected: 1, Safe: true}
		}
		return &model.Scope{Note: "The elements that it matches could not be counted."}
	}
	s := &model.Scope{Matches: len(found), Safe: len(found) > 0}
	hidden, right, wrong := 0, 0, 0
	for _, m := range found {
		n := &a.Tgt.Nodes[m]
		switch {
		case slices.Contains(i.owners, m) || a.sameDifference(m, i):
			s.Affected++
		case !n.Visible && !a.seenInside(m):
			hidden++
		case !slices.ContainsFunc(i.changes, func(c change) bool { return c.fix != "" && normal(n.Style[c.prop]) != normal(c.fix) }):
			right++
		default:
			wrong++
		}
	}
	s.Safe = s.Safe && wrong == 0 && s.Affected > 0
	var notes []string
	if hidden > 0 {
		notes = append(notes, fmt.Sprintf("%d are not visible now", hidden))
	}
	if right > 0 {
		notes = append(notes, fmt.Sprintf("%d have the wanted value already", right))
	}
	if wrong > 0 {
		notes = append(notes, fmt.Sprintf("%d would change and should not", wrong))
	}
	if len(notes) > 0 {
		s.Note = "Of the other elements, " + strings.Join(notes, ", ") + "."
	}
	return s
}

// sameDifference tells whether another element has all the changes of an issue.
func (a *analysis) sameDifference(m int, i *issue) bool {
	k, ok := a.Match.TgtTo[m]
	if !ok {
		return false
	}
	r, t := a.nodes(k)
	some := false
	for _, c := range i.changes {
		if c.fix == "" {
			continue
		}
		if normal(t.Style[c.prop]) != normal(c.tgt) || normal(r.Style[c.prop]) != normal(c.ref) {
			return false
		}
		some = true
	}
	return some
}

// seenInside tells whether something in an element is visible.
func (a *analysis) seenInside(i int) bool {
	for j := i + 1; j < len(a.Tgt.Nodes) && inside(a.Tgt, i, j); j++ {
		n := &a.Tgt.Nodes[j]
		if n.Visible && n.Rect.X < a.Tgt.Width && n.Rect.X+n.Rect.W > 0 {
			return true
		}
	}
	return false
}
