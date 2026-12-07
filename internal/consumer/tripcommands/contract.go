//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package tripcommands

import (
	"context"

	"github.com/google/uuid"
	broker "github.com/segmentio/kafka-go"

	"github.com/ArtemIushin123/template/internal/model"
)

type commandCreator interface {
	CreateFromCommand(ctx context.Context, id uuid.UUID, in model.CreateTripInput) (bool, error)
}

type publisher interface {
	Publish(ctx context.Context, message broker.Message) error
}
