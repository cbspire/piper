// Package remediate builds one CSS patch for a site out of fixes that were each
// measured in the browser, on every page and viewport. It never changes the
// site, and the same pages give the same patch: its limits are counts, not time.
package remediate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// Lab measures CSS on pages that stay open. engine.Lab is the real one.
type Lab interface {
	Analyze(ctx context.Context, view int, css string) (*engine.LabState, error)
	Measure(ctx context.Context, view int, css string) (*engine.LabState, error)
	Fresh(ctx context.Context, view int, css string) (*engine.LabState, error)
	Noise(view int) int
}

const (
	// DefaultIterations is how many patches are tried at most.
	DefaultIterations = 40
	// MaxIterations is the highest limit.
	MaxIterations = 500

	// specks, in square CSS pixels, are not a result in either direction.
	specks = 16
	// spill is the share of the pixels that a patch removes that can turn up as
	// new differences in the same page, such as anti-aliasing at other places.
	spill = 0.02
)

// loop is one run.
type loop struct {
	lab      Lab
	log      *Log
	limit    int
	progress func(string)

	first   []*engine.LabState // without CSS
	now     []*engine.LabState // with the accepted patches
	patches []*Iteration
	widths  []string // media queries seen on the pages
}

// candidate is a root cause, with the pages where it was found.
type candidate struct {
	title, cause string
	fixes        []model.Fix // best first
	views        []int
	paint        bool // cannot move anything
	depth        int
	impact       float64 // share of the pages
}

// start measures every page. It returns false when there is nothing to do.
func (l *loop) start(ctx context.Context) error {
	for i, p := range l.log.Pages {
		l.progress(fmt.Sprintf("analysing %s", p.label()))
		s, err := l.look(ctx, i, "")
		if err != nil {
			return err
		}
		l.first, l.now = append(l.first, s), append(l.now, s)
		p.Before, p.Noise, p.FindingsBefore = score(s), l.lab.Noise(i), len(s.Findings)
	}
	l.log.Before = l.mean(l.first)
	return nil
}

// look analyses a page, or only measures one that is kept for validation.
func (l *loop) look(ctx context.Context, view int, css string) (*engine.LabState, error) {
	l.log.Measurements++
	if l.log.Pages[view].Validate {
		return l.lab.Measure(ctx, view, css)
	}
	return l.lab.Analyze(ctx, view, css)
}

func (l *loop) mean(states []*engine.LabState) float64 {
	sum := 0.0
	for _, s := range states {
		sum += s.Similarity
	}
	return sum / float64(len(states))
}

// css is the accumulated patch, in the order it was accepted.
func css(patches []*Iteration) string {
	var b strings.Builder
	for i, p := range patches {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(p.CSS)
	}
	return b.String()
}

// run tries candidates until a whole pass accepts nothing.
func (l *loop) run(ctx context.Context) error {
	if err := l.start(ctx); err != nil {
		return err
	}
	tried := map[string]int{} // CSS, and how many patches there were then
	for {
		c := l.next(tried)
		if c == nil {
			// With two differences in one place, a correct fix shows no effect
			// until the other one is gone: what was rejected before the last
			// accepted patch gets another chance.
			n := len(tried)
			maps.DeleteFunc(tried, func(_ string, patches int) bool { return patches != len(l.patches) })
			if len(tried) == n {
				l.log.StopReason = "no other fix gives a reliable improvement"
				if !slices.ContainsFunc(l.now, func(s *engine.LabState) bool { return s.Changed > 0 }) {
					l.log.StopReason = "no visible difference is left"
				}
				return nil
			}
			continue
		}
		for i := range c.fixes {
			f := &c.fixes[i]
			if _, done := tried[f.CSS]; done {
				continue
			}
			tried[f.CSS] = len(l.patches)
			ok, media, err := l.try(ctx, c, f)
			if err == nil && !ok && media != "" {
				// It helps at some widths and hurts at others.
				inside := *f
				inside.Media = media
				inside.CSS = "@media " + media + " {\n  " + strings.ReplaceAll(strings.TrimSpace(f.CSS), "\n", "\n  ") + "\n}"
				if _, done := tried[inside.CSS]; !done {
					tried[inside.CSS] = len(l.patches)
					ok, _, err = l.try(ctx, c, &inside)
				}
			}
			if errors.Is(err, errLimit) {
				l.log.StopReason = fmt.Sprintf("the limit of %d iterations was reached", l.limit)
				return nil
			}
			if err != nil {
				return err
			}
			if ok {
				break // the remaining differences were found again
			}
		}
	}
}

