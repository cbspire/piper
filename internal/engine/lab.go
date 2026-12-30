package engine

import (
	"context"
	"errors"
	"fmt"
	"image"
	"reflect"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/model"
)

// A Lab keeps pairs of pages open to measure stylesheets on them, one after
// the other. The CSS is only in the browser: the site is never changed, and
// everything is gone with Close. It is not safe for concurrent use.
type Lab struct {
	e       *Engine
	br      browser
	red     redactor
	views   []*labView
	release func()
}

// LabView is one page of both sites at one viewport.
type LabView struct {
	Reference, Target string
	Viewport          model.Viewport
}

// LabState is a page of the target with some CSS, compared with the reference.
type LabState struct {
	Similarity    float64
	RawSimilarity float64
	Changed       int
	Compared      int
	Regions       []model.Region
	Mask          *image.Gray // changed pixels, reference coordinates

	Findings []model.Finding // only from Analyze
}

type labView struct {
	LabView
	o       model.Options
	sides   [2]*capturedSide
	pair    *pair
	css     string
	restore func(context.Context) error
	noise   int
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
// itself, whatever the options say.
func (e *Engine) OpenLab(ctx context.Context, views []LabView, o model.Options, progress func(done int)) (lab *Lab, err error) {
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
	l := &Lab{e: e, red: red, release: release}
	defer func() {
		if lab == nil {
			l.Close()
		}
	}()
	if l.br, err = e.launch(ctx, o); err != nil {
		return nil, fmt.Errorf("cannot start Chromium: %w", err)
	}
	for i, v := range views {
		o.Viewport = v.Viewport
		w := &labView{LabView: v, o: o, sides: [2]*capturedSide{{name: "Reference", url: v.Reference}, {name: "Target", url: v.Target}}}
		l.views = append(l.views, w)
		if err := l.open(ctx, w); err != nil {
			return nil, fmt.Errorf("%s at %s: %w", RedactURL(v.Target), v.Viewport.Name, err)
		}
		progress(i + 1)
	}
	return l, nil
}

func (l *Lab) open(ctx context.Context, w *labView) (err error) {
	runCtx, cancel := context.WithTimeout(ctx, w.o.Timeout)
	defer cancel()
	defer func() { err = explainContext(ctx, runCtx, w.o.Timeout, err) }()
	if w.pair, err = l.e.captureBoth(runCtx, l.br, w.sides, w.o, func() {}); err != nil {
		return err
	}
	// The same page twice, without any change: what differs is noise.
	first, err := l.compare(runCtx, w, w.sides[1].sess, w.sides[1].shot, false)
	if err != nil {
		return err
	}
	shot, err := w.sides[1].sess.Screenshot(runCtx)
	if err != nil {
		return err
	}
	second, err := l.compare(runCtx, w, w.sides[1].sess, shot, false)
	if err != nil {
		return err
	}
	w.noise = abs(first.Changed - second.Changed)
	return nil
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

// Browser is the product and version.
func (l *Lab) Browser() string { return l.br.Version() }

func (l *Lab) compare(ctx context.Context, w *labView, sess session, shot *image.NRGBA, study bool) (*imaging.Result, error) {
	v := l.e.verifier(w.sides[0].shot, sess, w.pair.opts, w.pair.ignoredRef, w.pair.ignoredTgt)
	v.opts.SkipStudy = !study
	v.cover(w.pair.same)
	return v.steps.compare(ctx, v.ref, shot, v.opts)
}

func state(c *imaging.Result) *LabState {
	return &LabState{
		Similarity: similarity(c.Changed, c.Compared), RawSimilarity: similarity(c.Raw, c.RawTotal),
		Changed: c.Changed, Compared: c.Compared, Regions: c.Regions, Mask: c.Mask,
	}
}

// style replaces the CSS of a page.
func (w *labView) style(ctx context.Context, css string) error {
	if css == w.css {
		return nil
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

// Measure compares a page with css applied, and nothing else.
func (l *Lab) Measure(ctx context.Context, view int, css string) (*LabState, error) {
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
		if err := w.style(ctx, css); err != nil {
			return nil, err
		}
		shot, err := w.sides[1].sess.Screenshot(ctx)
		if err != nil {
			return nil, err
		}
		c, err := l.compare(ctx, w, w.sides[1].sess, shot, false)
		if err != nil {
			return nil, err
		}
		return state(c), nil
	})
}

// Analyze is Measure that also explains what is still different.
func (l *Lab) Analyze(ctx context.Context, view int, css string) (*LabState, error) {
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
		if err := w.style(ctx, css); err != nil {
			return nil, err
		}
		tgt := w.sides[1]
		page, shot, err := tgt.sess.Capture(ctx)
		if err != nil {
			return nil, err
		}
		// What moves by itself was found without the CSS, whose own effect is
		// not instability.
		page.Unstable = nil
		tgt.page, tgt.shot = page, shot
		c, err := l.compare(ctx, w, tgt.sess, shot, true)
		if err != nil {
			return nil, err
		}
		s := state(c)
		if len(c.Regions) == 0 {
			return s, nil
		}
		_, out, _, err := l.e.explain(ctx, Request{Options: w.o, Progress: func(string) {}}, w.sides, c, w.pair.ignoredRef)
		if err != nil {
			return nil, err
		}
		s.Findings = out.Findings
		l.red.walk(reflect.ValueOf(&s.Findings).Elem())
		return s, nil
	})
}

// Fresh loads the target again in a new context, with css from the start.
func (l *Lab) Fresh(ctx context.Context, view int, css string) (*LabState, error) {
	return l.step(ctx, func(ctx context.Context) (*LabState, error) {
		w := l.views[view]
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
		c, err := l.compare(ctx, w, sess, shot, false)
		if err != nil {
			return nil, err
		}
		return state(c), nil
	})
}
