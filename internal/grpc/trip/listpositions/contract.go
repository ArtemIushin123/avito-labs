//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/domain/trip"
)

type usecase interface {
	ListPositions(ctx context.Context, input uuid.UUID) ([]trip.Position, error)
}
