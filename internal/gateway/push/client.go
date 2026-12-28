package push

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/ArtemIushin123/template/internal/generated/push/v1"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	"github.com/ArtemIushin123/template/internal/model"
)

type Client struct {
	conn     *grpc.ClientConn
	push     pushv1.PushServiceClient
	timeout  time.Duration
	events   *telemetry.PositionRequests
	duration metric.Float64Histogram
}

func New(addr string, timeout time.Duration, events *telemetry.PositionRequests, meter metric.Meter) (*Client, error) {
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
		conn: conn, push: pushv1.NewPushServiceClient(conn), timeout: timeout,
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
	_, err := c.push.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId:   requestID,
		RecipientId: trip.DriverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": trip.TripID.String()},
	})
	elapsed := time.Since(started)
	c.duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
		attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
	))
	c.events.Finished(ctx, requestID, elapsed, err)
	if err != nil {
		return fmt.Errorf("send position push: %w", err)
	}
	return nil
}
