package remediate

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

// slowLab answers in another order than it is asked, and counts what runs at
// the same time.
type slowLab struct {
	*fakeLab
	mu        sync.Mutex
	now, most atomic.Int32
	fail      int // view whose measurements fail, from 1
}

func (l *slowLab) wait(ctx context.Context, view int) error {
	n := l.now.Add(1)
	defer l.now.Add(-1)
	for m := l.most.Load(); n > m && !l.most.CompareAndSwap(m, n); m = l.most.Load() {
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(7-view) * time.Millisecond):
	}
	if view+1 == l.fail {
		return errors.New("the page is gone")
	}
	return nil
}

func (l *slowLab) Analyze(ctx context.Context, view int, css string) (*engine.LabState, error) {
	if err := l.wait(ctx, view); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fakeLab.Analyze(ctx, view, css)
}

func (l *slowLab) Measure(ctx context.Context, view int, css string) (*engine.LabState, error) {
	if err := l.wait(ctx, view); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fakeLab.Measure(ctx, view, css)
}

func (l *slowLab) Fresh(ctx context.Context, view int, css string) (*engine.LabState, error) {
	return l.Measure(ctx, view, css)
}

// The number of pages at the same time changes nothing but the time.
func TestSameResultWithAnyConcurrency(t *testing.T) {
	run := func(workers, fail int) (string, int32, error) {
		var pages []fakePage
		for i := range 6 {
			p := fakePage{defects: []defect{at(0, 20+i, ".a", finding("a", 1, safe(".a", ".a { width: 1px; }"))), at(40, 50, ".b", finding("b", 1, safe(".b", ".b { width: 1px; }")))}}
			if i == 4 {
				p.harms = []harm{{rows: [2]int{70, 80}, css: ".b"}}
			}
			pages = append(pages, p)
		}
		lab := &slowLab{fakeLab: &fakeLab{pages: pages}, fail: fail}
		log, err := Loop(t.Context(), lab, pagesOf(6), 0, workers, nil)
		if err != nil {
			return "", lab.most.Load(), err
		}
		log.CreatedAt, log.Measurements = time.Time{}, 0 // a batch can measure more than it needs
		b, err := json.Marshal(log)
		return string(b), lab.most.Load(), err
	}
	want, most, err := run(1, 0)
	if err != nil || most != 1 || !strings.Contains(want, `"accepted":true`) || !strings.Contains(want, `"accepted":false`) {
		t.Fatal(most, err, want)
	}
	for _, workers := range []int{2, 3, 6} {
		got, most, err := run(workers, 0)
		if err != nil || got != want {
			t.Errorf("%d workers: %v\n%s\n%s", workers, err, got, want)
		}
		if most != int32(workers) {
			t.Errorf("%d pages at the same time, want %d", most, workers)
		}
		if _, _, err := run(workers, 3); err == nil || !strings.Contains(err.Error(), "gone") {
			t.Errorf("%d workers: the error is %v", workers, err)
		}
	}
}

// A part of a page can refuse a fix. Keeping one takes the whole page, and so
// does a page that is not as it was.
func TestPartOfAPageOnlyRefuses(t *testing.T) {
	good, bad := safe(".g", ".g { width: 1px; }"), safe(".b", ".b { width: 1px; }")
	lab := &fakeLab{pages: []fakePage{{
		defects: []defect{at(0, 30, ".g", finding("g", 1, good)), at(40, 50, ".never", finding("b", 1, bad))},
		harms:   []harm{{rows: [2]int{60, 80}, css: ".g"}},
	}}}
	// The part shows an improvement for both. Only the whole page shows the harm.
	lab.glance = func(_ int, css string) *engine.LabState {
		return &engine.LabState{Compared: 10000, Changed: 1000, Mask: engine.NewMask(image.NewGray(image.Rect(0, 0, 100, 100)))}
	}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "no "+good.CSS, "no "+bad.CSS)
	if log.Glances != 0 || log.Iterations[0].Pages[0].Partial {
		t.Errorf("%+v", log.Iterations[0].Pages[0])
	}

	// And now it shows no effect: that is enough.
	lab.glance = func(view int, css string) *engine.LabState { return lab.state(view, "", false) }
	log = runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "no "+good.CSS, "no "+bad.CSS)
	if log.Glances != 2 || !log.Iterations[0].Pages[0].Partial {
		t.Errorf("%d refusals from a part", log.Glances)
	}

	// It looks worse, but the page kept a trace of something: measure all of it.
	lab.glance = func(int, string) *engine.LabState {
		m := image.NewGray(image.Rect(0, 0, 100, 100))
		for i := range m.Pix {
			m.Pix[i] = 255
		}
		return &engine.LabState{Compared: 10000, Changed: 10000, Mask: engine.NewMask(m)}
	}
	lab.stuck = true
	if log = runLoop(t, lab, pagesOf(1), 0); log.Glances != 0 {
		t.Errorf("%d refusals from a part of a page that changed", log.Glances)
	}
}

func TestConcurrencyLimits(t *testing.T) {
	q := Request{Reference: "https://reference.example/", Target: "https://target.example/", Viewports: []model.Viewport{model.Desktop}, Options: model.DefaultOptions()}
	for n, ok := range map[int]bool{-1: false, 0: true, 1: true, MaxConcurrency: true, MaxConcurrency + 1: false} {
		q.Concurrency = n
		if err := q.Validate(); (err == nil) != ok {
			t.Errorf("%d: %v", n, err)
		}
	}
}
