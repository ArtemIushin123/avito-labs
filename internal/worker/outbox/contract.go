//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package outbox
package outbox

import (
	"context"
	"time"

	"github.com/ArtemIushin123/template/internal/model"
)

type repository interface {
	Pending(context.Context) (int64, float64, error)
	LockBatch(context.Context, int) ([]model.OutboxEvent, error)
	RecordDelivery(context.Context, model.OutboxEvent, error, time.Duration) error
}
type (
	transactions interface {
		Do(context.Context, func(context.Context) error) error
	}
	publisher interface {
		PublishEvent(context.Context, model.OutboxEvent) error
	}
	clock interface {
		Wait(context.Context, time.Duration) error
	}
)
