package transport

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
)

func TestProtoConversion(t *testing.T) {
	at := time.Date(2026, 8, 24, 15, 0, 0, 0, time.FixedZone("MSK", 3*60*60))
	id := uuid.New()
	point := &tripv1.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(42)}
	want := trip.Coordinate{Longitude: 42}
	if got, err := Coordinates(point, "coordinates"); err != nil || got != want {
		t.Fatalf("coordinates = %v, error = %v", got, err)
	}
	if got, err := RecordedAt(timestamppb.New(at)); err != nil || !got.Equal(at) || got.Location() != time.UTC {
		t.Fatalf("recorded_at = %v, error = %v", got, err)
	}
	got := Trip(&trip.Trip{ID: id, StartedAt: at, StartPoint: want, LastPositionAt: new(time.Time)})
	if got.GetId() != id.String() || !got.GetStartedAt().AsTime().Equal(at) || !proto.Equal(got.GetStartPoint(), point) {
		t.Fatalf("trip = %v", got)
	}
	if got.GetFinishedAt() != nil || got.GetLastPositionAt() == nil || !got.GetLastPositionAt().AsTime().IsZero() {
		t.Fatalf("unexpected optional timestamps: %v", got)
	}
	if got, err := RecordedAt(Position(&trip.Position{}).GetRecordedAt()); err != nil || !got.IsZero() {
		t.Fatalf("round-trip zero recorded time = %v, error %v", got, err)
	}
	if Trip(nil) != nil || Position(nil) != nil {
		t.Fatal("expected nil response for nil domain object")
	}
	if _, err := Coordinates(nil, "coordinates"); err == nil {
		t.Fatal("expected error for nil coordinates")
	}
	for _, stamp := range []*timestamppb.Timestamp{nil, {Nanos: -1}} {
		if _, err := RecordedAt(stamp); err == nil {
			t.Fatalf("expected error for timestamp %v", stamp)
		}
	}
}
