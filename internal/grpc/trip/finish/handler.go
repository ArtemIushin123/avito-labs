package finish

import (
	"context"

	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/grpc/trip/transport"
)

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := transport.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, transport.Error(err)
	}
	out, err := h.usecase.Finish(ctx, id)
	if err != nil {
		return nil, transport.Error(err)
	}
	return transport.Trip(out), nil
}
