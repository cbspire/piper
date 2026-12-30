package analyze

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

var propertyNames = map[string]string{
	"color": "Text colour", "-webkit-text-fill-color": "Text colour", "font-family": "Font", "font-size": "Font size",
	"font-weight": "Font weight", "font-style": "Font style", "line-height": "Line height", "letter-spacing": "Letter spacing",
	"word-spacing": "Word spacing", "text-transform": "Capitalisation", "text-align": "Text alignment", "text-shadow": "Text shadow",
	"background-color": "Background colour", "background-image": "Background image", "box-shadow": "Shadow", "opacity": "Opacity",
	"row-gap": "Vertical gap", "column-gap": "Horizontal gap", "justify-content": "Alignment", "align-items": "Alignment",
	"align-self": "Alignment", "object-fit": "Image fit", "object-position": "Image position", "fill": "Icon colour", "stroke": "Icon colour",
	"width": "Width", "max-width": "Maximum width", "min-width": "Minimum width", "flex-basis": "Width",
	"height": "Height", "max-height": "Maximum height", "min-height": "Minimum height",
	"grid-template-columns": "Column layout", "transform": "Transform", "filter": "Filter",
	"top": "Position", "right": "Position", "bottom": "Position", "left": "Position",
	"padding-top": "Top padding", "padding-right": "Right padding", "padding-bottom": "Bottom padding", "padding-left": "Left padding",
	"margin-top": "Top margin", "margin-right": "Right margin", "margin-bottom": "Bottom margin", "margin-left": "Left margin",
}

// describe names a set of changes and puts it in a category.
func describe(changes []change) (string, model.Category) {
	every := func(f func(string) bool) bool {
		return len(changes) > 0 && !slices.ContainsFunc(changes, func(c change) bool { return c.visual && !f(c.prop) })
	}
	prefix := func(p string) func(string) bool { return func(s string) bool { return strings.HasPrefix(s, p) } }
	suffix := func(p, q string) func(string) bool {
		return func(s string) bool { return strings.HasPrefix(s, p) && strings.HasSuffix(s, q) }
	}
	first := changes[0].prop
	category := model.CategoryLayout
	switch {
	case slices.ContainsFunc(changes, func(c change) bool {
		return c.prop != "color" && c.prop != "text-align" && c.prop != "-webkit-text-fill-color" && cssdiff.CategoryOf(c.prop) == cssdiff.Typography
	}):
		category = model.CategoryTypography
	case first == "color" || first == "-webkit-text-fill-color" || cssdiff.CategoryOf(first) == cssdiff.Appearance && first != "transform":
		category = model.CategoryColor
	case strings.HasPrefix(first, "padding-") || strings.HasPrefix(first, "margin-") || strings.HasSuffix(first, "-gap"):
		category = model.CategorySpacing
	}
	name := ""
	switch {
	case every(prefix("text-decoration-")):
		name = "Text decoration"
	case every(suffix("border-", "-radius")):
		name = "Corner radius"
	case every(suffix("border-", "-color")):
		name = "Border colour"
	case every(prefix("border-")):
		name = "Border"
	case every(prefix("outline-")):
		name = "Outline"
	case every(prefix("background-")) && len(changes) > 1:
		name = "Background"
	case len(changes) > 1 && every(prefix("padding-")):
		name = "Padding"
	case len(changes) > 1 && every(prefix("margin-")):
		name = "Margin"
	case len(changes) > 1 && every(func(s string) bool { return strings.HasSuffix(s, "width") || strings.HasSuffix(s, "height") }) && first != "line-height" && !strings.HasPrefix(first, "border"):
		name = "Size"
	case category == model.CategoryTypography && len(changes) > 1:
		name = "Typography"
	case len(changes) > 1 && propertyNames[first] != "Position" && cssdiff.CategoryOf(first) == cssdiff.Appearance:
		return "Colours and borders differ", category
	default:
		if name = propertyNames[first]; name == "" {
			name = strings.ToUpper(first[:1]) + strings.ReplaceAll(first[1:], "-", " ")
		}
	}
	return name + " differs", category
}

