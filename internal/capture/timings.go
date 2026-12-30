package capture

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// Timing is how long one kind of work took. Kinds that run at the same time add
// up to more than what passed on the clock.
type Timing struct {
	Name  string
	Count int
	Total time.Duration
}

// Timings adds up work by name. The zero value is ready.
type Timings struct {
	mu   sync.Mutex
	seen map[string]*Timing
}

// Start returns the function that ends a measurement.
func (t *Timings) Start(name string) (done func()) {
	from := time.Now()
	return func() {
		took := time.Since(from)
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.seen == nil {
			t.seen = map[string]*Timing{}
		}
		x := t.seen[name]
		if x == nil {
			x = &Timing{Name: name}
			t.seen[name] = x
		}
		x.Count++
		x.Total += took
	}
}

// List has the longest first.
func (t *Timings) List() []Timing {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Timing, 0, len(t.seen))
	for _, x := range t.seen {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b Timing) int { return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name)) })
	return out
}
