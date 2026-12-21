package retry

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type clock interface {
	Wait(context.Context, time.Duration) error
}

type Policy struct {
	Attempts           int
	Initial, Max       time.Duration
	Multiplier, Jitter float64
}

func (p Policy) Delay(attempt int) time.Duration {
	// #nosec G404
	factor := 1 + p.Jitter*(2*rand.Float64()-1)
	base := math.Min(float64(p.Max), float64(p.Initial)*math.Pow(p.Multiplier, float64(attempt)))
	if d := base * factor; d < float64(p.Max) {
		return time.Duration(d)
	}
	return p.Max
}

type Retry struct {
	policy    Policy
	clock     clock
	operation string
	total     metric.Int64Counter
}

func New(p Policy, c clock, operation string, meter metric.Meter) (*Retry, error) {
	total, err := meter.Int64Counter("tripgo.retry.attempts")
	if err != nil {
		return nil, fmt.Errorf("retry counter: %w", err)
	}
	return &Retry{policy: p, clock: c, operation: operation, total: total}, nil
}

func (r *Retry) count(ctx context.Context, outcome string) {
	r.total.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", r.operation), attribute.String("outcome", outcome)))
}

type Classify func(error) (time.Duration, bool)

func (r *Retry) Do(ctx context.Context, call func(context.Context) error, classify Classify) error {
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > 0 {
			r.count(ctx, "retry")
		}
		err := call(ctx)
		if err == nil {
			r.count(ctx, "success")
			return nil
		}
		delay, again := classify(err)
		if !again {
			return err
		}
		if n+1 >= r.policy.Attempts || ctx.Err() != nil {
			r.count(ctx, "exhausted")
			return err
		}
		if delay < 0 {
			delay = r.policy.Delay(n)
		}
		if err := r.clock.Wait(ctx, delay); err != nil {
			r.count(ctx, "exhausted")
			return err
		}
	}
}
