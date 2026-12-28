package breaker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var ErrOpen = errors.New("push circuit open")

const (
	closed = "closed"
	open   = "open"
	half   = "half-open"
)

type Breaker struct {
	mu                            sync.Mutex
	now                           func() time.Time
	state                         string
	generation                    uint64
	failures, successes, inFlight int
	limit, probes                 int
	pause                         time.Duration
	until                         time.Time
	changes                       metric.Int64Counter
}

func New(limit, probes int, pause time.Duration, now func() time.Time, meter metric.Meter) (*Breaker, error) {
	changes, err := meter.Int64Counter("tripgo.breaker.transitions")
	if err != nil {
		return nil, fmt.Errorf("breaker counter: %w", err)
	}
	return &Breaker{state: closed, limit: limit, probes: probes, pause: pause, now: now, changes: changes}, nil
}

func (b *Breaker) transition(ctx context.Context, state string) {
	b.state = state
	b.generation++
	b.failures, b.successes, b.inFlight = 0, 0, 0
	if state == open {
		b.until = b.now().Add(b.pause)
	}
	b.changes.Add(ctx, 1, metric.WithAttributes(attribute.String("state", state)))
}

func (b *Breaker) Allow(ctx context.Context) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == open {
		if b.now().Before(b.until) {
			return 0, ErrOpen
		}
		b.transition(ctx, half)
	}
	if b.state == half {
		if b.inFlight+b.successes >= b.probes {
			return 0, ErrOpen
		}
		b.inFlight++
	}
	return b.generation, nil
}

func (b *Breaker) Done(ctx context.Context, generation uint64, failed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.generation {
		return
	}
	if b.state == half {
		b.inFlight--
		b.successes++
		if failed {
			b.transition(ctx, open)
		} else if b.successes >= b.probes {
			b.transition(ctx, closed)
		}
		return
	}
	if !failed {
		b.failures = 0
		return
	}
	b.failures++
	if b.failures >= b.limit {
		b.transition(ctx, open)
	}
}

func (b *Breaker) Cancel(generation uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation == b.generation && b.state == half {
		b.inFlight--
	}
}

func (b *Breaker) Current(generation uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return generation == b.generation
}
