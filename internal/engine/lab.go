package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// A Lab keeps pairs of pages open to measure stylesheets on them, one after
// the other. The CSS is only in the browser: the site is never changed, and
// everything is gone with Close. Different views can be used at the same time, one
// view only by one caller.
type Lab struct {
	e       *Engine
	br      browser
	red     redactor
	views   []*labView
	release func()
	busy    chan struct{} // see pixels

	timings capture.Timings
}

// LabView is one page of both sites at one viewport.
type LabView struct {
	Reference, Target string
	Viewport          model.Viewport
	Measured          bool // only measured: Analyze cannot be used
}

// LabState is a page of the target with some CSS, compared with the reference.
type LabState struct {
	Similarity    float64
	RawSimilarity float64
	Changed       int
	Compared      int
	Regions       []model.Region
	Mask          *Mask // changed pixels, reference coordinates

	Findings []model.Finding // only from Analyze

	dom  *model.Page
	shot *packed
}

// styler is a session that replaces its stylesheet in one step.
type styler interface {
	SetCSS(ctx context.Context, css string) error
}

type labView struct {
	LabView
	o       model.Options
	sides   [2]*capturedSide
	pair    *pair
	css     string
	restore func(context.Context) error
	noise   int
	last    *Probe       // the last one
	base    string       // the CSS that it was compared with
	doms    []styledPage // the last documents
	ref     *packed      // picture of the reference
	first   *LabState    // the first analysis, until it is asked for

	// Of the last analysis, whose document is in sides.
	regions []model.Region
	bands   []model.Band
}

const (
	// MaxLabViews bounds the memory: every one keeps two tabs open.
	MaxLabViews = 16

	labStep = 3 * time.Minute
)

// CSSError is a stylesheet that the browser does not accept.
type CSSError struct{ Err error }

func (e *CSSError) Error() string { return "the CSS could not be applied: " + e.Err.Error() }
func (e *CSSError) Unwrap() error { return e.Err }

// OpenLab loads every page. Each one is visited twice to know what changes by
// itself, whatever the options say. About as many tabs as workers load at a time.
func (e *Engine) OpenLab(ctx context.Context, views []LabView, o model.Options, workers int, progress func(done int)) (lab *Lab, err error) {
	o.CheckStability, o.Verify = true, false
	var urls []string
	for _, v := range views {
		urls = append(urls, v.Reference, v.Target)
	}
	red := newRedactor(o, urls...)
	defer func() { err = red.error(err) }()
	defer recovered(&err)
	if len(views) == 0 || len(views) > MaxLabViews {
		return nil, fmt.Errorf("from 1 to %d pages, counting each viewport", MaxLabViews)
	}
	for _, v := range views {
		if err := errors.Join(ValidateURL(v.Reference), ValidateURL(v.Target)); err != nil {
			return nil, err
		}
		o.Viewport = v.Viewport
		if err := ValidateOptions(o); err != nil {
			return nil, err
		}
	}
	release, err := e.acquire(ctx)
	if err != nil {
		return nil, err
	}
	l := &Lab{e: e, red: red, release: release, busy: make(chan struct{}, 1)}
	defer func() {
		if lab == nil {
			l.Close()
		}
	}()
	if l.br, err = e.launch(ctx, o); err != nil {
		return nil, fmt.Errorf("cannot start Chromium: %w", err)
	}
	for _, v := range views {
		o.Viewport = v.Viewport
		l.views = append(l.views, &labView{LabView: v, o: o, sides: [2]*capturedSide{{name: "Reference", url: v.Reference}, {name: "Target", url: v.Target}}})
	}
	if err := l.openAll(ctx, max(1, workers), progress); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Lab) openAll(ctx context.Context, workers int, progress func(done int)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(l.views))
	// Loading takes the most memory, and each page loads both sites at a time.
	free := make(chan struct{}, (workers+1)/2)
	// The pages that keep only one of their two
	// tabs open come first, while there are no others.
	order := slices.Clone(l.views)
	slices.SortStableFunc(order, func(a, b *labView) int {
		switch {
		case a.Measured == b.Measured:
			return 0
		case a.Measured:
			return -1
		}
		return 1
	})
	go func() {
		for _, w := range order {
			free <- struct{}{}
			go func() {
				var err error
				defer func() { errs <- err }()
				defer recovered(&err)
				defer func() { <-free }()
				if err = ctx.Err(); err == nil {
					err = l.open(ctx, w)
				}
				if err != nil {
					err = fmt.Errorf("%s at %s: %w", RedactURL(w.Target), w.Viewport.Name, err)
				}
			}()
		}
	}()
	var first error
	for done := range l.views {
		switch err := <-errs; {
		case err != nil && first == nil:
			first = err
			cancel()
		case first == nil:
			progress(done + 1)
		}
	}
	return first
}

