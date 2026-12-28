package container

import (
	"context"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/infra/kafka"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
)

type completionEvents struct {
	telemetry *telemetry.TripEvents
	kafka     *kafka.TripEvents
}

func (e completionEvents) TripCompleted(ctx context.Context, trip *trip.Trip) {
	e.telemetry.TripCompleted(ctx, trip)
	e.kafka.TripCompleted(ctx, trip)
}
