package analyze

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

// Promote makes Alternatives[i] the fix of a finding, because a trial showed
// that it explains the pixels better, and tells its cause instead of the old
// one. The rejected fix becomes the first alternative. The new cause is
// probable until ApplyVerification says more.
func Promote(f *model.Finding, i int) {
	if i < 0 || i >= len(f.Alternatives) {
		return
	}
	fix := f.Alternatives[i]
	fix.Verification = nil
	rest := slices.Delete(slices.Clone(f.Alternatives), i, i+1)
	if f.Fix != nil {
		rest = slices.Insert(rest, 0, *f.Fix)
	}
	f.Fix, f.Alternatives = &fix, rest

	c := &f.Cause
	c.Status, c.Selector, c.Declaration, c.Evidence = model.CauseProbable, fix.Selector, "", []string{}
	if len(fix.Declarations) == 0 {
		return
	}
	var changes []change
	for _, d := range fix.Declarations {
		changes = append(changes, change{prop: d.Property, ref: d.Value, tgt: d.Previous, fix: d.Value, visual: true})
		c.Evidence = append(c.Evidence, fmt.Sprintf("%s is %s instead of %s", d.Property, orNone(d.Previous), d.Value))
	}
	title, category := describe(changes)
	f.Title, f.Category = title+" at "+subject(f.Title, fix.Selector), category
	c.Property = changes[0].prop
	c.Summary = fmt.Sprintf("%s on %s is %s in the target; %s gives the result of the reference.", c.Property, fix.Selector, orNone(changes[0].tgt), changes[0].fix)
	f.Styles = []model.StyleDiff{}
	for _, d := range changes {
		f.Styles = append(f.Styles, model.StyleDiff{Property: d.prop, Reference: d.ref, Target: d.tgt, Category: cssdiff.CategoryOf(d.prop), Visual: true})
	}
	other := func(r model.Rule) bool { return r.Property != c.Property }
	c.Rules, c.Reference = slices.DeleteFunc(slices.Clone(c.Rules), other), slices.DeleteFunc(slices.Clone(c.Reference), other)
}

// subject takes the element out of a title such as "Width differs on 'Buy'".
func subject(title, otherwise string) string {
	for _, verb := range [...]string{" differs ", " differ "} {
		if _, s, ok := strings.Cut(title, verb); ok {
			if _, name, ok := strings.Cut(s, " "); ok {
				return name
			}
		}
	}
	return otherwise
}