func (l *Lab) open(ctx context.Context, w *labView) (err error) {
	defer l.timings.Start("open a page")()
	runCtx, cancel := context.WithTimeout(ctx, w.o.Timeout)
	defer cancel()
	defer func() { err = explainContext(ctx, runCtx, w.o.Timeout, err) }()
	if w.pair, err = l.e.captureBoth(runCtx, l.br, w.sides, w.o, false, w.Measured, func() {}); err != nil {
		return err
	}
	// The same page twice, without any change: what differs is noise.
	// From here on the pictures are only kept packed.
	w.ref = pack(w.sides[0].shot)
	w.sides[0].shot, w.pair.cmp = nil, nil
	first, err := l.compare(runCtx, w, w.sides[1].sess, w.sides[1].shot, nil, false)
	w.sides[1].shot = nil
	if err != nil {
		return err
	}
	shot, err := w.sides[1].sess.Screenshot(runCtx)
	if err != nil {
		return err
	}
	second, err := l.compare(runCtx, w, w.sides[1].sess, shot, nil, false)
	if err != nil {
		return err
	}
	w.noise = abs(first.Changed - second.Changed)
	w.regions, w.bands = first.Regions, first.Bands
	w.remember("", w.sides[1].page)
	if w.Measured {
		return nil
	}
	var pairs *match.Result
	if w.first, pairs, err = l.analyze(runCtx, w, ""); err != nil {
		return err
	}
	return l.rest(runCtx, w, pairs)
}

