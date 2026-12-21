package push

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pushv1 "github.com/ArtemIushin123/template/internal/generated/push/v1"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	"github.com/ArtemIushin123/template/internal/model"
)

type pushServer struct {
	pushv1.UnimplementedPushServiceServer
	send func(context.Context) error
}

func (s pushServer) SendPush(ctx context.Context, _ *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	return &pushv1.SendPushResponse{}, s.send(ctx)
}

func testClient(t *testing.T, timeout time.Duration, send func(context.Context) error) *Client {
	t.Helper()
	var listen net.ListenConfig
	listener, err := listen.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pushv1.RegisterPushServiceServer(server, pushServer{send: send})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
		<-done
	})
	meter := noop.NewMeterProvider().Meter("test")
	events, err := telemetry.NewPositionRequests(slog.New(slog.NewTextHandler(io.Discard, nil)), meter)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(listener.Addr().String(), timeout, events, meter, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestPushStatus(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.ResourceExhausted, codes.Unavailable} {
		t.Run(code.String(), func(t *testing.T) {
			client := testClient(t, time.Second, func(context.Context) error {
				return status.Error(code, "push rejected")
			})
			if err := client.RequestPosition(t.Context(), model.StaleTrip{}); status.Code(err) != code {
				t.Fatalf("status %v: %v", code, err)
			}
		})
	}
}

func TestPushTransportTimeout(t *testing.T) {
	client := testClient(t, 100*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	err := client.RequestPosition(t.Context(), model.StaleTrip{})
	if status.Code(err) != codes.DeadlineExceeded || t.Context().Err() != nil {
		t.Fatalf("timeout error=%v, parent context error=%v", err, t.Context().Err())
	}
}

func TestPushHonorsCancellation(t *testing.T) {
	client := testClient(t, time.Second, func(context.Context) error { return nil })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.RequestPosition(ctx, model.StaleTrip{}); status.Code(err) != codes.Canceled {
		t.Fatalf("got %v, want canceled", err)
	}
}
