package listpositions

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

func TestListPositions(t *testing.T) {
	id := uuid.New()
	req := &tripv1.ListPositionsRequest{TripId: id.String()}
	t.Run("success", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		scenario.EXPECT().ListPositions(gomock.Any(), id).Return([]trip.Position{{ID: 1, TripID: id}, {ID: 2, TripID: id}}, nil)
		got, err := New(scenario).ListPositions(t.Context(), req)
		if err != nil || len(got.GetPositions()) != 2 || got.GetPositions()[0].GetId() != 1 || got.GetPositions()[1].GetId() != 2 {
			t.Fatalf("reply = %v, error = %v", got, err)
		}
	})
	t.Run("missing input", func(t *testing.T) {
		scenario := NewMockusecase(gomock.NewController(t))
		if _, err := New(scenario).ListPositions(t.Context(), nil); status.Code(err) != codes.InvalidArgument {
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
			scenario.EXPECT().ListPositions(gomock.Any(), id).Return(nil, fmt.Errorf("scenario: %w", tc.err))
			_, err := New(scenario).ListPositions(t.Context(), req)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
			if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
				t.Fatalf("unexpected internal error message: %v", err)
			}
		})
	}
}
