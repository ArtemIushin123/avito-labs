package create

import (
	"context"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/grpc/trip/transport"
	"github.com/ArtemIushin123/template/internal/model"
)

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	driver, err := transport.ID(req.GetDriverId(), "driver_id")
	if err != nil {
		return nil, transport.Error(err)
	}
	user, err := transport.ID(req.GetUserId(), "user_id")
	if err != nil {
		return nil, transport.Error(err)
	}
	start, err := transport.Coordinates(req.GetStartPoint(), "start_point")
	if err != nil {
		return nil, transport.Error(err)
	}
	end, err := transport.Coordinates(req.GetEndPoint(), "end_point")
	if err != nil {
		return nil, transport.Error(err)
	}
	if req.Price == nil {
		return nil, transport.Error(&trip.ValidationError{Field: "price", Message: "is required"})
	}
	out, err := h.usecase.Create(ctx, model.CreateTripInput{
		DriverID: driver, UserID: user, StartPoint: start, EndPoint: end, Price: req.GetPrice(),
	})
	if err != nil {
		return nil, transport.Error(err)
	}
	return transport.Trip(out), nil
}