var errLimit = errors.New("limit")

// next merges the root causes of all the pages and returns the first one that
// has a fix to try: what changes most, so that the limit cuts the small ones.
// With the same impact layout comes before paint, and the outermost first.
func (l *loop) next(tried map[string]int) *candidate {
	unsafe := map[string]string{} // selectors that reach too much somewhere
	for i, s := range l.now {
		for _, f := range s.Findings {
			if f.Fix != nil && f.Fix.Scope != nil && !f.Fix.Scope.Safe {
				unsafe[f.Fix.Selector] = l.log.Pages[i].label()
			}
		}
	}
	byFix := map[string]*candidate{}
	var all []*candidate
	for i, s := range l.now {
		for n := range s.Findings {
			f := &s.Findings[n]
			var fixes []model.Fix
			for _, x := range append(fixOf(f), f.Alternatives...) {
				if strings.TrimSpace(x.CSS) == "" {
					continue
				}
				x.CSS = strings.TrimSpace(x.CSS)
				where, bad := unsafe[x.Selector]
				if x.Scope == nil || !x.Scope.Safe || bad {
					l.skip(f, x, cmp.Or(where, l.log.Pages[i].label()))
					continue
				}
				if !slices.ContainsFunc(l.patches, func(p *Iteration) bool { return p.CSS == x.CSS }) {
					fixes = append(fixes, x)
				}
			}
			if len(fixes) == 0 {
				continue
			}
			for _, r := range append(slices.Clone(f.Cause.Rules), f.Cause.Reference...) {
				if r.Media != "" && !slices.Contains(l.widths, r.Media) {
					l.widths = append(l.widths, r.Media)
				}
			}
			share := float64(f.Impact) / float64(max(1, s.Compared))
			if c := byFix[fixes[0].CSS]; c != nil {
				c.impact += share
				if !slices.Contains(c.views, i) {
					c.views = append(c.views, i)
				}
				for _, x := range fixes {
					if !slices.ContainsFunc(c.fixes, func(y model.Fix) bool { return y.CSS == x.CSS }) {
						c.fixes = append(c.fixes, x)
					}
				}
				continue
			}
			c := &candidate{title: f.Title, cause: f.Cause.Summary, fixes: fixes, views: []int{i}, paint: engine.PaintOnly(&fixes[0]), impact: share}
			if f.Target != nil {
				c.depth = len(f.Target.Breadcrumb)
			}
			byFix[fixes[0].CSS] = c
			all = append(all, c)
		}
	}
	all = slices.DeleteFunc(all, func(c *candidate) bool {
		return !slices.ContainsFunc(c.fixes, func(f model.Fix) bool { _, done := tried[f.CSS]; return !done })
	})
	slices.SortStableFunc(all, func(a, b *candidate) int {
		if c := cmp.Compare(b.impact, a.impact); c != 0 {
			return c
		}
		if a.paint != b.paint {
			if b.paint {
				return -1
			}
			return 1
		}
		return cmp.Or(a.depth-b.depth, strings.Compare(a.fixes[0].CSS, b.fixes[0].CSS))
	})
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func fixOf(f *model.Finding) []model.Fix {
	if f.Fix == nil {
		return nil
	}
	return []model.Fix{*f.Fix}
}

// skip records once a fix that is never tried.
func (l *loop) skip(f *model.Finding, x model.Fix, where string) {
	for _, s := range l.log.Skipped {
		if s.CSS == x.CSS {
			return
		}
	}
	s := Skipped{Title: f.Title, CSS: x.CSS, Page: where, Reason: "its scope was not checked"}
	if x.Scope != nil {
		s.Reason = fmt.Sprintf("its selector matches %d elements and only %d have the difference", x.Scope.Matches, x.Scope.Affected)
		if x.Scope.Safe {
			s.Reason = "its selector reaches elements that are right"
		}
	}
	l.log.Skipped = append(l.log.Skipped, s)
}

// effect compares a page before and after a patch.
type effect struct {
	gain  int // changed pixels removed
	fresh []Regression
	helps bool
	worse string // why, or empty
}

func (l *loop) effect(view int, before, after *engine.LabState) effect {
	dpr := l.log.Pages[view].Viewport.DPR
	least := l.lab.Noise(view) + int(specks*dpr*dpr)
	e := effect{gain: before.Changed - after.Changed}
	added := 0
	e.fresh, added = introduced(before, after, dpr)
	switch {
	case -e.gain > least:
		e.worse = fmt.Sprintf("%d more changed pixels", -e.gain)
	case added > least+int(spill*float64(max(0, e.gain))):
		e.worse = fmt.Sprintf("%d changed pixels in places that were right", added)
	default:
		e.helps = e.gain > least
	}
	return e
}

// introduced finds the differences where there was none.
func introduced(before, after *engine.LabState, dpr float64) (out []Regression, pixels int) {
	// Rows that exist only in the target have no place in the mask. Blank rows
	// of the reference count one pixel each that is not in it either.
	unmasked := func(r model.Region) bool {
		return r.Reference == nil || r.Target == nil && r.MeanDelta == 0
	}
	strips := 0
	for _, r := range before.Regions {
		if unmasked(r) {
			strips -= r.ChangedPixels
		}
	}
	for _, r := range after.Regions {
		if unmasked(r) {
			strips += r.ChangedPixels
			continue
		}
		if old := maskCount(before, *r.Reference, dpr); 10*old < r.ChangedPixels {
			if r.ChangedPixels > int(specks*dpr*dpr) {
				out = append(out, Regression{Rect: *r.Reference, Pixels: r.ChangedPixels})
			}
			pixels += r.ChangedPixels
		}
	}
	return out, pixels + max(0, strips)
}

func maskCount(s *engine.LabState, r model.Rect, dpr float64) int {
	if s.Mask == nil {
		return 0
	}
	n, b := 0, s.Mask.Bounds()
	for y := max(b.Min.Y, int(r.Y*dpr)); y < min(b.Max.Y, int(math.Ceil((r.Y+r.H)*dpr))); y++ {
		for x := max(b.Min.X, int(r.X*dpr)); x < min(b.Max.X, int(math.Ceil((r.X+r.W)*dpr))); x++ {
			if s.Mask.GrayAt(x, y).Y > 0 {
				n++
			}
		}
	}
	return n
}

// try measures one patch on top of the accepted ones: first where its cause was
// found, and everywhere if it helps there. media is where it could be kept when
// it was rejected because it helps only at some widths.
func (l *loop) try(ctx context.Context, c *candidate, f *model.Fix) (ok bool, media string, err error) {
	if len(l.log.Iterations) >= l.limit {
		return false, "", errLimit
	}
	it := &Iteration{Number: len(l.log.Iterations) + 1, Title: c.title, Cause: c.cause, CSS: f.CSS, Selector: f.Selector, Media: f.Media, Before: l.mean(l.now)}
	l.log.Iterations = append(l.log.Iterations, it)
	it.After = it.Before
	l.progress(fmt.Sprintf("%d: %s", it.Number, c.title))

	patch := css(append(slices.Clone(l.patches), it))
	next := slices.Clone(l.now)
	var helped, hurt []int
	seen := map[int]bool{}
	measure := func(i int) error {
		if seen[i] {
			return nil
		}
		seen[i] = true
		l.log.Measurements++
		s, err := l.lab.Measure(ctx, i, patch)
		if err != nil {
			return err
		}
		next[i] = s
		e := l.effect(i, l.now[i], s)
		if e.worse != "" || e.helps {
			// A page can keep a trace of what was tried before, such as a map
			// that was resized. Then the change is not the effect of this patch.
			l.log.Measurements++
			still, err := l.lab.Measure(ctx, i, css(l.patches))
			if err != nil {
				return err
			}
			if still.Changed != l.now[i].Changed {
				still.Findings = l.now[i].Findings
				l.now[i] = still
				it.Before = l.mean(l.now)
				e = l.effect(i, still, s)
			}
		}
		p := l.log.Pages[i]
		it.Pages = append(it.Pages, PageEffect{Page: p.Path, Viewport: p.Viewport.Name, Validate: p.Validate, Before: score(l.now[i]), After: score(s), Regressions: e.fresh, Worse: e.worse})
		if e.worse != "" {
			hurt = append(hurt, i)
		} else if e.helps {
			helped = append(helped, i)
		}
		return nil
	}
	reject := func(reason string) (bool, string, error) {
		it.Reason = reason
		return false, media, nil
	}
	for _, i := range c.views {
		if err := measure(i); err != nil {
			if bad := (*engine.CSSError)(nil); errors.As(err, &bad) {
				return reject(err.Error())
			}
			return false, "", err
		}
	}
	it.After = l.mean(next)
	if len(helped) == 0 {
		if len(hurt) > 0 {
			return reject(l.blame(it))
		}
		return reject("no measurable improvement")
	}
	for i := range l.log.Pages {
		if err := measure(i); err != nil {
			return false, "", err
		}
	}
	it.After = l.mean(next)
	if len(hurt) > 0 {
		if f.Media == "" {
			media = l.between(helped, hurt)
		}
		return reject(l.blame(it))
	}

	it.Accepted, it.Reason = true, "improves the result, and no page gets worse"
	l.patches = append(l.patches, it)
	// Without this cause, others are resolved or come to light.
	for i, p := range l.log.Pages {
		if !p.Validate && next[i].Changed != l.now[i].Changed {
			l.log.Measurements++
			s, err := l.lab.Analyze(ctx, i, patch)
			if err != nil {
				return false, "", err
			}
			gone, found := compareFindings(l.now[i].Findings, s.Findings)
			for _, t := range gone {
				it.Resolved = append(it.Resolved, PageTitle{Page: p.Path, Viewport: p.Viewport.Name, Title: t})
			}
			for _, t := range found {
				it.Revealed = append(it.Revealed, PageTitle{Page: p.Path, Viewport: p.Viewport.Name, Title: t})
			}
			next[i] = s
		} else {
			next[i].Findings = l.now[i].Findings
		}
	}
	it.After = l.mean(next)
	l.now = next
	return true, "", nil
}

func (l *loop) blame(it *Iteration) string {
	var out []string
	for _, p := range it.Pages {
		if p.Worse != "" {
			out = append(out, fmt.Sprintf("%s at %s: %s", p.Page, p.Viewport, p.Worse))
		}
	}
	return strings.Join(out, "; ")
}

func identity(f *model.Finding) string {
	e := f.Target
	if e == nil {
		e = f.Reference
	}
	s := string(f.Category) + "|" + f.Cause.Property + "|" + f.Cause.Selector
	if e != nil {
		s += "|" + e.Selector
	}
	return s
}

// compareFindings returns the titles of the findings of only one list.
func compareFindings(before, after []model.Finding) (gone, found []string) {
	only := func(a, b []model.Finding) (out []string) {
		in := map[string]bool{}
		for i := range b {
			in[identity(&b[i])] = true
		}
		for i := range a {
			if !in[identity(&a[i])] {
				out = append(out, a[i].Title)
			}
		}
		return out
	}
	return only(before, after), only(after, before)
}

// prune drops the patches that later ones made useless.
func (l *loop) prune(ctx context.Context) error {
	for n := 0; n < len(l.patches) && len(l.patches) > 1; {
		p := l.patches[n]
		l.progress(fmt.Sprintf("is patch %d still needed?", p.Number))
		rest := slices.Delete(slices.Clone(l.patches), n, n+1)
		next := make([]*engine.LabState, len(l.now))
		needed := false
		for i := range l.now {
			l.log.Measurements++
			s, err := l.lab.Measure(ctx, i, css(rest))
			if err != nil {
				return err
			}
			// Without the slack of the trials: patches of a few pixels add up.
			if next[i] = s; s.Changed > l.now[i].Changed+l.lab.Noise(i) || l.effect(i, l.now[i], s).worse != "" {
				needed = true
				break
			}
		}
		if needed {
			n++
			continue
		}
		for i := range next {
			next[i].Findings = l.now[i].Findings
		}
		p.Pruned, l.patches, l.now = true, rest, next
	}
	return nil
}

// finish loads every page from scratch with the final stylesheet, which is
// what a site with the patch would show.
func (l *loop) finish(ctx context.Context) error {
	for i, p := range l.log.Pages {
		p.After, p.FindingsAfter = score(l.now[i]), len(l.now[i].Findings)
	}
	l.log.After = l.mean(l.now)
	if len(l.patches) == 0 {
		return nil
	}
	l.log.CSS = l.stylesheet()
	after := make([]*engine.LabState, len(l.now))
	gained := false
	l.log.Valid = true
	for i, p := range l.log.Pages {
		l.progress("loading again " + p.label())
		l.log.Measurements++
		s, err := l.lab.Fresh(ctx, i, l.log.CSS)
		if err != nil {
			return err
		}
		after[i] = s
		e := l.effect(i, l.first[i], s)
		p.After, p.Regressions, p.Worse = score(s), e.fresh, e.worse
		gained = gained || e.helps
		if e.worse != "" {
			l.log.Valid = false
		}
	}
	l.log.After = l.mean(after)
	l.log.Improved = gained && l.log.Valid && l.log.After > l.log.Before
	return nil
}
