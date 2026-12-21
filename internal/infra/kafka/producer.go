package kafka

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/ArtemIushin123/template/internal/infra/retry"
)

type Producer struct {
	retries   *retry.Retry
	writer    *broker.Writer
	transport *broker.Transport
	timeout   time.Duration
	duration  metric.Float64Histogram
	tracer    trace.Tracer
}

func NewProducer(brokers []string, timeout time.Duration, meter metric.Meter, tracer trace.Tracer, r *retry.Retry) (*Producer, error) {
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5))
	if err != nil {
		return nil, fmt.Errorf("create publish duration histogram: %w", err)
	}
	transport := &broker.Transport{DialTimeout: timeout}
	return &Producer{
		retries: r, writer: &broker.Writer{
			Addr: broker.TCP(brokers...), Transport: transport, Balancer: &broker.Hash{},
			BatchSize: 1, MaxAttempts: 1, RequiredAcks: broker.RequireAll,
			ReadTimeout: timeout, WriteTimeout: timeout,
		},
		transport: transport, timeout: timeout, duration: duration, tracer: tracer,
	}, nil
}

func (p *Producer) Publish(ctx context.Context, message broker.Message) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	topic := destinationName.String(message.Topic)
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(topic))
	defer span.End()
	started := time.Now()
	msg := injectTrace(ctx, message)
	write := func(ctx context.Context) error { return p.writer.WriteMessages(ctx, msg) }
	var err error
	if p.retries == nil {
		err = write(ctx)
	} else {
		err = p.retries.Do(ctx, write, classify)
	}
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(topic))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "kafka publish failed")
		return fmt.Errorf("publish to %s: %w", message.Topic, err)
	}
	return nil
}

func (p *Producer) Close() error {
	defer p.transport.CloseIdleConnections()
	return p.writer.Close()
}

func classify(err error) (time.Duration, bool) {
	var batch broker.WriteErrors
	if errors.As(err, &batch) && len(batch) == 1 {
		err = batch[0]
	}
	var code broker.Error
	if errors.As(err, &code) {
		return -1, code.Temporary() || code.Timeout()
	}
	var network net.Error
	return -1, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.As(err, &network) && network.Timeout()
}