// finding writes an issue for the report.
func (a *analysis) finding(i *issue) (model.Finding, Wanted) {
	at := i.places[0]
	f := model.Finding{
		Category: i.category, Regions: []string{}, Styles: []model.StyleDiff{},
		Reference: elementRef(a.Ref, at.ref), Target: elementRef(a.Tgt, at.tgt),
		Cascaded: i.cascaded, Pixels: i.pixels, MatchScore: round(i.score),
	}
	page, node := a.Tgt, at.tgt
	if node < 0 {
		page, node = a.Ref, at.ref
	}
	name := "the page"
	if node >= 0 {
		if name = boxLabel(page, node); page.Nodes[node].Kind != model.KindElement {
			name = label(page, node)
		}
	}
	switch {
	case i.kind == "pictures" && i.where == "":
		f.Title = fmt.Sprintf("%s (%d)", i.title, len(i.places))
	case i.where != "":
		f.Title = i.title + " " + i.where + " " + name
	default:
		f.Title = i.title + ": " + name
	}
	if n := len(i.places); n > 1 && i.where != "" {
		f.Title += fmt.Sprintf(" (%d places)", n)
	}
	for _, r := range i.regions {
		f.Regions = append(f.Regions, a.Regions[r].ID)
	}
	for _, p := range i.places[1:min(len(i.places), occurrencesMax+1)] {
		f.Occurrences = append(f.Occurrences, model.Occurrence{Reference: elementRef(a.Ref, p.ref), Target: elementRef(a.Tgt, p.tgt)})
	}
	if at.ref >= 0 {
		if k, ok := a.Match.RefTo[at.ref]; ok && a.Match.Pairs[k].Tgt == at.tgt {
			f.MatchScore = round(a.Match.Pairs[k].Score)
			if v := a.rel[k]; math.Abs(v.dx) >= eps || math.Abs(v.dy) >= eps || math.Abs(v.dw) >= eps || math.Abs(v.dh) >= eps {
				f.Offset = &model.Offset{X: round(v.dx), Y: round(v.dy), W: round(v.dw), H: round(v.dh)}
			}
		}
	}

	c := &f.Cause
	c.Status, c.Confidence, c.Summary = model.CauseProbable, round(min(i.confidence, 0.9)), i.summary
	if i.unknown {
		c.Status, c.Confidence = model.CauseUnexplained, 0
	}
	if i.noFix != "" {
		c.Summary = strings.TrimSpace(c.Summary + " " + i.noFix)
	}
	c.Evidence = []string{}
	for _, d := range i.changes {
		if !d.visual {
			continue
		}
		f.Styles = append(f.Styles, model.StyleDiff{Property: d.prop, Reference: d.ref, Target: d.tgt, Category: cssdiff.CategoryOf(d.prop), Visual: true})
	}
	for _, d := range compress(i.changes) {
		if d.visual {
			c.Evidence = append(c.Evidence, fmt.Sprintf("%s is %s instead of %s", d.prop, orNone(d.tgt), orNone(d.ref)))
		}
	}
	c.Evidence = append(c.Evidence, i.evidence...)
	area := float64(i.pixels) / a.density()
	for _, r := range i.regions {
		// Blank space has no changed pixels to speak of, but it is seen.
		if q := a.Regions[r]; blankStrip(q) {
			if q.Reference == nil {
				q.Reference = q.Target
			}
			area += 0.1 * q.Reference.W * q.Reference.H
		}
	}
	severity(&f, i, area)
	if i.kind == "state" {
		f.Severity = model.SeverityInfo
	}

	want := Wanted{Tgt: -1, Ref: -1}
	if len(i.owners) == 0 {
		return f, want
	}
	owner := i.owners[0]
	c.Selector = selectorOf(a.Tgt, owner)
	if len(i.changes) == 0 {
		return f, want
	}
	c.Property = i.changes[0].prop
	if c.Summary == "" {
		c.Summary = fmt.Sprintf("%s on %s is %s in the target and %s in the reference.", c.Property, shortName(&a.Tgt.Nodes[owner]), orNone(i.changes[0].tgt), orNone(i.changes[0].ref))
	}
	want.Tgt, want.Ref = owner, i.ownerRef
	for _, d := range i.changes {
		want.Properties = append(want.Properties, d.prop)
	}
	f.Fix = a.fix(i)
	if f.Fix == nil && i.noFix == "" && len(i.owners) > 0 && slices.ContainsFunc(i.changes, func(d change) bool { return d.fix != "" }) {
		c.Summary = strings.TrimSpace(c.Summary + " No fix is proposed: every selector for it also changes elements that are right already.")
	}
	for _, c := range i.alternatives {
		if x := a.fix(c); x != nil && len(f.Alternatives) < alternatives && (f.Fix == nil || x.CSS != f.Fix.CSS) &&
			!slices.ContainsFunc(f.Alternatives, func(o model.Fix) bool { return o.CSS == x.CSS }) {
			f.Alternatives = append(f.Alternatives, *x)
		}
	}
	return f, want
}

