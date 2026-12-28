package push

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/ArtemIushin123/template/internal/infra/breaker"
	"github.com/ArtemIushin123/template/internal/infra/clock"
	"github.com/ArtemIushin123/template/internal/infra/ratelimit"
	"github.com/ArtemIushin123/template/internal/infra/retry"
)

func TestPushRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := clock.Clock{}
		meter := noop.NewMeterProvider().Meter("test")
		r, err := retry.New(retry.Policy{Attempts: 3, Initial: time.Millisecond, Max: time.Second, Multiplier: 2}, c, "push", meter)
		if err != nil {
			t.Fatal(err)
		}
		bucket, err := ratelimit.New(1, 1, c, meter)
		if err != nil {
			t.Fatal(err)
		}
		cb, err := breaker.New(4, 1, time.Second, c.Now, meter)
		if err != nil {
			t.Fatal(err)
		}
		p := Protection{Retry: r, Bucket: bucket, Breaker: cb, Now: c.Now}
		start := c.Now()
		calls := 0
		headers := func() metadata.MD { return metadata.Pairs("retry-after", "3") }
		err = p.do(t.Context(), func(context.Context) error {
			calls++
			switch calls {
			case 1:
				return status.Error(codes.ResourceExhausted, "throttle")
			case 2:
				return status.Error(codes.Unavailable, "unavailable")
			default:
				return nil
			}
		}, headers)
		if err != nil || calls != 3 || c.Now().Sub(start) != 4*time.Second {
			t.Fatalf("calls=%d duration=%s err=%v", calls, c.Now().Sub(start), err)
		}
		err = p.do(t.Context(), func(context.Context) error { calls++; return status.Error(codes.InvalidArgument, "bad request") }, headers)
		if calls != 4 || status.Code(err) != codes.InvalidArgument {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
}
