package kafka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	broker "github.com/segmentio/kafka-go"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/model"
)

func TestTripCompletedEvent(t *testing.T) {
	finishedAt := time.Date(2026, 8, 24, 15, 18, 0, 0, time.FixedZone("MSK", 3*60*60))
	occurredAt := finishedAt.Add(time.Second)
	completed := &trip.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 1450,
		StartedAt: finishedAt.Add(-18 * time.Minute), FinishedAt: &finishedAt, Status: trip.StatusCompleted,
	}
	for _, tc := range []struct {
		result string
		err    error
	}{{"ok", nil}, {"error", errors.New("broker unavailable")}} {
		t.Run(tc.result, func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
			var logs bytes.Buffer
			producer := NewMockpublisher(gomock.NewController(t))
			events, err := NewTripEvents(producer, "trip.events.v1", slog.New(slog.NewJSONHandler(&logs, nil)), meter)
			if err != nil {
				t.Fatal(err)
			}
			producer.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, message broker.Message) error {
				assertCompletedEvent(t, message, completed, occurredAt)
				return tc.err
			})
			event, err := model.CompletedEvent(completed, occurredAt)
			if err != nil {
				t.Fatal(err)
			}
			if err = events.PublishEvent(t.Context(), event); !errors.Is(err, tc.err) {
				t.Fatal(err)
			}
			if (logs.Len() != 0) != (tc.err != nil) || tc.err != nil && !bytes.Contains(logs.Bytes(), []byte(`"level":"ERROR"`)) {
				t.Fatalf("unexpected logs %q", logs.String())
			}
			var rm metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &rm); err != nil {
				t.Fatal(err)
			}
			counter := rm.ScopeMetrics[0].Metrics[0]
			point := counter.Data.(metricdata.Sum[int64]).DataPoints[0]
			result, _ := point.Attributes.Value("result")
			eventType, _ := point.Attributes.Value("event_type")
			if counter.Name != "tripgo.events.published" || point.Value != 1 ||
				result.AsString() != tc.result || eventType.AsString() != model.CompletedType {
				t.Fatalf("unexpected counter: %+v", counter)
			}
		})
	}
}

func assertCompletedEvent(t *testing.T, message broker.Message, completed *trip.Trip, occurredAt time.Time) {
	t.Helper()
	var event model.TripCompletedEvent
	if err := json.Unmarshal(message.Value, &event); err != nil {
		t.Fatal(err)
	}
	headers := make(map[string]string, len(message.Headers))
	for _, header := range message.Headers {
		headers[header.Key] = string(header.Value)
	}
	if message.Topic != "trip.events.v1" || string(message.Key) != completed.ID.String() || len(headers) != 3 ||
		headers["event_id"] != event.EventID.String() || headers["event_type"] != "trip.completed" ||
		headers["content-type"] != "application/json" {
		t.Fatalf("unexpected routing or headers: %v", message)
	}
	if event.EventID == uuid.Nil || event.EventType != model.CompletedType || event.TripID != completed.ID ||
		event.UserID != completed.UserID || event.DriverID != completed.DriverID || event.Price != completed.Price ||
		event.StartedAt != completed.StartedAt.UTC() || event.FinishedAt != completed.FinishedAt.UTC() ||
		event.OccurredAt != occurredAt.UTC() {
		t.Fatalf("unexpected body: %s", message.Value)
	}
}

func TestKafkaRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		err   error
		retry bool
	}{
		{broker.WriteErrors{broker.LeaderNotAvailable}, true},
		{broker.RequestTimedOut, true},
		{context.Canceled, false},
		{broker.TopicAuthorizationFailed, false},
		{broker.MessageSizeTooLarge, false},
	} {
		if _, ok := classify(tc.err); ok != tc.retry {
			t.Errorf("%v: retry=%v", tc.err, ok)
		}
	}
}