// pixels waits until no other page looks at its pictures. That uses all the
// processors by itself, and the pictures of one page can take 200 MB.
func (l *Lab) pixels(ctx context.Context) (done func(), err error) {
	select {
	case l.busy <- struct{}{}:
		return func() { <-l.busy }, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// Close closes the browser.
func (l *Lab) Close() {
	for _, w := range l.views {
		for _, s := range w.sides {
			if s.sess != nil {
				s.sess.Close()
			}
		}
	}
	if l.br != nil {
		l.br.Close()
	}
	if l.release != nil {
		l.release()
		l.release = nil
	}
}

// Noise is how many pixels change by themselves.
func (l *Lab) Noise(view int) int { return l.views[view].noise }

// Warnings of the first comparison of a page.
func (l *Lab) Warnings(view int) []string {
	out := make([]string, 0, len(l.views[view].pair.warnings))
	for _, s := range l.views[view].pair.warnings {
		out = append(out, l.red.text(s))
	}
	return out
}

// Timings tells where the time went: in the browser, and here.
func (l *Lab) Timings() []capture.Timing {
	out := l.timings.List()
	if b, ok := l.br.(interface{ Timings() []capture.Timing }); ok {
		out = append(out, b.Timings()...)
	}
	return out
}

// Browser is the product and version.
func (l *Lab) Browser() string { return l.br.Version() }

// compare aligns the pages as they are now, when the document is given, and as
// they were at first. The alignment maximises what matches and not what is
// equal, and a small change can turn it; the one that explains more counts.
func (l *Lab) compare(ctx context.Context, w *labView, sess session, shot *image.NRGBA, now *model.Page, study bool) (*imaging.Result, error) {
	done, err := l.pixels(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	defer l.timings.Start("compare pixels")()
	v := l.e.verifier(w.ref.image(), sess, w.pair.opts, w.pair.ignoredRef, w.pair.ignoredTgt)
	v.opts.SkipStudy, v.opts.MaskOnly = !study, true
	v.cover(w.pair.same)
	hints := [][]imaging.Hint{v.opts.Hints}
	if now != nil {
		if h := anchorHints(w.sides[0].page, now, v.opts.Scale); !slices.Equal(h, v.opts.Hints) {
			hints = append(hints, h)
		}
	}
	var best *imaging.Result
	for _, h := range hints {
		v.opts.Hints = h
		c, err := v.steps.compare(ctx, v.ref, shot, v.opts)
		if err != nil {
			return nil, err
		}
		if best == nil || c.Changed < best.Changed {
			best = c
		}
	}
	return best, nil
}

func state(c *imaging.Result, dom *model.Page, shot *image.NRGBA) *LabState {
	return &LabState{
		dom: dom, shot: pack(shot),
		Similarity: similarity(c.Changed, c.Compared), RawSimilarity: similarity(c.Raw, c.RawTotal),
		Changed: c.Changed, Compared: c.Compared, Regions: c.Regions, Mask: NewMask(c.Mask),
	}
}

// style replaces the CSS of a page.
func (w *labView) style(ctx context.Context, css string) error {
	if css == w.css {
		return nil
	}
	if s, ok := w.sides[1].sess.(styler); ok {
		err := s.SetCSS(ctx, css)
		if w.css = css; err == nil {
			return nil
		}
		if w.css = ""; ctx.Err() != nil {
			return ctx.Err()
		}
		return &CSSError{err}
	}
	if w.restore != nil {
		if err := w.restore(ctx); err != nil {
			return err
		}
		w.restore, w.css = nil, ""
	}
	if strings.TrimSpace(css) == "" {
		return nil
	}
	restore, err := w.sides[1].sess.InjectCSS(ctx, css)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &CSSError{err}
	}
	w.restore, w.css = restore, css
	return nil
}

func (l *Lab) step(ctx context.Context, f func(ctx context.Context) (*LabState, error)) (s *LabState, err error) {
	defer func() { err = l.red.error(err) }()
	defer recovered(&err)
	runCtx, cancel := context.WithTimeout(ctx, labStep)
	defer cancel()
	s, err = f(runCtx)
	return s, explainContext(ctx, runCtx, labStep, err)
}

// full takes the whole page. What a probe says that css does not touch is not
// looked at twice.
func (w *labView) full(ctx context.Context) (*image.NRGBA, error) {
	if x, ok := w.sides[1].sess.(liker); ok && w.last != nil && w.last.bound && w.last.css == w.css {
		return x.ScreenshotLike(ctx, w.base, w.last.spans)
	}
	return w.sides[1].sess.Screenshot(ctx)
}

// liker is a session that can compare a picture with one it took before.
type liker interface {
	ScreenshotLike(ctx context.Context, css string, touched []model.Rect) (*image.NRGBA, error)
}

// Glance is Measure from a picture of only the parts that p says can change,
// put on the picture of base, which is the state of the page with the other
// patches. It is good for refusing a fix and not for keeping it: what is outside
// of the parts was not looked at. The state is nil when the parts are not known,
// or are most of the page.
func (l *Lab) Glance(ctx context.Context, view int, p *Probe, base *LabState, css string) (*LabState, error) {
	w := l.views[view]
	if !w.partial(p, base) || p.css != css {
		return nil, nil
	}
	defer l.timings.Start("glance at a page")()
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		dom, err := w.snapshot(ctx, css)
		if err != nil || dom == nil || dom.Height != base.dom.Height {
			return nil, err
		}
		parts, err := w.parts(ctx, p, css)
		if err != nil {
			return nil, err
		}
		shot := base.shot.image()
		for _, part := range parts {
			for y := part.Rect.Min.Y; y < part.Rect.Max.Y; y++ {
				copy(shot.Pix[shot.PixOffset(part.Rect.Min.X, y):][:4*part.Rect.Dx()], part.Pix[part.PixOffset(part.Rect.Min.X, y):])
			}
		}
		r, err := l.compare(ctx, w, w.sides[1].sess, shot, dom, false)
		if err != nil {
			return nil, err
		}
		return state(r, dom, shot), nil
	})
}

