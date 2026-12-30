package analyze

import (
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

type shorthand struct {
	name       string
	longhands  []string
	equalSides bool // one value sets the four sides
}

func sides(format string) []string {
	var out []string
	for _, s := range [...]string{"top", "right", "bottom", "left"} {
		out = append(out, strings.Replace(format, "*", s, 1))
	}
	return out
}

var shorthands = func() []shorthand {
	box := func(name, format string) shorthand { return shorthand{name, sides(format), true} }
	out := []shorthand{
		box("border-width", "border-*-width"), box("border-style", "border-*-style"), box("border-color", "border-*-color"),
		{"border-radius", []string{"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"}, true},
		box("padding", "padding-*"), box("margin", "margin-*"),
		{"inset", sides("*"), false},
		{"border", slices.Concat(sides("border-*-width"), sides("border-*-style"), sides("border-*-color")), false},
		{"font", []string{"font-family", "font-size", "font-weight", "font-style", "font-stretch", "font-variant-caps", "line-height"}, false},
		{"text-decoration", []string{"text-decoration-line", "text-decoration-color", "text-decoration-style", "text-decoration-thickness"}, false},
		{"gap", []string{"row-gap", "column-gap"}, false}, {"grid-gap", []string{"row-gap", "column-gap"}, false},
		{"grid-row-gap", []string{"row-gap"}, false}, {"grid-column-gap", []string{"column-gap"}, false},
		{"flex", []string{"flex-grow", "flex-shrink", "flex-basis"}, false}, {"flex-flow", []string{"flex-direction", "flex-wrap"}, false},
		{"grid-template", []string{"grid-template-columns", "grid-template-rows"}, false},
		{"grid", []string{"grid-template-columns", "grid-template-rows", "grid-auto-flow"}, false},
		{"place-items", []string{"align-items", "justify-items"}, false}, {"place-content", []string{"align-content", "justify-content"}, false},
		{"place-self", []string{"align-self", "justify-self"}, false},
		{"overflow", []string{"overflow-x", "overflow-y"}, false},
		{"outline", []string{"outline-width", "outline-style", "outline-color"}, false},
		{"list-style", []string{"list-style-type", "list-style-position"}, false},
		{"background-position", []string{"background-position-x", "background-position-y"}, false},
		{"background", []string{"background-color", "background-image", "background-size", "background-position-x", "background-position-y", "background-repeat", "background-clip", "background-origin", "background-attachment"}, false},
	}
	for _, s := range [...]string{"top", "right", "bottom", "left"} {
		out = append(out, shorthand{"border-" + s, []string{"border-" + s + "-width", "border-" + s + "-style", "border-" + s + "-color"}, false})
	}
	// Logical properties, for horizontal left-to-right text.
	for _, p := range [...]string{"padding", "margin", "inset"} {
		at := func(s string) string {
			if p == "inset" {
				return s
			}
			return p + "-" + s
		}
		out = append(out,
			shorthand{p + "-inline", []string{at("left"), at("right")}, false}, shorthand{p + "-block", []string{at("top"), at("bottom")}, false},
			shorthand{p + "-inline-start", []string{at("left")}, false}, shorthand{p + "-inline-end", []string{at("right")}, false},
			shorthand{p + "-block-start", []string{at("top")}, false}, shorthand{p + "-block-end", []string{at("bottom")}, false})
	}
	return append(out,
		shorthand{"inline-size", []string{"width"}, false}, shorthand{"block-size", []string{"height"}, false},
		shorthand{"max-inline-size", []string{"max-width"}, false}, shorthand{"min-block-size", []string{"min-height"}, false})
}()

// Longhands lists what a property sets, or the property itself.
func Longhands(prop string) []string { return expand(prop) }

func expand(prop string) []string {
	for _, s := range shorthands {
		if s.name == prop {
			return s.longhands
		}
	}
	return []string{prop}
}

// sets tells whether declaring a sets some of b, for longhands and shorthands.
func sets(a, b string) bool {
	if a == "all" || a == b {
		return true
	}
	x := expand(a)
	return slices.ContainsFunc(expand(b), func(p string) bool { return slices.Contains(x, p) })
}

// winner is the active rule for a property, nil when only the browser sets it.
func winner(rules []model.Rule, prop string) *model.Rule {
	var best *model.Rule
	for i := range rules {
		r := &rules[i]
		if !r.Active || !sets(r.Property, prop) {
			continue
		}
		// The element's own rules win over inherited ones.
		if best == nil || (best.Inherited != "" && r.Inherited == "") {
			best = r
		}
	}
	return best
}

const rulesMax = 12

var variable = regexp.MustCompile(`var\(\s*(--[^,)\s]+)`)

// AttachRules fills the rules of the cause, refines its declaration and
// rewrites the fix so that it targets the responsible rule where possible.
func AttachRules(f *model.Finding, ref, tgt []model.Rule) {
	c := &f.Cause
	props := []string{}
	if c.Property != "" {
		props = append(props, c.Property)
	}
	for _, s := range f.Styles {
		if !slices.Contains(props, s.Property) {
			props = append(props, s.Property)
		}
	}
	if f.Fix != nil {
		for _, d := range f.Fix.Declarations {
			if !slices.Contains(props, d.Property) {
				props = append(props, d.Property)
			}
		}
	}
	c.Rules, c.Reference = relevant(tgt, props), relevant(ref, props)
	if c.Property == "" {
		return
	}
	win := winner(tgt, c.Property)
	if win == nil {
		c.Evidence = append(c.Evidence, fmt.Sprintf("no rule of the target sets %s on this element: it has the default value", c.Property))
	} else {
		c.Declaration = declaration(win)
		where := "set by " + win.Selector
		if at := location(win); at != "" {
			where += " in " + at
		}
		if win.Inherited != "" {
			where = "inherited from " + win.Inherited + ", " + where
		}
		c.Evidence = append(c.Evidence, fmt.Sprintf("%s is %s", c.Property, where))
		if m := variable.FindStringSubmatch(win.Value); m != nil {
			line := "the target value comes from the variable " + m[1]
			if win.Resolved != "" {
				line += ", now " + win.Resolved
			}
			c.Evidence = append(c.Evidence, line)
		}
	}
	if r := winner(ref, c.Property); r != nil {
		if m := variable.FindStringSubmatch(r.Value); m != nil {
			c.Evidence = append(c.Evidence, "the reference takes the value from the variable "+m[1])
		}
	}
	if f.Fix == nil {
		return
	}
	if (c.Property == "width" || c.Property == "height") && (len(ref) > 0 || len(tgt) > 0) && !fixedSize(winner(ref, c.Property)) && !fixedSize(win) {
		f.Fix, f.Alternatives = nil, nil
		c.Summary = strings.TrimSpace(c.Summary + " No style sheet sets this size: it follows from the elements around it or in it.")
		return
	}
	if len(ref) > 0 || len(tgt) > 0 {
		f.Fix.Declarations = slices.DeleteFunc(f.Fix.Declarations, func(d model.Declaration) bool {
			return (d.Property == "width" || d.Property == "height") && !fixedSize(winner(ref, d.Property)) && !fixedSize(winner(tgt, d.Property))
		})
		if len(f.Fix.Declarations) == 0 {
			f.Fix, f.Alternatives = nil, nil
			return
		}
	}
	retarget(f, ref, tgt, win)
	throughVariable(f, win)
}

// fixedSize tells whether a rule sets a length, and not "auto" or a share.
func fixedSize(r *model.Rule) bool {
	if r == nil {
		return false
	}
	v := r.Value
	if r.Resolved != "" {
		v = r.Resolved
	}
	return strings.ContainsAny(v, "0123456789") && !strings.HasSuffix(strings.TrimSpace(v), "%")
}

var onlyVariable = regexp.MustCompile(`^var\(\s*(--[^,)\s]+)\s*(?:,.*)?\)$`)

// throughVariable replaces a long list of selectors with the variable that
// their value comes from, when nothing that is right has that value. The list
// stays as the first alternative.
func throughVariable(f *model.Finding, win *model.Rule) {
	fix := f.Fix
	if win == nil || fix.Scope == nil || !fix.Scope.Uniform || len(fix.Declarations) != 1 || len(splitSelectors(fix.Selector)) <= selectorsFew {
		return
	}
	m := onlyVariable.FindStringSubmatch(strings.TrimSpace(win.Value))
	if m == nil {
		return
	}
	old := *fix
	d := fix.Declarations[0]
	scope := *fix.Scope
	next := &model.Fix{
		Selector: ":root", Declarations: []model.Declaration{{Property: m[1], Value: d.Value, Previous: d.Previous}}, Scope: &scope,
		Note: "The value comes from " + m[1] + ", and no element that is right already has it. If the variable is defined on another element, change it there.",
	}
	next.CSS = render(next, false)
	f.Fix, f.Alternatives = next, slices.Insert(f.Alternatives, 0, old)
}

func relevant(rules []model.Rule, props []string) []model.Rule {
	var active, other []model.Rule
	for _, r := range rules {
		if !slices.ContainsFunc(props, func(p string) bool { return sets(r.Property, p) }) {
			continue
		}
		if r.Active {
			active = append(active, r)
		} else {
			other = append(other, r)
		}
	}
	all := append(active, other...)
	return all[:min(len(all), rulesMax)]
}

func location(r *model.Rule) string {
	src := r.Source
	switch src {
	case "":
		return ""
	case "inline":
		src = "an inline style sheet"
	default:
		if u, err := url.Parse(src); err == nil && u.Path != "" && u.Path != "/" {
			src = path.Base(u.Path)
		}
	}
	if r.Line > 0 {
		src += ":" + strconv.Itoa(r.Line)
	}
	return src
}

func declaration(r *model.Rule) string {
	v := r.Value
	if r.Important {
		v += " !important"
	}
	s := fmt.Sprintf("%s { %s: %s }", r.Selector, r.Property, v)
	if r.Media != "" {
		s = fmt.Sprintf("@media %s { %s }", r.Media, s)
	}
	if at := location(r); at != "" {
		s = at + " " + s
	}
	return s
}

// inlineStyle is more specific than any selector.
const inlineStyle = 1 << 30

// retarget puts the fix on the rule that sets the value now, when that rule is
// about these elements only, and makes sure the fix wins the cascade.
func retarget(f *model.Finding, ref, tgt []model.Rule, win *model.Rule) {
	fix := f.Fix
	// A selector whose reach was counted in the page is not made wider.
	narrow := strings.HasPrefix(fix.Note, noteNarrow) || fix.Scope != nil
	var notes []string
	if strings.HasPrefix(fix.Note, noteNarrow) {
		notes = append(notes, noteNarrow)
	}
	if n := len(splitSelectors(fix.Selector)); n > selectorsFew {
		notes = append(notes, fmt.Sprintf(noteNoShared, n))
	}
	for i := range fix.Declarations {
		authored(&fix.Declarations[i], ref, tgt)
	}

	important := false
	highest := 0
	for _, d := range fix.Declarations {
		w := winner(tgt, d.Property)
		if w == nil || w.Inherited != "" {
			continue // anything on the element beats an inherited value
		}
		important = important || w.Important
		if w.Selector == "element.style" {
			highest = inlineStyle
		} else {
			highest = max(highest, matchingSpecificity(w.Selector, crumbsOf(f)))
		}
	}
	switch {
	case win == nil:
	case win.Selector == "element.style" && win.Inherited == "":
		notes = append(notes, "The value is in a style attribute: change it there, or keep !important.")
	case !narrow && win.Inherited == "" && focused(win.Selector) && covers(f, win):
		fix.Selector = win.Selector
		fix.Media = win.Media
		if len(f.Occurrences) == 0 {
			notes = append(notes, "Any other element matched by "+win.Selector+" changes too.")
		}
	case win.Inherited == "":
		fix.Media = win.Media
	}
	own := math.MaxInt
	if win != nil && fix.Selector == win.Selector {
		own = matchingSpecificity(win.Selector, crumbsOf(f))
	} else {
		for _, s := range splitSelectors(fix.Selector) {
			own = min(own, specificity(s))
		}
	}
	if !important && own < highest {
		important = true
		if highest < inlineStyle {
			notes = append(notes, "A current rule is more specific, so the fix needs !important.")
		}
	}
	if win != nil {
		if m := variable.FindStringSubmatch(win.Value); m != nil {
			notes = append(notes, "The value comes from "+m[1]+": change the variable instead if every use of it is wrong.")
		}
	}
	fix.Note = strings.Join(notes, " ")
	fix.CSS = render(fix, important)
}

// focused refuses selectors made of tags only, which style the whole site.
func focused(sel string) bool {
	return !slices.ContainsFunc(splitSelectors(sel), func(s string) bool {
		if strings.Contains(s, "::") {
			return true
		}
		return !strings.ContainsAny(s, ".#[")
	})
}

func crumbsOf(f *model.Finding) []string {
	if f.Target == nil {
		return nil
	}
	return f.Target.Breadcrumb
}

// matchingSpecificity is that of the part of a list that applies to the
// element, or the highest one when it cannot be told.
func matchingSpecificity(sel string, crumbs []string) int {
	best := -1
	for _, s := range splitSelectors(sel) {
		if matchesCrumbs(s, crumbs) {
			best = max(best, specificity(s))
		}
	}
	if best < 0 {
		return specificity(sel)
	}
	return best
}

// covers tells whether a rule reaches every place of the finding.
func covers(f *model.Finding, r *model.Rule) bool {
	inherits := inherited[f.Cause.Property]
	return !slices.ContainsFunc(f.Occurrences, func(o model.Occurrence) bool {
		if o.Target == nil {
			return true
		}
		c := o.Target.Breadcrumb
		if matchesCrumbs(r.Selector, c) {
			return false
		}
		for n := len(c) - 1; inherits && n > 0; n-- {
			if matchesCrumbs(r.Selector, c[:n]) {
				return false
			}
		}
		return true
	})
}

var plainValue = regexp.MustCompile(`^(-?[\d.]+)(px|rem|em)?$`)

// authored replaces a computed value with the one written in the reference when
// it means the same in the target.
func authored(d *model.Declaration, ref, tgt []model.Rule) {
	r := winner(ref, d.Property)
	if r == nil || r.Property != d.Property {
		return
	}
	v := strings.TrimSpace(r.Value)
	if strings.Contains(v, "var(") {
		v = strings.TrimSpace(r.Resolved)
	}
	if v == "" || strings.Contains(v, "var(") || v == "inherit" || v == "initial" || v == "unset" || v == "revert" {
		return
	}
	if c, ok := cssdiff.ParseColor(v); ok {
		if now, ok := cssdiff.ParseColor(d.Value); ok && c.Equal(now) {
			d.Value = v
		}
		return
	}
	if d.Property == "grid-template-columns" && strings.Contains(v, "fr") {
		d.Value = v
		return
	}
	m := plainValue.FindStringSubmatch(v)
	if m == nil {
		return
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || n == 0 {
		return
	}
	computed, ok := cssdiff.Px(d.Value)
	switch m[2] {
	case "":
		// A bare line height follows the font size on both pages.
		if d.Property == "line-height" && ok {
			d.Value = v
		}
	case "px":
		if ok && math.Abs(n-computed) < 0.1 {
			d.Value = v
		}
	default:
		// Relative units are safe only if the target uses the same one with
		// the same base.
		w := winner(tgt, d.Property)
		if w == nil || !ok {
			return
		}
		q := plainValue.FindStringSubmatch(strings.TrimSpace(w.Value))
		if q == nil || q[2] != m[2] {
			return
		}
		k, _ := strconv.ParseFloat(q[1], 64)
		prev, ok := cssdiff.Px(d.Previous)
		if ok && k != 0 && math.Abs(prev/k-computed/n) < 0.1 {
			d.Value = v
		}
	}
}

const verificationMark = "verification: "

// ApplyVerification stores the measured result and updates the cause: only a
// fix that measurably removed the difference makes a cause confirmed.
func ApplyVerification(f *model.Finding, v model.Verification) {
	if f.Fix == nil {
		return
	}
	c := &f.Cause
	f.Fix.Verification = &v
	c.Evidence = slices.DeleteFunc(slices.Clone(c.Evidence), func(s string) bool { return strings.HasPrefix(s, verificationMark) })
	say := func(format string, args ...any) {
		c.Evidence = append(c.Evidence, verificationMark+fmt.Sprintf(format, args...))
	}
	gone := 0.0
	if v.BeforePixels > 0 {
		gone = min(v.Improvement, float64(v.BeforePixels-v.AfterPixels)/float64(v.BeforePixels))
	}
	demote := func(limit float64) {
		if c.Status == model.CauseConfirmed {
			c.Status = model.CauseProbable
		}
		c.Confidence = round(min(c.Confidence*0.4, limit))
	}
	switch {
	case (v.Status == "resolved" || v.Status == "improved") && gone >= 0.8:
		c.Status = model.CauseConfirmed
		c.Confidence = round(min(0.99, 0.9+0.1*gone))
		say("the fix removed %.0f%% of the changed pixels of the area (%d to %d)", gone*100, v.BeforePixels, v.AfterPixels)
	case v.Status == "resolved" || v.Status == "improved":
		if c.Status == model.CauseConfirmed {
			c.Status = model.CauseProbable
		}
		c.Confidence = round(min(max(c.Confidence, 0.5)+0.2*max(gone, 0), 0.89))
		say("the fix removed %.0f%% of the changed pixels of the area (%d to %d); something else differs there too", max(gone, 0)*100, v.BeforePixels, v.AfterPixels)
	case v.Status == "unchanged":
		demote(0.3)
		say("the fix had no measurable effect (%d changed pixels before, %d after), so the cause is doubtful unless another difference in the same place hides it", v.BeforePixels, v.AfterPixels)
	case v.Status == "regressed":
		demote(0.2)
		say("the fix made the page differ more (area %d to %d, page %d to %d changed pixels): do not apply it alone", v.BeforePixels, v.AfterPixels, v.PageBefore, v.PageAfter)
	default:
		reason := v.Error
		if reason == "" {
			reason = "no reason given"
		}
		say("the fix could not be measured: %s", reason)
	}
}