// fix writes the declarations of an issue, nil when it has none to propose.
func (a *analysis) fix(i *issue) *model.Fix {
	if len(i.owners) == 0 {
		return nil
	}
	fix := &model.Fix{}
	for _, d := range compress(i.changes) {
		if d.fix != "" {
			fix.Declarations = append(fix.Declarations, model.Declaration{Property: d.prop, Value: a.writable(d, i.owners[0]), Previous: d.tgt})
		}
	}
	if len(fix.Declarations) == 0 {
		return nil
	}
	// The nicest selector first, then one that names each element.
	fix.Selector = a.sel.sharedSelector(i.owners)
	if fix.Scope = a.scope(fix.Selector, i); !fix.Scope.Safe {
		var list []string
		for _, o := range i.owners[:min(len(i.owners), selectorListMax)] {
			list = append(list, shorten(a.Tgt, o))
		}
		fix.Selector = strings.Join(list, ", ")
		if fix.Scope = a.scope(fix.Selector, i); !fix.Scope.Safe {
			return nil
		}
	}
	if a.alike(i.owners) {
		fix.Note = noteNarrow
	}
	fix.Scope.Uniform = a.uniform(i)
	if n := len(splitSelectors(fix.Selector)); n > selectorsFew {
		fix.Note = strings.TrimSpace(fix.Note + " " + fmt.Sprintf(noteNoShared, n))
	}
	fix.CSS = render(fix, false)
	return fix
}

// writable replaces the computed keywords that only the newest browsers accept
// in a style sheet.
func (a *analysis) writable(c change, owner int) string {
	head, word := "", c.fix
	if n := strings.LastIndexByte(word, ' '); n >= 0 && (strings.HasPrefix(word, "safe ") || strings.HasPrefix(word, "unsafe ")) {
		head, word = word[:n+1], word[n+1:]
	}
	side, ok := strings.CutPrefix(word, "flow-")
	if !ok || side != "start" && side != "end" {
		return c.fix
	}
	box := &a.Tgt.Nodes[owner]
	if strings.HasSuffix(c.prop, "-self") && box.Parent >= 0 {
		box = &a.Tgt.Nodes[box.Parent]
	}
	if strings.HasSuffix(box.Style["display"], "flex") {
		side = "flex-" + side
	}
	return head + side
}

const (
	selectorsFew = 4 // selectors that a person still takes for one rule
	noteNoShared = "No shared rule: the fix needs %d selectors."
)

// uniform tells whether no text or box that is right already has the value to
// correct: then the place where that value is defined can change.
func (a *analysis) uniform(i *issue) bool {
	if len(i.changes) != 1 || i.changes[0].fix == "" {
		return false
	}
	c := i.changes[0]
	for k := range a.Match.Pairs {
		r, t := a.nodes(k)
		if t.Visible && normal(t.Style[c.prop]) == normal(c.tgt) && normal(r.Style[c.prop]) != normal(c.ref) {
			return false
		}
	}
	return true
}

