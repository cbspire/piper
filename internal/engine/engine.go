// Package engine runs a comparison from two URLs to a report. The command
// line, the web server and the MCP server all use it.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"image"
	"runtime"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/analyze"
	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// Config of an Engine.
type Config struct {
	ChromePath    string
	NoSandbox     bool
	AllowInternal []string // hosts every comparison can reach
	Concurrency   int      // browsers at the same time, default 2
	MaxPixels     int
	Version       string
}

// Request is one comparison.
type Request struct {
	ID        string // generated when empty
	Group     string
	Reference string
	Target    string
	Options   model.Options
	Progress  func(stage string) // may be nil; "queued", "capturing", "comparing", "analyzing", "verifying"
}

// Result is a report with its images, not yet stored.
type Result struct {
	Report   *model.Report
	Images   map[string]image.Image // by artifact name
	Ref, Tgt *model.Page
}

// browser and session are the parts of the capture package the pipeline uses.
type browser interface {
	Version() string
	Open(ctx context.Context, url string, o model.Options, cred model.Credentials) (session, error)
	Close() error
}

type session interface {
	Capture(ctx context.Context) (*model.Page, *image.NRGBA, error)
	Screenshot(ctx context.Context) (*image.NRGBA, error)
	Rects(ctx context.Context, selector string) ([]model.Rect, error)
	HitTest(ctx context.Context, points []point) ([][]int64, error)
	Rules(ctx context.Context, backendID int64, properties []string) ([]model.Rule, error)
	InjectCSS(ctx context.Context, css string) (func(context.Context) error, error)
	Close() error
}

// oracle answers about the last capture of a page.
type oracle interface {
	HitTest(ctx context.Context, points []point) ([][]int64, error)
	Rules(ctx context.Context, backendID int64, properties []string) ([]model.Rule, error)
}

// still is a page that was closed. Learn reads the rules of more nodes from
// another visit.
type still interface {
	oracle
	Learn(ctx context.Context, s session, ids []int64) error
}

type stiller interface {
	Still(ctx context.Context, ids []int64) (still, error)
}

type compareFunc func(ctx context.Context, ref, tgt image.Image, o imaging.Options) (*imaging.Result, error)

// steps are the stages of the pipeline, replaced by fakes in the unit tests.
type steps struct {
	launch       func(ctx context.Context, c capture.Config) (browser, error)
	compare      compareFunc
	countChanged func(ref, tgt image.Image, refRect, tgtRect image.Rectangle, o imaging.Options) int
	match        func(ref, tgt *model.Page, s match.Scope) *match.Result
	analyze      func(in analyze.Input) *analyze.Output
	attachRules  func(f *model.Finding, ref, tgt []model.Rule)
	apply        func(f *model.Finding, v model.Verification)
	settle       time.Duration // pause before a second look at a page that did not restore
}

type realBrowser struct{ *capture.Browser }

func (b realBrowser) Open(ctx context.Context, url string, o model.Options, cred model.Credentials) (session, error) {
	s, err := b.Browser.Open(ctx, url, o, cred)
	if err != nil {
		return nil, err
	}
	return realSession{s}, nil
}

type realSession struct{ *capture.Session }

func (s realSession) HitTest(ctx context.Context, points []point) ([][]int64, error) {
	ps := make([]capture.Point, len(points))
	for i, p := range points {
		ps[i] = capture.Point(p)
	}
	return s.Session.HitTest(ctx, ps)
}

// Still keeps what a page answers, to close it.
func (s realSession) Still(ctx context.Context, ids []int64) (still, error) {
	t, err := s.Session.Still(ctx, ids)
	if err != nil {
		return nil, err
	}
	return realStill{t}, nil
}

type realStill struct{ *capture.Still }

func (t realStill) HitTest(ctx context.Context, points []point) ([][]int64, error) {
	ps := make([]capture.Point, len(points))
	for i, p := range points {
		ps[i] = capture.Point(p)
	}
	return t.Still.HitTest(ctx, ps)
}

func (t realStill) Learn(ctx context.Context, s session, ids []int64) error {
	return t.Still.Learn(ctx, s.(realSession).Session, ids)
}

func realSteps() steps {
	return steps{
		launch: func(ctx context.Context, c capture.Config) (browser, error) {
			b, err := capture.Launch(ctx, c)
			if err != nil {
				return nil, err
			}
			return realBrowser{b}, nil
		},
		compare:      imaging.Compare,
		countChanged: imaging.CountChanged,
		match:        match.Within,
		analyze:      analyze.Run,
		attachRules:  analyze.AttachRules,
		apply:        analyze.ApplyVerification,
		settle:       250 * time.Millisecond,
	}
}

// Engine is safe for concurrent use.
type Engine struct {
	cfg   Config
	slots chan struct{}
	steps steps
}

// New returns an engine. It does not start a browser.
func New(c Config) *Engine {
	if c.Concurrency <= 0 {
		c.Concurrency = 2
	}
	return &Engine{cfg: c, slots: make(chan struct{}, c.Concurrency), steps: realSteps()}
}

// NewID returns a random identifier for a comparison or a group.
func NewID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails since Go 1.24
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
}

// acquire waits for a free browser slot, or for ctx.
func (e *Engine) acquire(ctx context.Context) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case e.slots <- struct{}{}:
		return func() { <-e.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// launch starts a browser that can reach the hosts of the configuration and
// those of the request.
func (e *Engine) launch(ctx context.Context, o model.Options) (browser, error) {
	allow := append(append([]string{}, e.cfg.AllowInternal...), o.AllowInternal...)
	return e.steps.launch(ctx, capture.Config{
		ExecPath: e.cfg.ChromePath, NoSandbox: e.cfg.NoSandbox, MaxPixels: e.cfg.MaxPixels, AllowInternal: allow,
	})
}

// recovered turns a panic into an error. It must be deferred directly.
func recovered(err *error) {
	p := recover()
	if p == nil {
		return
	}
	// The innermost frame outside the runtime says where it happened without
	// putting a whole stack in front of the user.
	where := ""
	pc := make([]uintptr, 16)
	frames := runtime.CallersFrames(pc[:runtime.Callers(3, pc)])
	for {
		f, more := frames.Next()
		if f.Function != "" && !strings.HasPrefix(f.Function, "runtime.") {
			where = fmt.Sprintf(" in %s:%d", f.Function[strings.LastIndex(f.Function, "/")+1:], f.Line)
			break
		}
		if !more {
			break
		}
	}
	*err = fmt.Errorf("internal error%s: %v", where, p)
}

// both runs one function per side and waits for the two. The first failure
// cancels the other side and is the one returned.
func both(ctx context.Context, f func(ctx context.Context, side int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	for side := range 2 {
		go func() {
			var err error
			defer func() { errs <- err }()
			defer recovered(&err)
			err = f(ctx, side)
		}()
	}
	var first error
	for range 2 {
		if err := <-errs; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	return first
}

// explainContext replaces the errors caused by our own deadline or by the
// caller with one that says so.
func explainContext(parent, ctx context.Context, timeout time.Duration, err error) error {
	switch {
	case err == nil:
		return nil
	case parent.Err() != nil:
		return parent.Err()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("the comparison did not finish in %s: %w", timeout, context.DeadlineExceeded)
	}
	return err
}
