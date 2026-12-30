package remediate

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// Request asks for a patch.
type Request struct {
	ID                string
	Reference, Target string
	Pages             []string // more paths of both sites
	ValidatePages     []string // paths where a patch must not do harm, and that suggest nothing
	Viewports         []model.Viewport
	Options           model.Options // the viewport and the verification are not used
	MaxIterations     int           // 0 for the default
	Concurrency       int           // pages at the same time, 0 for the default
	Progress          func(string)
}

// Runner is Run with its engine. The interfaces take one, so that their tests
// need no browser.
type Runner func(ctx context.Context, q Request) (*Log, error)

// views lists what is opened, the page of the two URLs first.
func (q *Request) views() (pages []*Page, open []engine.LabView, err error) {
	seen := map[string]bool{}
	add := func(path string, validate bool) error {
		ref, tgt := q.Reference, q.Target
		if path != "" {
			// Only a path: another host was not asked for.
			if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n\t") {
				return fmt.Errorf("page %q: it must be a path that starts with /", path)
			}
			for _, u := range []*string{&ref, &tgt} {
				base, err := url.Parse(*u)
				if err != nil {
					return errors.New("not a valid URL")
				}
				p, err := url.Parse(path)
				if err != nil || p.Host != "" || p.Scheme != "" {
					return fmt.Errorf("page %q: not a valid path", path)
				}
				base.Path, base.RawPath, base.RawQuery, base.Fragment = p.Path, p.RawPath, p.RawQuery, p.Fragment
				*u = base.String()
			}
		}
		if seen[tgt] {
			return nil
		}
		seen[tgt] = true
		name := path
		if u, err := url.Parse(engine.RedactURL(tgt)); err == nil {
			name = u.EscapedPath()
			if name == "" {
				name = "/"
			}
			if u.RawQuery != "" {
				name += "?" + u.RawQuery
			}
		}
		for _, v := range q.Viewports {
			pages = append(pages, &Page{Path: name, Reference: engine.RedactURL(ref), Target: engine.RedactURL(tgt), Viewport: v, Validate: validate})
			open = append(open, engine.LabView{Reference: ref, Target: tgt, Viewport: v, Measured: validate})
		}
		return nil
	}
	if err := errors.Join(engine.ValidateURL(q.Reference), engine.ValidateURL(q.Target)); err != nil {
		return nil, nil, err
	}
	if err := add("", false); err != nil {
		return nil, nil, err
	}
	for _, p := range q.Pages {
		if err := add(p, false); err != nil {
			return nil, nil, err
		}
	}
	for _, p := range q.ValidatePages {
		if err := add(p, true); err != nil {
			return nil, nil, err
		}
	}
	return pages, open, nil
}

// Validate checks a request before a browser starts.
func (q *Request) Validate() error {
	if len(q.Viewports) == 0 {
		return errors.New("at least one viewport")
	}
	if q.MaxIterations < 0 || q.MaxIterations > MaxIterations {
		return fmt.Errorf("the iterations must be between 1 and %d", MaxIterations)
	}
	if q.Concurrency < 0 || q.Concurrency > MaxConcurrency {
		return fmt.Errorf("the concurrency must be between 1 and %d", MaxConcurrency)
	}
	_, open, err := q.views()
	if err != nil {
		return err
	}
	if len(open) > engine.MaxLabViews {
		return fmt.Errorf("%d pages, counting each viewport: at most %d", len(open), engine.MaxLabViews)
	}
	for _, v := range q.Viewports {
		o := q.Options
		o.Viewport = v
		if err := engine.ValidateOptions(o); err != nil {
			return err
		}
	}
	return nil
}

// With returns the runner of an engine.
func With(e *engine.Engine, version string) Runner {
	return func(ctx context.Context, q Request) (*Log, error) {
		if err := q.Validate(); err != nil {
			return nil, err
		}
		if q.Progress == nil {
			q.Progress = func(string) {}
		}
		pages, open, err := q.views()
		if err != nil {
			return nil, err
		}
		if q.Concurrency == 0 {
			q.Concurrency = DefaultConcurrency
		}
		q.Progress("loading the pages")
		lab, err := e.OpenLab(ctx, open, q.Options, q.Concurrency, func(done int) { q.Progress(fmt.Sprintf("loaded %d of %d", done, len(open))) })
		if err != nil {
			return nil, err
		}
		defer lab.Close()
		for i, p := range pages {
			p.Warnings = lab.Warnings(i)
		}
		log, err := Loop(ctx, lab, pages, q.MaxIterations, q.Concurrency, q.Progress)
		if err != nil {
			return nil, err
		}
		for i, p := range pages {
			p.Warnings = lab.Warnings(i) // some come later
		}
		log.ID, log.Tool, log.Browser = q.ID, "piper "+version, lab.Browser()
		log.Timings = lab.Timings()
		return log, nil
	}
}

// Loop runs on pages that are open, workers of them at the same time.
func Loop(ctx context.Context, lab Lab, pages []*Page, limit, workers int, progress func(string)) (*Log, error) {
	if limit == 0 {
		limit = DefaultIterations
	}
	if progress == nil {
		progress = func(string) {}
	}
	l := &loop{lab: lab, limit: limit, workers: workers, progress: progress, log: &Log{
		Schema: Schema, CreatedAt: time.Now().UTC(), Limit: limit, Pages: pages, Iterations: []*Iteration{}, Skipped: []Skipped{}}}
	for _, step := range []func(context.Context) error{l.run, l.prune, l.finish} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	return l.log, nil
}

// Shown returns the two URLs without their secrets.
func (q *Request) Shown() (reference, target string) {
	return engine.RedactURL(q.Reference), engine.RedactURL(q.Target)
}
