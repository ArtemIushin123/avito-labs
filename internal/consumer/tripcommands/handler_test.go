package tripcommands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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

const (
	commandsTopic = "trip.commands.v1"
	dlqTopic      = "trip.commands.v1.dlq"
	latitude      = "latitude"
	longitude     = "longitude"
)

func TestHandleCreateTripCommand(t *testing.T) {
	id, user, driver := uuid.New(), uuid.New(), uuid.New()
	body, err := json.Marshal(map[string]any{
		"command_id": id, "user_id": user, "driver_id": driver,
		"price": 0, "issued_at": "2026-08-24T12:00:00Z", "future_field": true,
		"start_point": map[string]float64{latitude: 0, longitude: 12},
		"end_point":   map[string]float64{latitude: 30, longitude: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		result    string
		duplicate bool
	}{{"ok", false}, {"duplicate", true}} {
		t.Run(tc.result, func(t *testing.T) {
			handler, creator, _, reader := testHandler(t)
			creator.EXPECT().CreateFromCommand(gomock.Any(), id, model.CreateTripInput{
				UserID: user, DriverID: driver,
				StartPoint: trip.Coordinate{Longitude: 12}, EndPoint: trip.Coordinate{Latitude: 30},
			}).Return(tc.duplicate, nil)
			if deliver := handler.Handle(t.Context(), broker.Message{Topic: commandsTopic, Key: []byte(driver.String()), Value: body}); deliver != nil {
				t.Fatal("valid command unexpectedly needs DLQ delivery")
			}
			assertResult(t, reader, tc.result)
		})
	}
}

func TestMalformedCommandDLQ(t *testing.T) {
	original := broker.Message{
		Topic: commandsTopic, Partition: 2, Offset: 17,
		Key: []byte("driver"), Value: []byte(`{"command_id":`),
		Headers: []broker.Header{{Key: "content-type", Value: []byte("application/json")}},
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"confirmed", nil},
		{"unconfirmed", errors.New("broker unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, _, producer, reader := testHandler(t)
			producer.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, dlq broker.Message) error {
				assertDLQ(t, dlq, original)
				return tc.err
			})
			deliver := handler.Handle(t.Context(), original)
			if deliver == nil {
				t.Fatal("malformed command did not prepare a DLQ record")
			}
			if err := deliver(t.Context()); !errors.Is(err, tc.err) {
				t.Fatalf("delivery error = %v, want %v", err, tc.err)
			}
			if tc.err == nil {
				assertResult(t, reader, "dlq")
			}
		})
	}
}

func testHandler(t *testing.T) (*Handler, *MockcommandCreator, *Mockpublisher, *sdkmetric.ManualReader) {
	t.Helper()
	ctrl := gomock.NewController(t)
	creator, producer := NewMockcommandCreator(ctrl), NewMockpublisher(ctrl)
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	handler, err := New(creator, producer, dlqTopic, slog.New(slog.NewJSONHandler(io.Discard, nil)), meter)
	if err != nil {
		t.Fatal(err)
	}
	return handler, creator, producer, reader
}

func assertResult(t *testing.T, reader *sdkmetric.ManualReader, want string) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	counter := rm.ScopeMetrics[0].Metrics[0]
	point := counter.Data.(metricdata.Sum[int64]).DataPoints[0]
	got, _ := point.Attributes.Value("result")
	if counter.Name != "tripgo.commands.consumed" || point.Value != 1 || got.AsString() != want {
		t.Fatalf("unexpected counter: %+v", counter)
	}
}

func assertDLQ(t *testing.T, dlq, original broker.Message) {
	t.Helper()
	if dlq.Topic != dlqTopic || !bytes.Equal(dlq.Value, original.Value) || !bytes.Equal(dlq.Key, original.Key) {
		t.Fatalf("invalid DLQ copy: %v", dlq)
	}
	headers := make(map[string]string, len(dlq.Headers))
	for _, header := range dlq.Headers {
		headers[header.Key] = string(header.Value)
	}
	if len(headers) != 7 || headers["dlq.original_topic"] != commandsTopic ||
		headers["dlq.reason"] != "invalid_message" || headers["dlq.error"] == "" ||
		headers["dlq.original_partition"] != "2" || headers["dlq.original_offset"] != "17" ||
		headers["content-type"] != "application/json" {
		t.Fatalf("DLQ headers = %v", headers)
	}
	at, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"])
	if err != nil || at.Location() != time.UTC {
		t.Fatalf("DLQ timestamp = %v, error %v", at, err)
	}
}
