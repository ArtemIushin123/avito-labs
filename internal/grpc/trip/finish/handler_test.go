package finish

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
)

func TestFinishTrip(t *testing.T) {
	id := uuid.New()
	req := &tripv1.FinishTripRequest{TripId: id.String()}
	t.Run("success", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		scenario.EXPECT().Finish(gomock.Any(), id).Return(&trip.Trip{ID: id, Status: trip.StatusCompleted}, nil)
		got, err := New(scenario).FinishTrip(t.Context(), req)
		if err != nil || got.GetId() != id.String() || got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
			t.Fatalf("reply = %v, error = %v", got, err)
		}
	})
	t.Run("missing input", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		if _, err := New(scenario).FinishTrip(t.Context(), nil); status.Code(err) != codes.InvalidArgument {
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
			scenario.EXPECT().Finish(gomock.Any(), id).Return(nil, fmt.Errorf("scenario: %w", tc.err))
			_, err := New(scenario).FinishTrip(t.Context(), req)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
			if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
				t.Fatalf("unexpected internal error message: %v", err)
			}
		})
	}
}
