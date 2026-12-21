package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/ArtemIushin123/template/internal/infra/retry"
)

type Worker struct {
	repo      repository
	tx        transactions
	pub       publisher
	policy    retry.Policy
	pending   metric.Int64Gauge
	age       metric.Float64Histogram
	published metric.Int64Counter
	cancel    context.CancelFunc
	done      chan struct{}
}

func New(repo repository, tx transactions, pub publisher, policy retry.Policy, meter metric.Meter) (*Worker, error) {
	pending, err := meter.Int64Gauge("tripgo.outbox.pending")
	if err != nil {
		return nil, fmt.Errorf("outbox pending: %w", err)
	}
	age, err := meter.Float64Histogram("tripgo.outbox.age", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("outbox age: %w", err)
	}
	published, err := meter.Int64Counter("tripgo.outbox.published")
	if err != nil {
		return nil, fmt.Errorf("outbox published: %w", err)
	}
	return &Worker{repo: repo, tx: tx, pub: pub, policy: policy, pending: pending, age: age, published: published, done: make(chan struct{})}, nil
}

func (w *Worker) Poll(ctx context.Context, limit int) error {
	count, age, err := w.repo.Pending(ctx)
	if err != nil {
		return fmt.Errorf("outbox backlog: %w", err)
	}
	w.pending.Record(ctx, count)
	if count == 0 {
		return nil
	}
	w.age.Record(ctx, age)
	return w.tx.Do(ctx, func(ctx context.Context) error {
		events, err := w.repo.LockBatch(ctx, limit)
		if err != nil {
			return fmt.Errorf("lock outbox: %w", err)
		}
		for _, e := range events {
			if err := ctx.Err(); err != nil {
				return err
			}
			failure := w.pub.PublishEvent(ctx, e)
			result := "ok"
			var delay time.Duration
			if failure != nil {
				result = "error"
				delay = w.policy.Delay(e.Attempts)
			}
			w.published.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
			if err := w.repo.RecordDelivery(ctx, e, failure, delay); err != nil {
				return fmt.Errorf("record delivery %s: %w", e.ID, err)
			}
		}
		return nil
	})
}

func (w *Worker) Start(parent context.Context, c clock, interval time.Duration, limit int, logger *slog.Logger) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	go func() {
		defer close(w.done)
		defer cancel()
		for c.Wait(ctx, interval) == nil {
			if err := w.Poll(ctx, limit); err != nil && ctx.Err() == nil {
				logger.ErrorContext(ctx, "outbox poll failed", "error", err)
			}
		}
	}()
}

func (w *Worker) Shutdown(ctx context.Context) error {
	w.cancel()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
