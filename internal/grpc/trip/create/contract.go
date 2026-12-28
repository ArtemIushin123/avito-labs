//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package create

import (
	"context"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/model"
)

type usecase interface {
	Create(ctx context.Context, input model.CreateTripInput) (*trip.Trip, error)
}
