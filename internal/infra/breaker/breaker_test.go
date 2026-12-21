package breaker

import (
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
)

func TestTransitions(t *testing.T) {
	now := time.Unix(0, 0)
	b, err := New(2, 2, time.Second, func() time.Time { return now }, noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	call := func(failed bool) {
		t.Helper()
		g, err := b.Allow(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		b.Done(t.Context(), g, failed)
	}
	blocked := func() {
		t.Helper()
		if _, err := b.Allow(t.Context()); !errors.Is(err, ErrOpen) {
			t.Fatal("expected open")
		}
	}
	call(true)
	call(true)
	blocked()
	now = now.Add(time.Second)
	call(true)
	blocked()
	now = now.Add(time.Second)
	call(false)
	if b.state != half {
		t.Fatal(b.state)
	}
	call(false)
	if b.state != closed {
		t.Fatal(b.state)
	}
}
