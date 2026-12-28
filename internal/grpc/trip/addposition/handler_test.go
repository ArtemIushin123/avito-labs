package addposition

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/model"
)

func TestAddPosition(t *testing.T) {
	id := uuid.New()
	at := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	point := &tripv1.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(1)}
	req := &tripv1.AddPositionRequest{TripId: id.String(), Coordinates: point, RecordedAt: timestamppb.New(at)}
	input := model.CreatePositionInput{TripID: id, Coordinates: trip.Coordinate{Longitude: 1}, RecordedAt: at}
	t.Run("success", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		scenario.EXPECT().CreatePosition(gomock.Any(), input).Return(&trip.Position{ID: 1, TripID: id, RecordedAt: at}, nil)
		got, err := New(scenario).AddPosition(t.Context(), req)
		if err != nil || got.GetTripId() != id.String() || got.GetId() != 1 || !got.GetRecordedAt().AsTime().Equal(at) {
			t.Fatalf("reply = %v, error = %v", got, err)
		}
	})
	t.Run("missing input", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		if _, err := New(scenario).AddPosition(t.Context(), nil); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("missing request: %v", err)
		}
	})
	for _, tc := range []struct {
		code codes.Code
		err  error
	}{
		{codes.InvalidArgument, &trip.ValidationError{Field: "input", Message: "invalid"}},
		{codes.NotFound, trip.ErrTripNotFound},
		{codes.FailedPrecondition, trip.ErrTripCompleted},
		{codes.AlreadyExists, trip.ErrDriverBusy},
		{codes.Internal, errors.New("database detail")},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			scenario := NewMockusecase(gomock.NewController(t))
			scenario.EXPECT().CreatePosition(gomock.Any(), input).Return(nil, fmt.Errorf("scenario: %w", tc.err))
			_, err := New(scenario).AddPosition(t.Context(), req)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
			if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
				t.Fatalf("unexpected internal error message: %v", err)
			}
		})
	}
}
