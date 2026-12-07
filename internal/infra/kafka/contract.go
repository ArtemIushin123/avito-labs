//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}

package kafka

import (
	"context"

	broker "github.com/segmentio/kafka-go"
)

type publisher interface {
	Publish(ctx context.Context, message broker.Message) error
}