// Steady tells whether the parts that p can change still look as in base, with
// patch and without the fix: a page can keep a trace of what was tried before.
func (l *Lab) Steady(ctx context.Context, view int, p *Probe, base *LabState, patch string) (ok bool, err error) {
	w := l.views[view]
	if !w.partial(p, base) {
		return false, nil
	}
	defer l.timings.Start("glance at a page")()
	_, err = l.step(ctx, func(ctx context.Context) (*LabState, error) {
		parts, err := w.parts(ctx, p, patch)
		if err != nil {
			return nil, err
		}
		full := base.shot.image()
		ok = !slices.ContainsFunc(parts, func(part *image.NRGBA) bool { return !sameThere(full, part) })
		return nil, nil
	})
	return ok, err
}

// partial tells whether it pays to take only the parts of a probe.
func (w *labView) partial(p *Probe, base *LabState) bool {
	if _, ok := w.sides[1].sess.(clipper); !ok || p == nil || !p.bound || base == nil || base.shot == nil || base.dom == nil || len(p.spans) > spansMax {
		return false
	}
	total := 0.0
	for _, r := range p.spans {
		total += r.H
	}
	return total > 0 && total <= regional*base.dom.Height
}

func (w *labView) parts(ctx context.Context, p *Probe, css string) (out []*image.NRGBA, err error) {
	if err := w.style(ctx, css); err != nil {
		return nil, err
	}
	for _, r := range p.spans {
		part, err := w.sides[1].sess.(clipper).ScreenshotRect(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, part)
	}
	return out, nil
}

// sameThere compares a part of a picture with the whole one.
func sameThere(full, part *image.NRGBA) bool {
	if !part.Rect.In(full.Rect) {
		return false
	}
	for y := part.Rect.Min.Y; y < part.Rect.Max.Y; y++ {
		if !bytes.Equal(full.Pix[full.PixOffset(part.Rect.Min.X, y):][:4*part.Rect.Dx()], part.Pix[part.PixOffset(part.Rect.Min.X, y):][:4*part.Rect.Dx()]) {
			return false
		}
	}
	return true
}

// Measure compares a page with css applied, and nothing else.
func (l *Lab) Measure(ctx context.Context, view int, css string) (*LabState, error) {
	defer l.timings.Start("measure a page")()
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
		dom, err := w.snapshot(ctx, css)
		if err != nil {
			return nil, err
		}
		if err := w.style(ctx, css); err != nil {
			return nil, err
		}
		shot, err := w.full(ctx)
		if err != nil {
			return nil, err
		}
		c, err := l.compare(ctx, w, w.sides[1].sess, shot, dom, false)
		if err != nil {
			return nil, err
		}
		return state(c, dom, shot), nil
	})
}

// Analyze is Measure that also explains what is still different.
func (l *Lab) Analyze(ctx context.Context, view int, css string) (*LabState, error) {
	if l.views[view].Measured {
		return nil, errors.New("this page is only measured")
	}
	w := l.views[view]
	if s := w.first; s != nil && strings.TrimSpace(css) == "" {
		w.first = nil
		return s, nil
	}
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		s, _, err := l.analyze(ctx, w, css)
		return s, err
	})
}

func (l *Lab) analyze(ctx context.Context, w *labView, css string) (*LabState, *match.Result, error) {
	defer l.timings.Start("analyze a page")()
	if err := w.style(ctx, css); err != nil {
		return nil, nil, err
	}
	tgt := w.sides[1]
	page, shot, err := tgt.sess.Capture(ctx)
	if err != nil {
		return nil, nil, err
	}
	// What moves by itself was found without the CSS, whose own effect is
	// not instability.
	page.Unstable = nil
	tgt.page = page
	w.remember(css, page)
	c, err := l.compare(ctx, w, tgt.sess, shot, page, true)
	if err != nil {
		return nil, nil, err
	}
	w.regions, w.bands = c.Regions, c.Bands
	s := state(c, page, shot)
	if len(c.Regions) == 0 {
		return s, &match.Result{}, nil
	}
	defer l.timings.Start("explain")()
	pairs, out, _, err := l.e.explain(ctx, Request{Options: w.o, Progress: func(string) {}}, w.sides, c, w.pair.ignoredRef)
	if err != nil {
		return nil, nil, err
	}
	s.Findings = out.Findings
	l.red.walk(reflect.ValueOf(&s.Findings).Elem())
	return s, pairs, nil
}