func orNone(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}

func round(v float64) float64 { return math.Round(v*100) / 100 }

// noteNarrow also tells AttachRules not to widen the fix to a shared rule.
const noteNarrow = "Similar elements already match the reference, so the change is limited to this selector."

// alike tells whether other visible elements of the target share the classes
// of the owners without showing the difference.
func (a *analysis) alike(owners []int) bool {
	n := &a.Tgt.Nodes[owners[0]]
	if len(stableClasses(n)) == 0 {
		return false
	}
	want := signature(a.Tgt, owners[0])
	for _, i := range a.sel.byTag[n.Tag] {
		m := &a.Tgt.Nodes[i]
		if m.Kind == model.KindElement && m.Visible && m.Tag == n.Tag && !slices.Contains(owners, i) &&
			m.Attrs["class"] != "" && signature(a.Tgt, i) == want {
			return true
		}
	}
	return false
}

// compress writes four equal sides as one shorthand.
func compress(in []change) []change {
	out := slices.Clone(in)
	for _, s := range shorthands {
		if !s.equalSides {
			continue
		}
		at := []int{}
		for _, long := range s.longhands {
			k := slices.IndexFunc(out, func(c change) bool { return c.prop == long })
			if k < 0 || (len(at) > 0 && (out[k].fix != out[at[0]].fix || out[k].ref != out[at[0]].ref || out[k].tgt != out[at[0]].tgt)) {
				at = nil
				break
			}
			at = append(at, k)
		}
		if at == nil {
			continue
		}
		out[at[0]].prop = s.name
		drop := map[int]bool{}
		for _, k := range at[1:] {
			drop[k] = true
		}
		var keep []change
		for k, c := range out {
			if !drop[k] {
				keep = append(keep, c)
			}
		}
		out = keep
	}
	return out
}

// render writes the CSS of a fix.
func render(f *model.Fix, important bool) string {
	var b strings.Builder
	indent := ""
	if f.Media != "" {
		fmt.Fprintf(&b, "@media %s {\n", f.Media)
		indent = "  "
	}
	fmt.Fprintf(&b, "%s%s {\n", indent, f.Selector)
	for _, d := range f.Declarations {
		v := d.Value
		if important {
			v += " !important"
		}
		fmt.Fprintf(&b, "%s  %s: %s;\n", indent, d.Property, v)
	}
	b.WriteString(indent + "}")
	if f.Media != "" {
		b.WriteString("\n}")
	}
	return b.String()
}

// severity grades a finding by the CSS pixels that it changes, how strong
// the contrast is and what kind of element it is on.
func severity(f *model.Finding, i *issue, area float64) {
	level := 0
	switch {
	case area >= 20000:
		level = 2
	case area >= 1200:
		level = 1
	}
	e := f.Target
	if e == nil {
		e = f.Reference
	}
	important := false
	if e != nil {
		switch e.Tag {
		case "h1", "h2", "button", "a", "input", "select", "nav", "img":
			important = true
		}
		important = important || e.Role == "button" || e.Role == "heading"
	}
	switch i.category {
	case model.CategoryMissing, model.CategoryExtra, model.CategoryContent:
		if level == 0 && (area >= 100 || important) {
			level = 1
		} else if level == 1 && important {
			level = 2
		}
	case model.CategoryUnknown:
		level = min(level, 1)
		if area < 100 {
			level = -1
		}
	default:
		if i.contrast > 0 && i.contrast < 0.05 {
			level--
		} else if (i.contrast > 0.3 || len(i.places) >= 4) && important && level < 2 {
			level++
		}
		if area < 12 {
			level = -1
		}
	}
	switch {
	case i.kind == "pictures":
		if i.title == iconsTitle && area < 800 {
			level = -1
		} else if i.where == "" {
			level = 0
		} else {
			level = min(level, 1)
		}
	case i.travel > 0 && (i.category == model.CategorySpacing || i.category == model.CategoryLayout || onlyMoves(i)):
		// A movement is as serious as it is long, however much it carries.
		switch {
		case i.travel < eps:
			level = -1
		case i.travel <= 2.5:
			level = min(level, 0)
		case i.travel <= 10:
			level = min(level, 1)
		}
	case i.contrast >= 0.05 && len(i.places) >= 4 && level == 0 && i.kind == "text":
		level = 1
	}
	f.Severity = [...]model.Severity{model.SeverityInfo, model.SeverityLow, model.SeverityMedium, model.SeverityHigh}[max(level, -1)+1]
}

