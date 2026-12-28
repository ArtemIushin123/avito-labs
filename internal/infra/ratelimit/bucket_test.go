package ratelimit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"

	clocks "github.com/ArtemIushin123/template/internal/infra/clock"
)

func TestBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, err := New(10, 5, clocks.Clock{}, noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var passed atomic.Int32
		for range 100 {
			wg.Go(func() {
				if b.take() == 0 {
					passed.Add(1)
				}
			})
		}
		wg.Wait()
		if passed.Load() != 5 {
			t.Fatal(passed.Load())
		}
		start := time.Now()
		for range 10 {
			if err := b.Wait(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if time.Since(start) != time.Second {
			t.Fatal(time.Since(start))
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- b.Wait(ctx) }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		ctx2, stop := context.WithTimeout(t.Context(), time.Millisecond)
		defer stop()
		if err := b.Wait(ctx2); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}
