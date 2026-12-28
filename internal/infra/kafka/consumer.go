package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const maxConcurrentCommands = 3

type Consumer struct {
	config   broker.ConsumerGroupConfig
	group    *broker.ConsumerGroup
	handle   func(context.Context, broker.Message) func(context.Context) error
	logger   *slog.Logger
	tracer   trace.Tracer
	slots    chan struct{}
	stopPoll context.CancelFunc
	abort    context.CancelFunc
	done     chan struct{}
}

func StartConsumer(
	ctx context.Context,
	brokers []string,
	groupID, topic string,
	timeout time.Duration,
	handle func(context.Context, broker.Message) func(context.Context) error,
	logger *slog.Logger,
	tracer trace.Tracer,
) (*Consumer, error) {
	cfg := broker.ConsumerGroupConfig{
		ID: groupID, Brokers: brokers, Topics: []string{topic},
		Dialer: &broker.Dialer{Timeout: timeout}, Timeout: timeout,
		StartOffset: broker.FirstOffset,
	}
	group, err := broker.NewConsumerGroup(cfg)
	if err != nil {
		return nil, fmt.Errorf("create trip command consumer group: %w", err)
	}

	workCtx, abort := context.WithCancel(ctx)
	pollCtx, stopPoll := context.WithCancel(workCtx)
	c := &Consumer{
		config: cfg, group: group, handle: handle, logger: logger, tracer: tracer, slots: make(chan struct{}, maxConcurrentCommands),
		stopPoll: stopPoll, abort: abort, done: make(chan struct{}),
	}
	go c.run(pollCtx, workCtx)
	return c, nil
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.stopPoll()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.abort()
		return fmt.Errorf("stop trip command consumer: %w", ctx.Err())
	}
}

func (c *Consumer) run(pollCtx, workCtx context.Context) {
	c.logger.InfoContext(workCtx, "kafka consumer started")
	defer close(c.done)
	defer c.logger.InfoContext(workCtx, "kafka consumer stopped")
	defer c.abort()
	defer func() { _ = c.group.Close() }()
	var readers sync.WaitGroup
	defer readers.Wait()
	for pollCtx.Err() == nil {
		generation, err := c.group.Next(pollCtx)
		if pollCtx.Err() != nil {
			return
		}
		if err != nil {
			c.logger.WarnContext(pollCtx, "kafka consumer group unavailable", "error", err)
			continue
		}
		for topic, assignments := range generation.Assignments {
			for _, assignment := range assignments {
				readers.Add(1)
				generation.Start(func(generationCtx context.Context) {
					defer readers.Done()
					c.readPartition(generationCtx, pollCtx, workCtx, generation, topic, assignment)
					select {
					case <-generationCtx.Done():
					case <-pollCtx.Done():
					}
				})
			}
		}
	}
}

func (c *Consumer) readPartition(
	generationCtx, pollCtx, workCtx context.Context,
	generation *broker.Generation,
	topic string,
	assignment broker.PartitionAssignment,
) {
	fetchCtx, cancel := context.WithCancel(generationCtx)
	defer cancel()
	stop := context.AfterFunc(pollCtx, cancel)
	defer stop()
	if pollCtx.Err() != nil || fetchCtx.Err() != nil {
		return
	}

	reader := broker.NewReader(broker.ReaderConfig{
		Brokers: c.config.Brokers, Topic: topic, Partition: assignment.ID, Dialer: c.config.Dialer,
		QueueCapacity: 1, MaxWait: c.config.Timeout, ReadBatchTimeout: c.config.Timeout,
	})
	defer func() { _ = reader.Close() }()
	if err := reader.SetOffset(assignment.Offset); err != nil {
		c.logger.ErrorContext(workCtx, "set kafka reader offset failed", "partition", assignment.ID, "error", err)
		return
	}

	for pollCtx.Err() == nil && fetchCtx.Err() == nil {
		message, err := reader.FetchMessage(fetchCtx)
		if err != nil {
			if fetchCtx.Err() != nil {
				return
			}
			c.logger.WarnContext(workCtx, "fetch kafka command failed", "partition", assignment.ID, "error", err)
			continue
		}
		if !c.process(fetchCtx, workCtx, generation, message) {
			return
		}
	}
}

func (c *Consumer) process(fetchCtx, workCtx context.Context, generation *broker.Generation, message broker.Message) bool {
	select {
	case c.slots <- struct{}{}:
	case <-fetchCtx.Done():
		return false
	}
	if fetchCtx.Err() != nil {
		<-c.slots
		return false
	}

	ctx, span := c.tracer.Start(extractTrace(workCtx, message), "consume",
		trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(destinationName.String(message.Topic)))
	defer span.End()

	sendToDLQ := c.handle(ctx, message)
	<-c.slots
	if sendToDLQ != nil {
		if err := c.acknowledge(ctx, fetchCtx, message, "publish to dlq", sendToDLQ); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "kafka command was not acknowledged")
			return false
		}
	}

	offsets := map[string]map[int]int64{message.Topic: {message.Partition: message.Offset + 1}}
	if err := c.acknowledge(ctx, fetchCtx, message, "commit offset", func(context.Context) error {
		return generation.CommitOffsets(offsets)
	}); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "commit kafka command offset failed")
		return false
	}
	return true
}

func (c *Consumer) acknowledge(
	ctx, fetchCtx context.Context,
	message broker.Message,
	operation string,
	complete func(context.Context) error,
) error {
	err := complete(ctx)
	if err == nil {
		return nil
	}
	ticker := time.NewTicker(c.config.Timeout)
	defer ticker.Stop()
	for err != nil {
		c.logger.WarnContext(ctx, "kafka command acknowledgement failed", "operation", operation,
			"partition", message.Partition, "offset", message.Offset, "error", err)
		select {
		case <-fetchCtx.Done():
			return err
		case <-ticker.C:
			if fetchCtx.Err() != nil {
				return err
			}
			err = complete(ctx)
		}
	}
	return nil
}
