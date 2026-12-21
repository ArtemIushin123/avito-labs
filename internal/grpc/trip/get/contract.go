//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package get

import (
	"context"

	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/domain/trip"
)

type usecase interface {
	GetByID(ctx context.Context, input uuid.UUID) (*trip.Trip, error)
}
