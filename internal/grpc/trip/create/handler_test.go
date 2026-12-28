package create

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/model"
)

func TestCreateTrip(t *testing.T) {
	id := uuid.New()
	driver := uuid.New()
	user := uuid.New()
	point := &tripv1.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(1)}
	req := &tripv1.CreateTripRequest{DriverId: driver.String(), UserId: user.String(), StartPoint: point, EndPoint: point, Price: proto.Int64(0)}
	input := model.CreateTripInput{
		DriverID: driver, UserID: user, StartPoint: trip.Coordinate{Longitude: 1}, EndPoint: trip.Coordinate{Longitude: 1},
	}
	t.Run("success", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		scenario.EXPECT().Create(gomock.Any(), input).Return(&trip.Trip{ID: id, DriverID: driver, UserID: user, Status: trip.StatusActive}, nil)
		got, err := New(scenario).CreateTrip(t.Context(), req)
		if err != nil || got.GetId() != id.String() || got.GetDriverId() != driver.String() {
			t.Fatalf("reply = %v, error = %v", got, err)
		}
	})
	t.Run("missing input", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		if _, err := New(scenario).CreateTrip(t.Context(), nil); status.Code(err) != codes.InvalidArgument {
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
			scenario.EXPECT().Create(gomock.Any(), input).Return(nil, fmt.Errorf("scenario: %w", tc.err))
			_, err := New(scenario).CreateTrip(t.Context(), req)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
			if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
				t.Fatalf("unexpected internal error message: %v", err)
			}
		})
	}
}
