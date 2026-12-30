package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

var (
	errQueueFull = errors.New("too many comparisons are waiting, try again later")
	errStopping  = errors.New("the server is stopping")
)

// jobs runs comparisons in the background. The engine limits how many browsers
// run at the same time; this limits how many can wait.
type jobs struct {
	engine service.Engine
	store  *store.Store
	limit  int
	log    *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	pending int
	stopped bool
	running map[string]context.CancelFunc
}

func newJobs(e service.Engine, s *store.Store, limit int, log *slog.Logger) *jobs {
	ctx, cancel := context.WithCancel(context.Background())
	return &jobs{engine: e, store: s, limit: limit, log: log, ctx: ctx, cancel: cancel, running: map[string]context.CancelFunc{}}
}

// reserve takes n places in the queue, all or none.
func (j *jobs) reserve(n int) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopped {
		return errStopping
	}
	if j.pending+n > j.limit {
		return errQueueFull
	}
	j.pending += n
	j.wg.Add(n)
	return nil
}

func (j *jobs) release(n int) {
	j.mu.Lock()
	j.pending -= n
	j.mu.Unlock()
	for range n {
		j.wg.Done()
	}
}

// compare runs a comparison whose record exists and whose place is reserved.
func (j *jobs) compare(r engine.Request) {
	j.start(r.ID, func(ctx context.Context) { service.Run(ctx, j.engine, j.store, r, j.log) })
}

// verify tries the fixes of a comparison after BeginVerification.
func (j *jobs) verify(q service.Verification) {
	j.start(q.ID, func(ctx context.Context) {
		if _, _, err := service.VerifyBegun(ctx, j.engine, j.store, q); err != nil && ctx.Err() == nil {
			j.log.Warn("verification failed", "id", q.ID, "error", err)
		}
	})
}

func (j *jobs) start(id string, run func(context.Context)) {
	ctx, cancel := context.WithCancel(j.ctx)
	j.mu.Lock()
	j.running[id] = cancel
	j.mu.Unlock()
	go func() {
		defer j.release(1)
		defer cancel()
		defer func() {
			j.mu.Lock()
			delete(j.running, id)
			j.mu.Unlock()
		}()
		run(ctx)
	}()
}

// stopOne cancels a comparison and tells whether it runs here.
func (j *jobs) stopOne(id string) bool {
	j.mu.Lock()
	cancel, ok := j.running[id]
	j.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

func (j *jobs) stop() {
	j.mu.Lock()
	j.stopped = true
	j.mu.Unlock()
	j.cancel()
}

func (j *jobs) wait(ctx context.Context) {
	done := make(chan struct{})
	go func() { j.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		j.log.Warn("some comparisons did not stop in time")
	}
}
