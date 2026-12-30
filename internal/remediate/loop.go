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
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// Lab measures CSS on pages that stay open. engine.Lab is the real one.
type Lab interface {
	Analyze(ctx context.Context, view int, css string) (*engine.LabState, error)
	Measure(ctx context.Context, view int, css string) (*engine.LabState, error)
	Fresh(ctx context.Context, view int, css string) (*engine.LabState, error)
	Noise(view int) int
	// Probe reads what f changes on top of patch; css is both of them.
	Probe(ctx context.Context, view int, patch, css string, f *model.Fix) (*engine.Probe, error)
	// Glance is Measure of only what p says can change, nil when it cannot tell.
	Glance(ctx context.Context, view int, p *engine.Probe, base *engine.LabState, css string) (*engine.LabState, error)
	// Steady tells whether the same parts still are as in base without the fix.
	Steady(ctx context.Context, view int, p *engine.Probe, base *engine.LabState, patch string) (bool, error)
	// Judge compares single elements, and those in the new differences.
	Judge(view int, p *engine.Probe, before, after *engine.LabState, places []model.Rect) engine.Verdict
}

const (
	// DefaultIterations is how many patches are tried at most.
	DefaultIterations = 40
	// MaxIterations is the highest limit.
	MaxIterations = 500

	// DefaultConcurrency is how many pages are worked on at the same time. Half as
	// many load at once, so it is also a limit on what the sites have to serve.
	DefaultConcurrency = 4
	// MaxConcurrency is the highest number of them.
	MaxConcurrency = 8

	// specks, in square CSS pixels, are not a result in either direction.
	specks = 16
	// spill is the share of the pixels that a patch removes that can turn up as
	// new differences in the same page, such as anti-aliasing at other places.
	spill = 0.02
	// moved is the same share when no element that was right got worse: they are
	// parts of what is still different, at another place.
	moved = 0.5
	// better is how much of the changed pixels of its own elements an
	// incomplete fix has to remove.
	better = 0.8
	// related is how far apart in the document two fixes can be to be tried
	// together, in steps from their common ancestor.
	related = 3
)

// loop is one run.
type loop struct {
	lab      Lab
	log      *Log
	limit    int
	workers  int // pages at the same time
	progress func(string)

	first   []*engine.LabState // without CSS
	now     []*engine.LabState // with the accepted patches
	patches []*Iteration
	widths  []string // media queries seen on the pages

	tried   map[string]trial // by CSS
	partial []part           // incomplete fixes, that can need each other
}

// trial is when a fix was refused.
type trial struct {
	views    []int
	state    string // of those pages
	measured bool   // it took an iteration
	never    bool   // another accepted patch does not change the outcome
}

// part is an incomplete fix.
type part struct {
	c      *candidate
	f      model.Fix
	number int
	joined bool
}

// candidate is a root cause, with the pages where it was found.
type candidate struct {
	title, cause string
	fixes        []model.Fix // best first
	views        []int
	paint        bool // cannot move anything
	depth        int
	crumbs       []string
	bundle       []string
	impact       float64 // share of the pages
}

// start measures every page. It returns false when there is nothing to do.
func (l *loop) start(ctx context.Context) error {
	l.progress("analysing the pages")
	l.first = make([]*engine.LabState, len(l.log.Pages))
	err := l.each(ctx, l.every(), func(ctx context.Context, i int) (err error) {
		l.first[i], err = l.look(ctx, i, "")
		return err
	})
	if err != nil {
		return err
	}
	l.now = slices.Clone(l.first)
	l.log.Measurements += len(l.first)
	for i, p := range l.log.Pages {
		s := l.first[i]
		p.Before, p.Noise, p.FindingsBefore = score(s), l.lab.Noise(i), len(s.Findings)
	}
	l.log.Before = l.mean(l.first)
	return nil
}

// every lists the pages.
func (l *loop) every() []int {
	out := make([]int, len(l.log.Pages))
	for i := range out {
		out[i] = i
	}
	return out
}

