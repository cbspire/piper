package capture

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/dom"

	"github.com/cbspire/piper/internal/model"
)

// The types of cdproto lose the difference between an absent parsedOk, which
// means true, and false. These hold only what is needed.
type (
	matchedStyles struct {
		Inline     *cssStyle   `json:"inlineStyle"`
		Attributes *cssStyle   `json:"attributesStyle"`
		Matched    []ruleMatch `json:"matchedCSSRules"`
		Inherited  []struct {
			Inline  *cssStyle   `json:"inlineStyle"`
			Matched []ruleMatch `json:"matchedCSSRules"`
		} `json:"inherited"`
	}
	ruleMatch struct {
		Rule cssRule `json:"rule"`
	}
	cssRule struct {
		Sheet    cdp.StyleSheetID `json:"styleSheetId"`
		Selector struct {
			Text string `json:"text"`
		} `json:"selectorList"`
		Nesting    []string              `json:"nestingSelectors"`
		Origin     string                `json:"origin"`
		Style      cssStyle              `json:"style"`
		TreeScope  int64                 `json:"originTreeScopeNodeId"`
		Media      []*css.Media          `json:"media"`
		Containers []*css.ContainerQuery `json:"containerQueries"`
		Supports   []*css.Supports       `json:"supports"`
		Layers     []*css.Layer          `json:"layers"`
	}
	cssStyle struct {
		Properties []cssProperty    `json:"cssProperties"`
		Range      *css.SourceRange `json:"range"`
	}
	cssProperty struct {
		Name      string           `json:"name"`
		Value     string           `json:"value"`
		Important bool             `json:"important"`
		Disabled  bool             `json:"disabled"`
		ParsedOk  *bool            `json:"parsedOk"`
		Range     *css.SourceRange `json:"range"`
		Longhands []cssProperty    `json:"longhandProperties"`
	}
)

// declaration is one authored declaration in the cascade.
type declaration struct {
	name, value string
	longhands   map[string]string // physical longhand to value; "" when it depends on a variable
	important   bool
	rank        int // position in the matched list, ascending
	group       string
	kind        int
	depth       int // 0 for the node, 1 for its parent...
	order       int // in its block

	rule *cssRule // nil for style and presentation attributes
	rng  *css.SourceRange
}

const (
	kindAgent = iota
	kindAttribute
	kindAuthor
	kindInline
)

// Rules returns the declarations that apply to a node of the last Capture for
// the given longhand properties, winning ones first, including inherited ones
// and shorthands that set them.
func (s *Session) Rules(ctx context.Context, backendID int64, properties []string) ([]model.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.captured == nil {
		return nil, errors.New("Rules needs a Capture before")
	}
	k, ok := s.captured.element(backendID)
	if !ok {
		return nil, fmt.Errorf("node %d is not in the last capture", backendID)
	}
	ctx, done := s.operation(ctx)
	defer done()
	var styles matchedStyles
	if err := s.matched(ctx, s.captured.nodes[k].BackendID, &styles); err != nil {
		return nil, err
	}
	s.state.Lock()
	sheets := maps.Clone(s.sheets)
	s.state.Unlock()
	return s.captured.rules(k, &styles, sheets, properties), nil
}

// element is the index of a node, or of the element that a text is in.
func (ix *index) element(backendID int64) (int, bool) {
	k, ok := ix.byBackend[backendID]
	if ok && ix.nodes[k].Kind == model.KindText {
		k = ix.nodes[k].Parent
	}
	return k, ok && k >= 0
}

// matched reads what the browser says about the styles of a node.
func (s *Session) matched(ctx context.Context, backendID int64, out any) error {
	// Node ids are only valid after the document was requested.
	if _, err := call(ctx, s, dom.GetDocument, dom.GetDocumentParams{Depth: ref(int64(0))}); err != nil {
		return err
	}
	ids, err := call(ctx, s, dom.PushNodesByBackendIDsToFrontend, dom.PushNodesByBackendIDsToFrontendParams{
		BackendNodeIDs: []cdp.BackendNodeID{cdp.BackendNodeID(backendID)},
	})
	if err != nil || len(ids.NodeIDs) == 0 || ids.NodeIDs[0] == 0 {
		return fmt.Errorf("the node is no longer in the page: %w", errors.Join(err))
	}
	if err := s.target.Call(ctx, css.CommandGetMatchedStylesForNode, css.GetMatchedStylesForNodeParams{NodeID: ids.NodeIDs[0]}, out); err != nil {
		return fmt.Errorf("cannot read the rules: %w", err)
	}
	return nil
}

