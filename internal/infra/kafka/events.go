package kafka

import (
	"context"
	"fmt"
	"log/slog"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/ArtemIushin123/template/internal/model"
)

type TripEvents struct {
	publisher publisher
	topic     string
	logger    *slog.Logger
	total     metric.Int64Counter
}

func NewTripEvents(publisher publisher, topic string, logger *slog.Logger, meter metric.Meter) (*TripEvents, error) {
	total, err := meter.Int64Counter("tripgo.events.published", metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create events published counter: %w", err)
	}
	return &TripEvents{publisher: publisher, topic: topic, logger: logger, total: total}, nil
}

func (e *TripEvents) PublishEvent(ctx context.Context, event model.OutboxEvent) error {
	err := e.publisher.Publish(ctx, broker.Message{
		Topic: e.topic, Key: []byte(event.TripID.String()), Value: event.Payload,
		Headers: []broker.Header{
			{Key: "event_type", Value: []byte(event.Type)},
			{Key: "event_id", Value: []byte(event.ID.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	})
	result := "ok"
	if err != nil {
		result = "error"
		e.logger.ErrorContext(ctx, "publish trip completed event failed", "event_id", event.ID.String(), "trip_id", event.TripID.String(), "error", err)
	}
	e.total.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", event.Type), attribute.String("result", result)))
	return err
}
