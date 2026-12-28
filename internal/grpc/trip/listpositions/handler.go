package listpositions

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

func (h *Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	id, err := transport.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, transport.Error(err)
	}
	out, err := h.usecase.ListPositions(ctx, id)
	if err != nil {
		return nil, transport.Error(err)
	}
	positions := make([]*tripv1.Position, len(out))
	for i := range out {
		positions[i] = transport.Position(&out[i])
	}
	return &tripv1.ListPositionsResponse{Positions: positions}, nil
}