// restMax is the most elements whose rules are read before the reference is
// closed: some 15 ms each.
const restMax = 400

// rest closes the reference. What it was asked and will be asked is kept: the
// elements at every place, and the rules of the elements that differ. When the
// rules of another one are needed the page is visited again. Without a session
// that can do that it stays open.
func (l *Lab) rest(ctx context.Context, w *labView, pairs *match.Result) error {
	ref := w.sides[0]
	s, ok := ref.sess.(stiller)
	if !ok {
		return nil
	}
	// The rules explain a difference. Those of an element that is like its
	// counterpart are not needed; those of one that was not matched can be, and
	// come last because on a large page there are many.
	kept := map[int64]bool{}
	var ids []int64
	keep := func(i int) {
		if n := &ref.page.Nodes[i]; !kept[n.BackendID] && len(ids) < restMax {
			kept[n.BackendID] = true
			ids = append(ids, n.BackendID)
		}
	}
	for _, p := range pairs.Pairs {
		if slices.ContainsFunc(cssdiff.Compare(&ref.page.Nodes[p.Ref], &w.sides[1].page.Nodes[p.Tgt]), func(d model.StyleDiff) bool { return d.Visual }) {
			keep(p.Ref)
		}
	}
	for _, i := range pairs.OnlyRef {
		keep(i)
	}
	for i := range ref.page.Nodes {
		if _, paired := pairs.RefTo[i]; len(pairs.Pairs) > 0 && !paired && ref.page.Nodes[i].Kind == model.KindElement && ref.page.Nodes[i].Visible {
			keep(i)
		}
	}
	t, err := s.Still(ctx, ids)
	if err != nil {
		return err
	}
	ref.sess.Close()
	ref.sess, ref.still = nil, t
	failed := 0
	ref.learn = func(ctx context.Context, ids []int64) (err error) {
		ids = slices.DeleteFunc(ids, func(id int64) bool { return kept[id] })
		if len(ids) == 0 || failed >= 2 {
			return nil
		}
		defer func() {
			if err != nil && ctx.Err() == nil {
				if failed++; failed == 1 {
					w.pair.warnings = append(w.pair.warnings, "Reference: it could not be visited again for the CSS rules of some elements, and their fixes name the element instead of the rule: "+err.Error())
				}
			}
		}()
		defer l.timings.Start("visit the reference again")()
		again, err := l.br.Open(ctx, ref.url, w.o, w.o.Reference)
		if err != nil {
			return err
		}
		defer again.Close()
		if err := t.Learn(ctx, again, ids); err != nil {
			return err
		}
		for _, id := range ids {
			kept[id] = true // or the page does not have it any more
		}
		return nil
	}
	return nil
}

// Fresh loads the target again in a new context, with css from the start. It is
// the last thing to do with a view: the page that was open until now is closed.
func (l *Lab) Fresh(ctx context.Context, view int, css string) (*LabState, error) {
	defer l.timings.Start("fresh a page")()
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
		if s := w.sides[1]; s.sess != nil {
			s.sess.Close()
			s.sess = nil
		}
		sess, err := l.br.Open(ctx, w.Target, w.o, w.o.Target)
		if err != nil {
			return nil, err
		}
		defer sess.Close()
		if strings.TrimSpace(css) != "" {
			if _, err := sess.InjectCSS(ctx, css); err != nil {
				return nil, &CSSError{err}
			}
		}
		shot, err := sess.Screenshot(ctx)
		if err != nil {
			return nil, err
		}
		var dom *model.Page
		if x, ok := sess.(snapshotter); ok {
			if dom, err = x.Snapshot(ctx); err != nil {
				return nil, err
			}
			adopt(dom, w.sides[1].page)
		}
		c, err := l.compare(ctx, w, sess, shot, dom, false)
		if err != nil {
			return nil, err
		}
		return state(c, dom, shot), nil
	})
}
