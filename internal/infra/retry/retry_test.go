package retry

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"

	clocks "github.com/ArtemIushin123/template/internal/infra/clock"
)

func TestBackoff(t *testing.T) {
	p := Policy{Initial: 100 * time.Millisecond, Multiplier: 2, Max: 500 * time.Millisecond}
	for n, ms := range []time.Duration{100, 200, 400, 500, 500} {
		if d := p.Delay(n); d != ms*time.Millisecond {
			t.Fatalf("delay %d: %s", n, d)
		}
	}
	p.Jitter = .2
	for range 100 {
		if d := p.Delay(1); d < 160*time.Millisecond || d > 240*time.Millisecond || p.Delay(99) > p.Max {
			t.Fatal(d)
		}
	}
}

func TestAttempts(t *testing.T) {
	for _, tc := range []struct {
		name                string
		again               bool
		delay, budget, want time.Duration
		calls, success      int
	}{
		{"permanent", false, -1, 10, 0, 1, 0},
		{"exhausted", true, -1, 10, 3, 3, 0},
		{"retry-after", true, 4, 10, 4, 2, 2},
		{"deadline", true, 4, 2, 2, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, err := New(Policy{Attempts: 3, Initial: time.Second, Multiplier: 2, Max: 2 * time.Second}, clocks.Clock{}, "test", noop.NewMeterProvider().Meter("test"))
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), tc.budget*time.Second)
				defer cancel()
				calls := 0
				err = r.Do(ctx, func(context.Context) error {
					calls++
					if tc.success == calls {
						return nil
					}
					return errors.New("failure")
				}, func(error) (time.Duration, bool) { return tc.delay * time.Second, tc.again })
				if calls != tc.calls || time.Since(start) != tc.want*time.Second || (err == nil) != (tc.success > 0) {
					t.Fatalf("calls=%d elapsed=%v err=%v", calls, time.Since(start), err)
				}
			})
		})
	}
}

func TestCancelBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		r, err := New(Policy{Attempts: 2, Initial: time.Hour, Max: time.Hour, Multiplier: 2}, clocks.Clock{}, "test", noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			done <- r.Do(ctx, func(context.Context) error { return errors.New("failure") }, func(error) (time.Duration, bool) { return -1, true })
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
