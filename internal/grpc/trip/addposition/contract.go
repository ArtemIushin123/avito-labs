//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package addposition

import (
	"context"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/model"
)

type usecase interface {
	CreatePosition(ctx context.Context, input model.CreatePositionInput) (*trip.Position, error)
}
