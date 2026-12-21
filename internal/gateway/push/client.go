package push

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/ArtemIushin123/template/internal/generated/push/v1"
	"github.com/ArtemIushin123/template/internal/infra/breaker"
	"github.com/ArtemIushin123/template/internal/infra/ratelimit"
	"github.com/ArtemIushin123/template/internal/infra/retry"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	"github.com/ArtemIushin123/template/internal/model"
)

type Client struct {
	protection *Protection
	conn       *grpc.ClientConn
	push       pushv1.PushServiceClient
	timeout    time.Duration
	events     *telemetry.PositionRequests
	duration   metric.Float64Histogram
}

func New(addr string, timeout time.Duration, events *telemetry.PositionRequests, meter metric.Meter, protection *Protection) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5))
	if err != nil {
		return nil, fmt.Errorf("create grpc client duration histogram: %w", err)
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithMeterProvider(noop.NewMeterProvider()))),
	)
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}
	return &Client{
		protection: protection, conn: conn, push: pushv1.NewPushServiceClient(conn), timeout: timeout,
		events: events, duration: duration,
	}, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) RequestPosition(ctx context.Context, trip model.StaleTrip) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	requestID := uuid.NewString()
	started := time.Now()
	req := &pushv1.SendPushRequest{
		RequestId:   requestID,
		RecipientId: trip.DriverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": trip.TripID.String()},
	}
	var headers, trailers metadata.MD
	send := func(ctx context.Context) error {
		headers, trailers = nil, nil
		start := time.Now()
		_, err := c.push.SendPush(ctx, req, grpc.Header(&headers), grpc.Trailer(&trailers))
		elapsed := time.Since(start)
		c.duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))
		return err
	}
	var err error
	if c.protection == nil {
		err = send(ctx)
	} else {
		err = c.protection.do(ctx, send, func() metadata.MD { return metadata.Join(headers, trailers) })
	}
	if err == context.Canceled || err == context.DeadlineExceeded {
		err = status.FromContextError(err).Err()
	}
	c.events.Finished(ctx, requestID, time.Since(started), err)
	if err != nil {
		return fmt.Errorf("send position push: %w", err)
	}
	return nil
}

type Protection struct {
	Retry   *retry.Retry
	Bucket  *ratelimit.Bucket
	Breaker *breaker.Breaker
	Now     func() time.Time
}

func (p Protection) do(ctx context.Context, send func(context.Context) error, metadataForCall func() metadata.MD) error {
	return p.Retry.Do(ctx, func(ctx context.Context) error {
		generation, err := p.Breaker.Allow(ctx)
		if err != nil {
			return err
		}
		if err = p.Bucket.Wait(ctx); err != nil {
			p.Breaker.Cancel(generation)
			return err
		}
		if !p.Breaker.Current(generation) {
			return breaker.ErrOpen
		}
		err = send(ctx)
		if err != nil && !temporary(err) {
			p.Breaker.Cancel(generation)
		} else {
			p.Breaker.Done(ctx, generation, err != nil)
		}
		if err != nil && !p.Breaker.Current(generation) {
			return fmt.Errorf("%w: %w", breaker.ErrOpen, err)
		}
		return err
	}, func(err error) (time.Duration, bool) {
		if errors.Is(err, breaker.ErrOpen) {
			return -1, false
		}
		if status.Code(err) == codes.ResourceExhausted {
			for _, value := range metadataForCall().Get("retry-after") {
				if delay, ok := retryAfter(value, p.Now()); ok {
					return delay, true
				}
			}
		}
		return -1, temporary(err)
	})
}

func temporary(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded:
		return true
	default:
		return false
	}
}

func retryAfter(value string, now time.Time) (time.Duration, bool) {
	if seconds, err := strconv.ParseUint(value, 10, 63); err == nil && seconds <= math.MaxInt64/uint64(time.Second) {
		return time.Duration(seconds) * time.Second, true
	}
	at, err := http.ParseTime(value)
	return max(0, at.Sub(now)), err == nil
}