// rules explains the styles of a node.
func (ix *index) rules(k int, styles *matchedStyles, sheets map[cdp.StyleSheetID]*css.StyleSheetHeader, properties []string) []model.Rule {
	c := newCascade(styles)
	winners, all := c.explain(properties)

	var chain []string
	for n := ix.nodes[k].Parent; n >= 0; n = ix.nodes[n].Parent {
		chain = append(chain, ix.nodes[n].Selector)
	}
	out := make([]model.Rule, 0, len(all))
	for _, d := range all {
		r := describe(d, sheets)
		r.Active = winners[d]
		if strings.Contains(d.value, "var(") {
			r.Resolved = c.resolve(d.value, d.depth, 0)
		}
		if d.depth > 0 {
			r.Inherited = "ancestor"
			if d.depth <= len(chain) && chain[d.depth-1] != "" {
				r.Inherited = chain[d.depth-1]
			}
		}
		out = append(out, r)
	}
	return out
}

// describe locates a declaration.
func describe(d *declaration, sheets map[cdp.StyleSheetID]*css.StyleSheetHeader) model.Rule {
	r := model.Rule{Property: d.name, Value: d.value, Important: d.important}
	if d.rule == nil {
		r.Selector, r.Source = "element.style", "inline"
		if d.kind == kindAttribute {
			r.Selector = "element.attributes"
		}
		return r
	}
	r.Selector = nested(d.rule.Selector.Text, d.rule.Nesting)
	r.Media = conditions(d.rule)
	h := sheets[d.rule.Sheet]
	if h == nil {
		return r
	}
	r.Source = h.SourceURL
	if d.rng != nil {
		line, column := d.rng.StartLine, d.rng.StartColumn
		// A style element counts from its own start.
		if line == 0 {
			column += int64(h.StartColumn)
		}
		r.Line, r.Column = int(line+int64(h.StartLine))+1, int(column)+1
	}
	return r
}

// nested replaces the & of a nested rule with the selector around it.
func nested(selector string, around []string) string {
	for _, outer := range around {
		if strings.Contains(outer, ",") {
			outer = ":is(" + outer + ")"
		}
		if strings.Contains(selector, "&") {
			selector = strings.ReplaceAll(selector, "&", outer)
		} else {
			selector = outer + " " + selector
		}
	}
	return selector
}

// conditions joins the queries around a rule, outermost first.
func conditions(r *cssRule) string {
	var out []string
	for _, m := range slices.Backward(r.Media) {
		if t := strings.TrimSpace(m.Text); t != "" && t != "all" {
			out = append(out, t)
		}
	}
	for _, c := range slices.Backward(r.Containers) {
		out = append(out, strings.Join(strings.Fields("@container "+c.Name+" "+c.ConditionText), " "))
	}
	return strings.Join(out, " and ")
}

// cascade holds the declarations of a node and its ancestors.
type cascade struct {
	levels [][]*declaration
}

func newCascade(m *matchedStyles) *cascade {
	c := &cascade{levels: [][]*declaration{level(m.Matched, m.Attributes, m.Inline, 0)}}
	for i, in := range m.Inherited {
		c.levels = append(c.levels, level(in.Matched, nil, in.Inline, i+1))
	}
	return c
}

func level(matched []ruleMatch, attributes, inline *cssStyle, depth int) []*declaration {
	var out []*declaration
	add := func(st *cssStyle, d declaration) {
		for i, p := range st.authored() {
			e := d
			e.name, e.value = p.Name, strings.TrimSpace(p.Value)
			if !strings.HasPrefix(e.name, "--") {
				e.name = strings.ToLower(e.name)
			}
			if v, ok := cutImportant(e.value); ok {
				e.value, p.Important = v, true
			}
			e.important, e.rng, e.order, e.longhands = p.Important, p.Range, i, p.expand()
			out = append(out, &e)
		}
	}
	if attributes != nil {
		add(attributes, declaration{kind: kindAttribute, depth: depth})
	}
	for i := range matched {
		r := &matched[i].Rule
		if ownRule(r) {
			continue
		}
		d := declaration{kind: kindAuthor, rank: i, depth: depth, rule: r, group: groupOf(r)}
		if r.Origin == "user-agent" {
			d.kind = kindAgent
		}
		add(&r.Style, d)
	}
	if inline != nil {
		add(inline, declaration{kind: kindInline, depth: depth})
	}
	return out
}

func cutImportant(v string) (string, bool) {
	i := strings.LastIndexByte(v, '!')
	if i < 0 || !strings.EqualFold(strings.TrimSpace(v[i+1:]), "important") {
		return v, false
	}
	return strings.TrimSpace(v[:i]), true
}

// ownRule recognises the rules of page.js.
func ownRule(r *cssRule) bool {
	return slices.ContainsFunc(r.Supports, func(s *css.Supports) bool { return strings.Contains(s.Text, "--piper-own") })
}

// groupOf identifies the tree and layer of a rule. Among important
// declarations of different groups the order is reversed.
func groupOf(r *cssRule) string {
	var b strings.Builder
	fmt.Fprint(&b, r.TreeScope)
	for _, l := range slices.Backward(r.Layers) {
		b.WriteString("/" + l.Text)
	}
	return b.String()
}

