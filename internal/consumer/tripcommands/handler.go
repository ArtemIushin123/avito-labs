package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/ArtemIushin123/template/internal/domain/trip"
)

type Handler struct {
	creator   commandCreator
	publisher publisher
	dlqTopic  string
	logger    *slog.Logger
	total     metric.Int64Counter
}

func New(creator commandCreator, publisher publisher, dlqTopic string, logger *slog.Logger, meter metric.Meter) (*Handler, error) {
	total, err := meter.Int64Counter("tripgo.commands.consumed", metric.WithUnit("{command}"))
	if err != nil {
		return nil, fmt.Errorf("create commands consumed counter: %w", err)
	}
	return &Handler{creator: creator, publisher: publisher, dlqTopic: dlqTopic, logger: logger, total: total}, nil
}

func (h *Handler) Handle(ctx context.Context, message broker.Message) func(context.Context) error {
	command, err := decodeCommand(message.Value)
	if err != nil {
		return h.prepareDLQ(message, rejectionReason(err, "invalid_message"), err)
	}
	duplicate, err := h.creator.CreateFromCommand(ctx, command.ID, command.input())
	if err != nil {
		return h.prepareDLQ(message, rejectionReason(err, "processing_error"), err)
	}
	if duplicate {
		h.record(ctx, "duplicate")
	} else {
		h.record(ctx, "ok")
	}
	return nil
}

func rejectionReason(err error, fallback string) string {
	var validation *trip.ValidationError
	switch {
	case errors.As(err, &validation):
		return "invalid_command"
	case errors.Is(err, trip.ErrDriverBusy):
		return "driver_busy"
	default:
		return fallback
	}
}

func (h *Handler) prepareDLQ(message broker.Message, reason string, cause error) func(context.Context) error {
	dlq := broker.Message{
		Topic: h.dlqTopic,
		Key:   message.Key,
		Value: message.Value,
		Headers: append(slices.Clone(message.Headers),
			broker.Header{Key: "dlq.reason", Value: []byte(reason)},
			broker.Header{Key: "dlq.error", Value: []byte(cause.Error())},
			broker.Header{Key: "dlq.original_topic", Value: []byte(message.Topic)},
			broker.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(message.Partition))},
			broker.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(message.Offset, 10))},
			broker.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
		),
	}
	return func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := h.publisher.Publish(ctx, dlq); err != nil {
			return fmt.Errorf("send command to dlq: %w", err)
		}
		h.logger.ErrorContext(ctx, "trip command sent to dlq", "reason", reason,
			"topic", message.Topic, "partition", message.Partition, "offset", message.Offset)
		h.record(ctx, "dlq")
		return nil
	}
}

func (h *Handler) record(ctx context.Context, result string) {
	h.total.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}