// each runs f for some pages, several at the same time. They do not depend on
// each other: what follows from the results is decided afterwards, in the order
// of the pages, so that the number of workers changes nothing but the time. The
// error is that of the first page in that order that has one of its own.
func (l *loop) each(ctx context.Context, views []int, f func(ctx context.Context, i int) error) error {
	if l.workers <= 1 || len(views) == 1 {
		for _, i := range views {
			if err := f(ctx, i); err != nil {
				return err
			}
		}
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, len(views))
	free := make(chan struct{}, l.workers)
	var wg sync.WaitGroup
	for n, i := range views {
		free <- struct{}{}
		wg.Go(func() {
			defer func() { <-free }()
			if errs[n] = ctx.Err(); errs[n] == nil {
				errs[n] = f(ctx, i)
			}
			if errs[n] != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	var first error
	for _, err := range errs {
		if first == nil || errors.Is(first, context.Canceled) && err != nil {
			first = err
		}
	}
	return first
}

// look analyses a page, or only measures one that is kept for validation.
func (l *loop) look(ctx context.Context, view int, css string) (*engine.LabState, error) {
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

// state tells whether pages changed since a trial.
func (l *loop) state(views []int) string {
	var b strings.Builder
	for _, i := range views {
		fmt.Fprint(&b, l.now[i].Changed, " ")
	}
	return b.String()
}

// run tries candidates until a whole pass accepts nothing.
func (l *loop) run(ctx context.Context) error {
	l.tried = map[string]trial{}
	if err := l.start(ctx); err != nil {
		return err
	}
	for {
		c, f := l.next()
		if c == nil {
			// With two differences in one place, a correct fix shows no effect
			// until the other one is gone: what was rejected gets another chance
			// if its pages changed since then.
			n := len(l.tried)
			maps.DeleteFunc(l.tried, func(_ string, t trial) bool { return !t.never && t.state != l.state(t.views) })
			if len(l.tried) == n {
				l.log.StopReason = "no other fix gives a reliable improvement"
				if !slices.ContainsFunc(l.now, func(s *engine.LabState) bool { return s.Changed > 0 }) {
					l.log.StopReason = "no visible difference is left"
				}
				return nil
			}
			continue
		}
		ok, err := l.attempt(ctx, c, f)
		if err == nil && !ok {
			err = l.together(ctx)
		}
		if errors.Is(err, errLimit) {
			l.log.StopReason = fmt.Sprintf("the limit of %d iterations was reached", l.limit)
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// attempt tries a fix and, when it helps at some widths and hurts at others,
// the same fix in a media query.
func (l *loop) attempt(ctx context.Context, c *candidate, f *model.Fix) (bool, error) {
	ok, media, err := l.try(ctx, c, f)
	if err != nil || ok || media == "" {
		return ok, err
	}
	inside := *f
	inside.Media = media
	inside.CSS = "@media " + media + " {\n  " + strings.ReplaceAll(strings.TrimSpace(f.CSS), "\n", "\n  ") + "\n}"
	if _, done := l.tried[inside.CSS]; done {
		return false, nil
	}
	ok, _, err = l.try(ctx, c, &inside)
	return ok, err
}

// together tries the last incomplete fix with the one before it that is about
// the same part of the page. Each fix is joined once, so there are at most half
// as many of these trials as incomplete fixes.
func (l *loop) together(ctx context.Context) error {
	if len(l.partial) < 2 {
		return nil
	}
	last := &l.partial[len(l.partial)-1]
	if last.joined || last.number != len(l.log.Iterations) {
		return nil
	}
	for i := len(l.partial) - 2; i >= 0; i-- {
		p := &l.partial[i]
		if p.joined || p.f.Media != last.f.Media || !near(p.c.crumbs, last.c.crumbs) || !slices.ContainsFunc(p.c.views, func(v int) bool { return slices.Contains(last.c.views, v) }) {
			continue
		}
		p.joined, last.joined = true, true
		c := *last.c
		c.title = last.c.title + ", together with: " + p.c.title
		c.bundle = []string{p.c.title, last.c.title}
		for _, v := range p.c.views {
			if !slices.Contains(c.views, v) {
				c.views = append(slices.Clone(c.views), v)
			}
		}
		f := model.Fix{Selector: p.f.Selector + ", " + last.f.Selector, Media: last.f.Media, CSS: p.f.CSS + "\n" + last.f.CSS,
			Declarations: slices.Concat(p.f.Declarations, last.f.Declarations)}
		_, err := l.attempt(ctx, &c, &f)
		return err
	}
	return nil
}

// near tells whether two elements are in one part of a page.
func near(a, b []string) bool {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n > 0 && len(a)-n <= related && len(b)-n <= related
}

var errLimit = errors.New("limit")

// next merges the root causes of all the pages and returns the first one that
// has a fix to try, with that fix: what changes most, so that the limit cuts
// the small ones. Every fix of a cause that failed halves the weight of its
// alternatives, because the cause itself is then in doubt.
// With the same impact layout comes before paint, and the outermost first.
func (l *loop) next() (*candidate, *model.Fix) {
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
				c.depth, c.crumbs = len(f.Target.Breadcrumb), f.Target.Breadcrumb
			}
			byFix[fixes[0].CSS] = c
			all = append(all, c)
		}
	}
	pick := map[*candidate]*model.Fix{}
	all = slices.DeleteFunc(all, func(c *candidate) bool {
		for i := range c.fixes {
			t, done := l.tried[c.fixes[i].CSS]
			if !done {
				pick[c] = &c.fixes[i]
				return false
			}
			if t.measured {
				c.impact /= 2
			}
		}
		return true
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
		return nil, nil
	}
	return all[0], pick[all[0]]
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
	s := Skipped{Title: f.Title, CSS: x.CSS, Page: where, Class: ClassScope, Reason: "its scope was not checked"}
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
	note  string // what the decision rests on
}

func (l *loop) effect(view int, p *engine.Probe, before, after *engine.LabState) effect {
	dpr := l.log.Pages[view].Viewport.DPR
	least := l.lab.Noise(view) + int(specks*dpr*dpr)
	e := effect{gain: before.Changed - after.Changed}
	added := 0
	e.fresh, added = introduced(before, after, dpr)
	switch {
	case -e.gain > least:
		e.worse = fmt.Sprintf("%d more changed pixels", -e.gain)
	case added > least+int(spill*float64(max(0, e.gain))):
		if p != nil && e.gain > least && float64(added) <= moved*float64(e.gain) {
			places := make([]model.Rect, len(e.fresh))
			for i, r := range e.fresh {
				places[i] = r.Rect
			}
			v := l.lab.Judge(view, p, before, after, places)
			if v.Broken == 0 {
				e.helps, e.note = true, fmt.Sprintf("%d changed pixels are at new places, and no element that was right got worse", added)
				return e
			}
			e.note = v.Example
		}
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
			if s.Mask.Changed(x, y) {
				n++
			}
		}
	}
	return n
}

// refuse records a fix that is not worth a trial. What nobody sees, or what
// breaks something, can be right after another patch: alignment has no effect
// before its container is a flex container.
func (l *loop) refuse(c *candidate, f *model.Fix, view int, class Class, reason string) {
	every := l.every()
	l.tried[f.CSS] = trial{views: every, state: l.state(every), never: class == ClassNoEffect}
	l.log.Skipped = append(l.log.Skipped, Skipped{Title: c.title, CSS: f.CSS, Page: l.log.Pages[view].label(), Class: class, Reason: reason})
}

var declarationEnd = regexp.MustCompile(`;(\s*(?:\n|\}))`)

// forced is a fix that wins over any rule without !important.
func forced(f *model.Fix) *model.Fix {
	x := *f
	x.CSS = declarationEnd.ReplaceAllString(strings.ReplaceAll(f.CSS, " !important;", ";"), " !important;$1")
	return &x
}

// probe reads in the documents what a fix does, and refuses it when that is
// enough. It can return the fix with more force, or the media query where it
// does no harm.
func (l *loop) probe(ctx context.Context, c *candidate, f *model.Fix) (x *model.Fix, probes []*engine.Probe, media string, err error) {
	base := css(l.patches)
	look := func(f *model.Fix, views []int) (out []*engine.Probe, touched, seen bool, err error) {
		out = make([]*engine.Probe, len(l.log.Pages))
		patch := css(append(slices.Clone(l.patches), &Iteration{CSS: f.CSS}))
		err = l.each(ctx, views, func(ctx context.Context, i int) (err error) {
			out[i], err = l.lab.Probe(ctx, i, base, patch, f)
			return err
		})
		if err != nil {
			return nil, false, false, err
		}
		for _, i := range views {
			touched = touched || out[i] == nil || out[i].Touched > 0 || out[i].Seen
			seen = seen || out[i] == nil || out[i].Seen
		}
		return out, touched, seen, nil
	}
	first := c.views[0]
	_, touched, seen, err := look(f, c.views)
	if err == nil && !touched {
		weak := f
		if f = forced(f); f.CSS != weak.CSS {
			if _, done := l.tried[f.CSS]; done {
				l.refuse(c, weak, first, ClassNoEffect, "no element takes the value, and it was tried with !important")
				return nil, nil, "", nil
			}
			_, touched, seen, err = look(f, c.views)
		}
		if err == nil && !touched {
			l.refuse(c, weak, first, ClassNoEffect, "no element takes the value, even with !important")
			return nil, nil, "", nil
		}
		l.tried[weak.CSS] = trial{views: c.views, never: true}
	}
	if err != nil {
		return nil, nil, "", err
	}
	if !seen {
		l.refuse(c, f, first, ClassInvisible, "the elements take the value, and nothing that is seen moves or changes")
		return nil, nil, "", nil
	}
	every := l.every()
	if probes, _, _, err = look(f, every); err != nil {
		return nil, nil, "", err
	}
	var good, bad []int
	for i, p := range probes {
		switch {
		case p != nil && p.Broken > 0:
			bad = append(bad, i)
		case slices.Contains(c.views, i):
			good = append(good, i)
		}
	}
	if len(bad) > 0 {
		p := probes[bad[0]]
		l.refuse(c, f, bad[0], ClassConflict, fmt.Sprintf("%d elements that are right would change: %s", p.Broken, p.Example))
		if f.Media == "" && len(good) > 0 {
			media = l.between(good, bad)
		}
		return nil, nil, media, nil
	}
	return f, probes, "", nil
}

// try measures one patch on top of the accepted ones: first where its cause was
// found, and everywhere if it helps there. media is where it could be kept when
// it was rejected because it helps only at some widths.
func (l *loop) try(ctx context.Context, c *candidate, f *model.Fix) (ok bool, media string, err error) {
	if len(l.log.Iterations) >= l.limit {
		return false, "", errLimit
	}
	if len(l.log.Iterations)+len(l.log.Skipped) > 0 {
		l.progress(fmt.Sprintf("%d: %s", len(l.log.Iterations)+1, c.title))
	}
	l.log.Skipped = slices.DeleteFunc(l.log.Skipped, func(s Skipped) bool { return s.Class != ClassScope && s.CSS == f.CSS })
	asked := f
	f, probes, media, err := l.probe(ctx, c, f)
	badCSS := (*engine.CSSError)(nil)
	if errors.As(err, &badCSS) {
		f, probes, err = asked, make([]*engine.Probe, len(l.log.Pages)), nil // measured below, to say so
	}
	if err != nil || f == nil {
		return false, media, err
	}
	it := &Iteration{Number: len(l.log.Iterations) + 1, Title: c.title, Cause: c.cause, CSS: f.CSS, Selector: f.Selector, Media: f.Media, Bundle: c.bundle, Before: l.mean(l.now)}
	l.log.Iterations = append(l.log.Iterations, it)
	it.After = it.Before
	l.tried[f.CSS] = trial{views: c.views, state: l.state(c.views), measured: true}

	patch := css(append(slices.Clone(l.patches), it))
	next := slices.Clone(l.now)
	var helped, hurt []int
	seen := map[int]bool{}
	drifted, gain := false, 0
	type result struct {
		s, still *engine.LabState
		e        effect
		times    int
		glance   bool
	}
	results := make([]result, len(l.log.Pages))
	take := func(ctx context.Context, i int) (err error) {
		r := &results[i]
		// A part of the page is enough to refuse a fix. To keep one, and in
		// doubt, the whole page is taken.
		if r.s, err = l.lab.Glance(ctx, i, probes[i], l.now[i], patch); err != nil {
			return err
		}
		if r.s != nil {
			r.e = l.effect(i, probes[i], l.now[i], r.s)
			ok := !r.e.helps
			if ok && r.e.worse != "" {
				if ok, err = l.lab.Steady(ctx, i, probes[i], l.now[i], css(l.patches)); err != nil {
					return err
				}
			}
			if ok {
				r.glance = true
				return nil
			}
		}
		r.times++
		if r.s, err = l.lab.Measure(ctx, i, patch); err != nil {
			return err
		}
		r.e = l.effect(i, probes[i], l.now[i], r.s)
		if r.e.worse == "" && !r.e.helps {
			return nil
		}
		// A page can keep a trace of what was tried before, such as a map
		// that was resized. Then the change is not the effect of this patch.
		r.times++
		still, err := l.lab.Measure(ctx, i, css(l.patches))
		if err == nil && still.Changed != l.now[i].Changed {
			still.Findings = l.now[i].Findings
			r.still, r.e = still, l.effect(i, probes[i], still, r.s)
		}
		return err
	}
	conclude := func(i int) {
		r := &results[i]
		s, e := r.s, r.e
		next[i] = s
		if r.still != nil {
			drifted = true
			l.now[i] = r.still
			it.Before = l.mean(l.now)
		}
		gain += max(0, e.gain)
		p := l.log.Pages[i]
		if e.note != "" {
			it.Evidence = append(it.Evidence, p.label()+": "+e.note)
		}
		it.Pages = append(it.Pages, PageEffect{Page: p.Path, Viewport: p.Viewport.Name, Validate: p.Validate, Before: score(l.now[i]), After: score(s), Regressions: e.fresh, Worse: e.worse, Partial: r.glance})
		if e.worse != "" {
			hurt = append(hurt, i)
		} else if e.helps {
			helped = append(helped, i)
		}
	}
	// measure takes some pages, and then draws the conclusions in their order.
	measure := func(views []int) error {
		var todo []int
		for _, i := range views {
			// Without an effect in the document there is nothing to measure.
			if p := probes[i]; !seen[i] && (p == nil || p.Touched > 0 || p.Seen) {
				todo = append(todo, i)
			}
			seen[i] = true
		}
		if len(todo) == 0 {
			return nil
		}
		err := l.each(ctx, todo, take)
		for _, i := range todo {
			l.log.Measurements += results[i].times
			if results[i].glance {
				l.log.Glances++
			}
		}
		if err != nil {
			return err
		}
		for _, i := range todo {
			conclude(i)
		}
		return nil
	}
	reject := func(reason string) (bool, string, error) {
		it.Reason = reason
		l.classify(it, c, f, probes, next, len(helped) > 0, len(hurt) > 0, drifted, gain)
		return false, media, nil
	}
	if err := measure(c.views); err != nil {
		if errors.As(err, &badCSS) {
			it.Reason, it.Class = err.Error(), ClassInvalid
			return false, "", nil
		}
		return false, "", err
	}
	it.After = l.mean(next)
	if len(helped) == 0 {
		if len(hurt) > 0 {
			return reject(l.blame(it))
		}
		return reject("no measurable improvement")
	}
	if err := measure(l.every()); err != nil {
		return false, "", err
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
	var changed []int
	for i, p := range l.log.Pages {
		if !p.Validate && next[i].Changed != l.now[i].Changed {
			changed = append(changed, i)
		}
	}
	l.log.Measurements += len(changed)
	again := make([]*engine.LabState, len(l.log.Pages))
	err = l.each(ctx, changed, func(ctx context.Context, i int) (err error) {
		again[i], err = l.lab.Analyze(ctx, i, patch)
		return err
	})
	if err != nil {
		return false, "", err
	}
	for i, p := range l.log.Pages {
		if s := again[i]; s != nil {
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

// classify says why a measured fix was refused, from what was measured.
func (l *loop) classify(it *Iteration, c *candidate, f *model.Fix, probes []*engine.Probe, next []*engine.LabState, helped, hurt, drifted bool, gain int) {
	touched, right, wrong, before, after := 0, 0, 0, 0, 0
	same := true
	for _, i := range c.views {
		same = same && next[i].Changed == l.now[i].Changed
		if p := probes[i]; p != nil {
			touched, right, wrong = touched+p.Touched, right+p.Right, wrong+p.Wrong
			if next[i] != l.now[i] {
				v := l.lab.Judge(i, p, l.now[i], next[i], nil)
				before, after = before+v.OwnBefore, after+v.OwnAfter
			}
		}
	}
	if touched > 0 {
		it.Evidence = append(it.Evidence, fmt.Sprintf("%d elements or texts take the value; compared with the reference, %d are then right and %d are not", touched, right, wrong),
			fmt.Sprintf("changed pixels in these elements, each at its own place: %d before, %d after", before, after))
	}
	if drifted {
		it.Evidence = append(it.Evidence, "a page changed by itself between two measurements, and was measured again without the fix")
	}
	own := before > 0 && float64(after) < better*float64(before)
	switch {
	case helped && hurt:
		it.Class = ClassElsewhere
	case same && !hurt:
		it.Class = ClassInvisible
	case own:
		it.Class = ClassPartial
	case !hurt && gain > 0:
		it.Class = ClassSmall
	case right == 0 && wrong > 0:
		it.Class = ClassValue
	case hurt && gain > 0:
		it.Class = ClassElsewhere
	case drifted:
		it.Class = ClassUnstable
	default:
		it.Class = ClassUnknown
	}
	if own && len(c.bundle) == 0 && it.Class != ClassInvisible {
		l.partial = append(l.partial, part{c: c, f: *f, number: it.Number})
	}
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
		// As many pages at a time as there are workers: one that needs the patch
		// makes the others superfluous.
		for batch := range slices.Chunk(l.every(), max(1, l.workers)) {
			l.log.Measurements += len(batch)
			err := l.each(ctx, batch, func(ctx context.Context, i int) (err error) {
				next[i], err = l.lab.Measure(ctx, i, css(rest))
				return err
			})
			if err != nil {
				return err
			}
			// Without the slack of the trials: patches of a few pixels add up.
			needed = slices.ContainsFunc(batch, func(i int) bool {
				return next[i].Changed > l.now[i].Changed+l.lab.Noise(i) || l.effect(i, nil, l.now[i], next[i]).worse != ""
			})
			if needed {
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
	l.progress("loading the pages again")
	l.log.Measurements += len(l.log.Pages)
	err := l.each(ctx, l.every(), func(ctx context.Context, i int) (err error) {
		after[i], err = l.lab.Fresh(ctx, i, l.log.CSS)
		return err
	})
	if err != nil {
		return err
	}
	for i, p := range l.log.Pages {
		s := after[i]
		e := l.effect(i, &engine.Probe{}, l.first[i], s)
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
