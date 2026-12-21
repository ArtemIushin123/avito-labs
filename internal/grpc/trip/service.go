package trip

import (
	"context"

	tripv1 "github.com/ArtemIushin123/template/internal/generated/trip/v1"
	"github.com/ArtemIushin123/template/internal/grpc/trip/addposition"
	"github.com/ArtemIushin123/template/internal/grpc/trip/create"
	"github.com/ArtemIushin123/template/internal/grpc/trip/finish"
	"github.com/ArtemIushin123/template/internal/grpc/trip/get"
	"github.com/ArtemIushin123/template/internal/grpc/trip/listpositions"
)

type Service struct {
	tripv1.UnimplementedTripServiceServer
	createHandler        *create.Handler
	getHandler           *get.Handler
	finishHandler        *finish.Handler
	addpositionHandler   *addposition.Handler
	listpositionsHandler *listpositions.Handler
}

func New(create *create.Handler, get *get.Handler, finish *finish.Handler, add *addposition.Handler, list *listpositions.Handler) *Service {
	return &Service{createHandler: create, getHandler: get, finishHandler: finish, addpositionHandler: add, listpositionsHandler: list}
}

func (s *Service) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.getHandler.GetTrip(ctx, req)
}

func (s *Service) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finishHandler.FinishTrip(ctx, req)
}

func (s *Service) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.createHandler.CreateTrip(ctx, req)
}

func (s *Service) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.addpositionHandler.AddPosition(ctx, req)
}

func (s *Service) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.listpositionsHandler.ListPositions(ctx, req)
}
