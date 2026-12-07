package server

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestTracingContinuesIncomingTrace(t *testing.T) {
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const parentID = "00f067aa0ba902b7"

	recorder := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
		"traceparent", "00-"+traceID+"-"+parentID+"-01",
		"tracestate", "test=state",
	))
	_, err := tracing(tracer)(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/tripgo.trip.v1.TripService/GetTrip"},
		func(ctx context.Context, _ any) (any, error) {
			span := trace.SpanContextFromContext(ctx)
			if span.TraceID().String() != traceID || span.SpanID().String() == parentID || span.TraceState().String() != "test=state" {
				t.Fatalf("unexpected RPC span context: %v", span)
			}
			return nil, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	spans := recorder.Ended()
	if len(spans) != 1 || !spans[0].Parent().IsRemote() || spans[0].Parent().SpanID().String() != parentID {
		t.Fatalf("unexpected RPC parent: %v", spans)
	}
}