// authored returns what is written in the source. The protocol adds the
// expanded longhands after it, without a range.
func (s *cssStyle) authored() []cssProperty {
	var out []cssProperty
	hasRange := slices.ContainsFunc(s.Properties, func(p cssProperty) bool { return p.Range != nil })
	for _, p := range s.Properties {
		if p.Disabled || p.ParsedOk != nil && !*p.ParsedOk || hasRange && p.Range == nil || p.Value == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// expand returns the physical longhands a declaration sets.
func (p *cssProperty) expand() map[string]string {
	name := strings.ToLower(p.Name)
	if strings.HasPrefix(name, "--") {
		return map[string]string{p.Name: p.Value}
	}
	own, _ := cutImportant(p.Value)
	// Some computed properties, such as white-space, are shorthands by now.
	out := map[string]string{physical(name): own}
	for _, l := range p.Longhands {
		v, _ := cutImportant(l.Value)
		out[physical(l.Name)] = v
	}
	if len(p.Longhands) > 0 {
		return out
	}
	value := ""
	if wide[strings.ToLower(own)] {
		value = own
	}
	for _, l := range shorthands[name] {
		out[physical(l)] = value
	}
	return out
}

// beats reports whether a wins over b at the same level.
func (a *declaration) beats(b *declaration) bool {
	if a.important != b.important {
		return a.important
	}
	if a.important && (a.kind == kindAgent) != (b.kind == kindAgent) {
		return a.kind == kindAgent
	}
	if a.kind != b.kind {
		return a.kind > b.kind
	}
	if a.rank != b.rank {
		if a.important && a.group != b.group {
			return a.rank < b.rank
		}
		return a.rank > b.rank
	}
	return a.order > b.order
}

// at returns the declarations of a level that set a property, best first.
func (c *cascade) at(depth int, property string) []*declaration {
	var out []*declaration
	for _, d := range c.levels[depth] {
		if _, ok := d.longhands[property]; ok {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b *declaration) int {
		if a == b {
			return 0
		}
		if a.beats(b) {
			return -1
		}
		return 1
	})
	return out
}

var wide = map[string]bool{"inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true}

// explain finds the declarations that concern the properties, the winning
// ones first. Those of the browser itself take part and are left out.
func (c *cascade) explain(properties []string) (map[*declaration]bool, []*declaration) {
	winners := map[*declaration]bool{}
	var first, rest []*declaration
	add := func(list *[]*declaration, d *declaration) {
		if d.kind != kindAgent && !slices.Contains(*list, d) {
			*list = append(*list, d)
		}
	}
	for _, p := range properties {
		if !strings.HasPrefix(p, "--") {
			p = physical(strings.ToLower(p))
		}
		inherits := inheritedProperties[p] || strings.HasPrefix(p, "--")
		decided := false
		for depth := range c.levels {
			fromParent, reverted := false, false
			for _, d := range c.at(depth, p) {
				if decided || reverted && d.kind != kindAgent {
					add(&rest, d)
					continue
				}
				winners[d] = true
				add(&first, d)
				switch v := strings.ToLower(d.longhands[p]); v {
				case "revert", "revert-layer":
					reverted = true
					continue
				case "inherit", "unset":
					fromParent = v == "inherit" || inherits
				}
				decided = true
			}
			if fromParent {
				decided = false
			} else if !inherits {
				break
			}
		}
	}
	for _, d := range rest {
		if !winners[d] {
			add(&first, d)
		}
	}
	return winners, first
}

// resolve replaces var() with the values that apply at a level.
func (c *cascade) resolve(value string, depth, nesting int) string {
	if nesting > 20 { // a cycle
		return value
	}
	var out strings.Builder
	for {
		i := strings.Index(value, "var(")
		if i < 0 {
			out.WriteString(value)
			return out.String()
		}
		end := closing(value, i+3)
		if end < 0 {
			out.WriteString(value)
			return out.String()
		}
		name, fallback, hasFallback := strings.Cut(value[i+4:end], ",")
		out.WriteString(value[:i])
		if v, at, ok := c.variable(strings.TrimSpace(name), depth); ok {
			out.WriteString(c.resolve(v, at, nesting+1))
		} else if hasFallback {
			out.WriteString(c.resolve(strings.TrimSpace(fallback), depth, nesting+1))
		} else {
			out.WriteString(value[i : end+1])
		}
		value = value[end+1:]
	}
}

func (c *cascade) variable(name string, depth int) (value string, at int, ok bool) {
	for ; depth < len(c.levels); depth++ {
		if list := c.at(depth, name); len(list) > 0 {
			v := list[0].value
			switch strings.ToLower(v) {
			case "inherit", "unset", "revert", "revert-layer":
				continue
			case "initial":
				return "", 0, false
			}
			return v, depth, true
		}
	}
	return "", 0, false
}

// closing returns the index of the bracket that closes the one at open.
func closing(s string, open int) int {
	level := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			level++
		case ')':
			if level--; level == 0 {
				return i
			}
		}
	}
	return -1
}
