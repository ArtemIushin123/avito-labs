package positions

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/ArtemIushin123/template/internal/gateway/push"
	pushv1 "github.com/ArtemIushin123/template/internal/generated/push/v1"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	"github.com/ArtemIushin123/template/internal/model"
)

type positionPushServer struct {
	pushv1.UnimplementedPushServiceServer
	check func(context.Context, *pushv1.SendPushRequest)
}

func (s positionPushServer) SendPush(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	s.check(ctx, req)
	return &pushv1.SendPushResponse{}, nil
}

func TestPushGatewayContract(t *testing.T) {
	tr := model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New()}
	propagator := propagation.TraceContext{}
	oldPropagator := otel.GetTextMapPropagator()
	oldProvider := otel.GetTracerProvider()
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	otel.SetTextMapPropagator(propagator)
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(oldProvider)
		otel.SetTextMapPropagator(oldPropagator)
	})
	ctx, parent := provider.Tracer("test").Start(t.Context(), "process position")
	defer parent.End()

	var listen net.ListenConfig
	listener, err := listen.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pushv1.RegisterPushServiceServer(server, positionPushServer{check: func(ctx context.Context, req *pushv1.SendPushRequest) {
		md, _ := metadata.FromIncomingContext(ctx)
		carrier := propagation.MapCarrier{}
		if headers := md.Get("traceparent"); len(headers) != 0 {
			carrier["traceparent"] = headers[0]
		}
		sc := trace.SpanContextFromContext(propagator.Extract(ctx, carrier))
		if !sc.IsValid() || sc.TraceID() != parent.SpanContext().TraceID() || sc.SpanID() == parent.SpanContext().SpanID() {
			t.Error("push is missing its own span in the worker trace")
		}
		if _, err := uuid.Parse(req.GetRequestId()); err != nil || req.GetRecipientId() != tr.DriverID.String() ||
			req.GetKind() != pushv1.PushKind_PUSH_KIND_REQUEST_POSITION || req.GetData()["trip_id"] != tr.TripID.String() {
			t.Errorf("unexpected push: %v", req)
		}
	}})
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
	client, err := push.New(listener.Addr().String(), time.Second, events, meter, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	var gateway pushGateway = client
	if err := gateway.RequestPosition(ctx, tr); err != nil {
		t.Fatal(err)
	}
	ended := spans.Ended()
	if len(ended) != 1 || ended[0].SpanKind() != trace.SpanKindClient || ended[0].Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Fatalf("unexpected outbound spans: %v", ended)
	}
}
