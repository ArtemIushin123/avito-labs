package transport

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
)

func Error(err error) error {
	var validation *trip.ValidationError
	switch {
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver is busy")
	default:
		return internalError{cause: err}
	}
}

type internalError struct {
	cause error
}

func (e internalError) Error() string { return e.GRPCStatus().Err().Error() }
func (e internalError) Unwrap() error { return e.cause }
func (e internalError) GRPCStatus() *status.Status {
	return status.New(codes.Internal, "internal error")
}

func ID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &trip.ValidationError{Field: field, Message: "must be a non-empty UUID"}
	}
	return id, nil
}

func Coordinates(point *tripv1.Coordinates, field string) (trip.Coordinate, error) {
	if point == nil || point.Latitude == nil || point.Longitude == nil {
		return trip.Coordinate{}, &trip.ValidationError{Field: field, Message: "latitude and longitude are required"}
	}
	return trip.Coordinate{Latitude: point.GetLatitude(), Longitude: point.GetLongitude()}, nil
}

func RecordedAt(value *timestamppb.Timestamp) (time.Time, error) {
	if value == nil || value.CheckValid() != nil {
		return time.Time{}, &trip.ValidationError{Field: "recorded_at", Message: "must be a valid timestamp"}
	}
	return value.AsTime(), nil
}

func Trip(value *trip.Trip) *tripv1.Trip {
	if value == nil {
		return nil
	}
	state := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case trip.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &tripv1.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		Price: value.Price, Status: state, StartPoint: coordinates(value.StartPoint), EndPoint: coordinates(value.EndPoint),
		StartedAt: timestamppb.New(value.StartedAt), FinishedAt: timestamp(value.FinishedAt),
		LastPositionAt: timestamp(value.LastPositionAt),
	}
}

func Position(value *trip.Position) *tripv1.Position {
	if value == nil {
		return nil
	}
	return &tripv1.Position{
		Id: value.ID, TripId: value.TripID.String(), Coordinates: coordinates(value.Coordinates),
		RecordedAt: timestamppb.New(value.RecordedAt),
	}
}

func coordinates(point trip.Coordinate) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: proto.Float64(point.Latitude), Longitude: proto.Float64(point.Longitude)}
}

func timestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamppb.New(*value)
}
