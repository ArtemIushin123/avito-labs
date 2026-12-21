package ratelimit

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type clock interface {
	Now() time.Time
	Wait(context.Context, time.Duration) error
}

type Bucket struct {
	mu                 sync.Mutex
	clock              clock
	last               time.Time
	tokens, burst, rps float64
	decisions          metric.Int64Counter
}

func New(rps, burst int, c clock, meter metric.Meter) (*Bucket, error) {
	decisions, err := meter.Int64Counter("tripgo.ratelimit.decisions")
	if err != nil {
		return nil, fmt.Errorf("rate counter: %w", err)
	}
	return &Bucket{clock: c, last: c.Now(), tokens: float64(burst), burst: float64(burst), rps: float64(rps), decisions: decisions}, nil
}

func (b *Bucket) take() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	b.tokens = math.Min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rps)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return 0
	}
	return time.Duration(math.Ceil((1 - b.tokens) * float64(time.Second) / b.rps))
}

func (b *Bucket) Wait(ctx context.Context) error {
	for first := true; ; first = false {
		if err := ctx.Err(); err != nil {
			return err
		}
		delay := b.take()
		if first {
			result := "allowed"
			if delay > 0 {
				result = "throttled"
			}
			b.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", "push"), attribute.String("result", result)))
		}
		if delay == 0 {
			return nil
		}
		if err := b.clock.Wait(ctx, delay); err != nil {
			return err
		}
	}
}
