package kafka

import (
	"context"
	"slices"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
)

const destinationName = attribute.Key("messaging.destination.name")

func injectTrace(ctx context.Context, message broker.Message) broker.Message {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	if len(carrier) == 0 {
		return message
	}
	message.Headers = slices.Clone(message.Headers)
	for key, value := range carrier {
		if !slices.ContainsFunc(message.Headers, func(header broker.Header) bool { return header.Key == key }) {
			message.Headers = append(message.Headers, broker.Header{Key: key, Value: []byte(value)})
		}
	}
	return message
}

func extractTrace(ctx context.Context, message broker.Message) context.Context {
	carrier := propagation.MapCarrier{}
	for _, header := range message.Headers {
		if header.Key == "traceparent" || header.Key == "tracestate" {
			carrier.Set(header.Key, string(header.Value))
		}
	}
	return propagation.TraceContext{}.Extract(ctx, carrier)
}
