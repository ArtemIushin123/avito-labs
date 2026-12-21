package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/domain/trip"
)

const CompletedType = "trip.completed"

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
type OutboxEvent struct {
	ID, TripID uuid.UUID
	Type       string
	Payload    []byte
	Attempts   int
}

func CompletedEvent(t *trip.Trip, at time.Time) (OutboxEvent, error) {
	e := OutboxEvent{ID: uuid.New(), TripID: t.ID, Type: CompletedType}
	payload, err := json.Marshal(TripCompletedEvent{
		EventID: e.ID, EventType: e.Type, TripID: t.ID, UserID: t.UserID, DriverID: t.DriverID, Price: t.Price,
		StartedAt: t.StartedAt.UTC(), FinishedAt: t.FinishedAt.UTC(), OccurredAt: at.UTC(),
	})
	e.Payload = payload
	return e, err
}
