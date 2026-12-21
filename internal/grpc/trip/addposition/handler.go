package addposition

import (
	"context"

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

func (h *Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	id, err := transport.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, transport.Error(err)
	}
	point, err := transport.Coordinates(req.GetCoordinates(), "coordinates")
	if err != nil {
		return nil, transport.Error(err)
	}
	recordedAt, err := transport.RecordedAt(req.GetRecordedAt())
	if err != nil {
		return nil, transport.Error(err)
	}
	out, err := h.usecase.CreatePosition(ctx, model.CreatePositionInput{
		TripID: id, Coordinates: point, RecordedAt: recordedAt,
	})
	if err != nil {
		return nil, transport.Error(err)
	}
	return transport.Position(out), nil
}