// notes lists what differs in the code of the investigated elements without
// showing in the pixels.
func (a *analysis) notes(out *Output) {
	add := func(kind, summary string, k int, styles []model.StyleDiff) {
		out.ImplementationTotal++
		if len(out.Implementation) < implementationMax {
			p := a.Match.Pairs[k]
			out.Implementation = append(out.Implementation, model.ImplementationNote{
				Kind: kind, Summary: summary, Reference: elementRef(a.Ref, p.Ref), Target: elementRef(a.Tgt, p.Tgt), Styles: styles,
			})
		}
	}
	reported := map[string]bool{}
	owned := map[string]bool{}
	for _, i := range a.issues {
		for _, c := range i.changes {
			reported[c.key()] = true
			for _, o := range i.owners {
				owned[fmt.Sprint(o, c.prop)] = true
			}
		}
	}
	for k := range a.Match.Pairs {
		r, t := a.nodes(k)
		if r.Kind != model.KindElement || t.Kind != model.KindElement || r.Tag == "html" || r.Tag == "body" {
			continue
		}
		if hit, _ := a.touched([]model.Rect{r.Rect}, []model.Rect{t.Rect}); len(hit) == 0 {
			continue
		}
		p := a.Match.Pairs[k]
		if r.Tag != t.Tag {
			add("tag", fmt.Sprintf("%s is a <%s> in the reference and a <%s> in the target.", label(a.Tgt, p.Tgt), r.Tag, t.Tag), k, nil)
		}
		if up := a.rel[k].parent; up >= 0 {
			q := a.Match.Pairs[up]
			if x, y := steps(a.Ref, p.Ref, q.Ref), steps(a.Tgt, p.Tgt, q.Tgt); x != y {
				add("structure", fmt.Sprintf("%s is inside %s more in the %s.", label(a.Tgt, p.Tgt), wrapperCount(x, y), map[bool]string{true: "reference", false: "target"}[x > y]), k, nil)
			}
		}
		var typographic, other []model.StyleDiff
		for _, d := range cssdiff.Compare(r, t) {
			c := change{prop: d.Property, ref: normal(d.Reference), tgt: normal(d.Target)}
			if !d.Visual || d.Property == "width" || d.Property == "height" || reported[c.key()] || owned[fmt.Sprint(p.Tgt, d.Property)] {
				continue
			}
			if d.Category == cssdiff.Typography {
				typographic = append(typographic, d)
			} else {
				other = append(other, d)
			}
		}
		if len(typographic) > 0 {
			add("ancestor-style", "The element sets a different text style, but the text inside is rendered with the same one.", k, typographic)
		}
		if len(other) > 0 {
			add("style", "The computed styles differ and the pixels do not show it.", k, other)
		}
	}
}

func steps(p *model.Page, i, top int) int {
	n := 0
	for i = p.Nodes[i].Parent; i >= 0 && i != top; i = p.Nodes[i].Parent {
		n++
	}
	return n
}

func wrapperCount(x, y int) string {
	n := max(x-y, y-x)
	if n == 1 {
		return "1 wrapper"
	}
	return fmt.Sprintf("%d wrappers", n)
}

// onlyMoves tells whether a change of style displaces a text and does not
// alter its letters.
func onlyMoves(i *issue) bool {
	return len(i.changes) > 0 && !slices.ContainsFunc(i.changes, func(c change) bool { return !displaces[c.prop] })
}
