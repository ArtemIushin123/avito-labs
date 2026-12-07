package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/ArtemIushin123/template/internal/domain/trip"
)

const completedType = "trip.completed"

type TripEvents struct {
	publisher publisher
	topic     string
	logger    *slog.Logger
	total     metric.Int64Counter
	now       func() time.Time
}

type TripCompletedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func NewTripEvents(publisher publisher, topic string, logger *slog.Logger, meter metric.Meter, now func() time.Time) (*TripEvents, error) {
	total, err := meter.Int64Counter("tripgo.events.published", metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create events published counter: %w", err)
	}
	return &TripEvents{publisher: publisher, topic: topic, logger: logger, total: total, now: now}, nil
}

func (e *TripEvents) TripCompleted(ctx context.Context, completed *trip.Trip) {
	id := uuid.New()
	result := "ok"
	if err := e.publishCompleted(ctx, id, completed); err != nil {
		result = "error"
		e.logger.ErrorContext(ctx, "publish trip completed event failed",
			"event_id", id.String(), "trip_id", completed.ID.String(), "error", err)
	}
	e.total.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", completedType), attribute.String("result", result),
	))
}

func (e *TripEvents) publishCompleted(ctx context.Context, id uuid.UUID, completed *trip.Trip) error {
	payload, err := json.Marshal(TripCompletedEvent{
		EventID: id, EventType: completedType, TripID: completed.ID,
		UserID: completed.UserID, DriverID: completed.DriverID, Price: completed.Price,
		StartedAt: completed.StartedAt.UTC(), FinishedAt: completed.FinishedAt.UTC(), OccurredAt: e.now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("encode trip completed event: %w", err)
	}
	return e.publisher.Publish(ctx, broker.Message{
		Topic: e.topic, Key: []byte(completed.ID.String()), Value: payload,
		Headers: []broker.Header{
			{Key: "event_type", Value: []byte(completedType)},
			{Key: "event_id", Value: []byte(id.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	})
}
