package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/grpc/trip/transport"
)

type Server struct {
	*grpc.Server
	health *health.Server
}

func New(service tripv1.TripServiceServer, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Server, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 10))
	if err != nil {
		return nil, fmt.Errorf("create grpc server duration histogram: %w", err)
	}

	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(
		tracing(tracer), logging(logger), metrics(duration), recoverRPC,
	))
	tripv1.RegisterTripServiceServer(srv, service)
	healthServer := health.NewServer()
	healthServer.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(srv, healthServer)
	reflection.Register(srv)
	return &Server{Server: srv, health: healthServer}, nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.health.Shutdown()
	done := make(chan struct{})
	go func() {
		s.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.Stop()
		return fmt.Errorf("stop grpc server: %w", ctx.Err())
	}
}

func tracing(tracer trace.Tracer) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{
			"traceparent": strings.Join(md.Get("traceparent"), ","),
			"tracestate":  strings.Join(md.Get("tracestate"), ","),
		})
		ctx, span := tracer.Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attribute.String("rpc.method", info.FullMethod)))
		defer span.End()
		reply, err := next(ctx, req)
		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
		if code == codes.Internal {
			span.SetStatus(otelcodes.Error, "grpc request failed")
		}
		return reply, err
	}
}

func logging(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		started := time.Now()
		reply, err := next(ctx, req)
		code := status.Code(err)
		attrs := []any{"method", info.FullMethod, "status", code.String(), "duration_ms", time.Since(started).Milliseconds()}
		if code == codes.Internal {
			cause := errors.Unwrap(err)
			if cause == nil {
				cause = err
			}
			logger.ErrorContext(ctx, "grpc request handled", append(attrs, "error", cause)...)
		} else {
			logger.InfoContext(ctx, "grpc request handled", attrs...)
		}
		return reply, err
	}
}

func metrics(duration metric.Float64Histogram) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		started := time.Now()
		reply, err := next(ctx, req)
		duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", info.FullMethod),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))
		return reply, err
	}
}

func recoverRPC(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (reply any, err error) {
	defer func() {
		if panicValue := recover(); panicValue != nil {
			err = transport.Error(fmt.Errorf("panic in rpc: %v\n%s", panicValue, debug.Stack()))
		}
	}()
	return next(ctx, req)
}
