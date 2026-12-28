package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric"
)

type groupLag struct {
	client *broker.Client
	topic  string
	group  string
}

func ObserveGroupLag(brokers []string, group, topic string, timeout time.Duration, meter metric.Meter, logger *slog.Logger) (func() error, error) {
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithUnit("{message}"))
	if err != nil {
		return nil, fmt.Errorf("create consumer lag gauge: %w", err)
	}
	transport := &broker.Transport{DialTimeout: timeout}
	lag := groupLag{
		client: &broker.Client{Addr: broker.TCP(brokers...), Timeout: timeout, Transport: transport},
		group:  group, topic: topic,
	}
	registration, err := meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		count, err := lag.count(ctx)
		if err != nil {
			logger.WarnContext(ctx, "read kafka consumer lag failed", "error", err)
			return nil
		}
		observer.ObserveInt64(gauge, count)
		return nil
	}, gauge)
	if err != nil {
		return nil, fmt.Errorf("register consumer lag gauge: %w", err)
	}
	return func() error {
		defer transport.CloseIdleConnections()
		return registration.Unregister()
	}, nil
}

func (l groupLag) count(ctx context.Context) (int64, error) {
	partitions, err := l.partitions(ctx)
	if err != nil {
		return 0, err
	}
	commits, err := l.client.OffsetFetch(ctx, &broker.OffsetFetchRequest{
		GroupID: l.group, Topics: map[string][]int{l.topic: partitions},
	})
	if err != nil {
		return 0, fmt.Errorf("fetch committed offsets: %w", err)
	}
	if commits.Error != nil && !errors.Is(commits.Error, broker.GroupIdNotFound) {
		return 0, fmt.Errorf("fetch group offsets: %w", commits.Error)
	}

	offsets := make([]broker.OffsetRequest, 0, 2*len(partitions))
	for _, partition := range partitions {
		offsets = append(offsets, broker.FirstOffsetOf(partition), broker.LastOffsetOf(partition))
	}
	ends, err := l.client.ListOffsets(ctx, &broker.ListOffsetsRequest{
		Topics: map[string][]broker.OffsetRequest{l.topic: offsets},
	})
	if err != nil {
		return 0, fmt.Errorf("list partition offsets: %w", err)
	}
	return lagFromOffsets(commits.Topics[l.topic], ends.Topics[l.topic])
}

func (l groupLag) partitions(ctx context.Context) ([]int, error) {
	metadata, err := l.client.Metadata(ctx, &broker.MetadataRequest{Topics: []string{l.topic}})
	if err != nil {
		return nil, fmt.Errorf("read topic partitions: %w", err)
	}
	for _, topic := range metadata.Topics {
		if topic.Name == l.topic {
			if topic.Error != nil {
				return nil, fmt.Errorf("read command topic: %w", topic.Error)
			}
			partitions := make([]int, 0, len(topic.Partitions))
			for _, partition := range topic.Partitions {
				partitions = append(partitions, partition.ID)
			}
			return partitions, nil
		}
	}
	return nil, fmt.Errorf("command topic %q absent in broker metadata", l.topic)
}

func lagFromOffsets(commits []broker.OffsetFetchPartition, offsets []broker.PartitionOffsets) (int64, error) {
	next := make(map[int]int64, len(commits))
	for _, partition := range commits {
		if partition.Error != nil {
			return 0, fmt.Errorf("read group partition %d offset: %w", partition.Partition, partition.Error)
		}
		next[partition.Partition] = partition.CommittedOffset
	}
	var lag int64
	for _, partition := range offsets {
		if partition.Error != nil {
			return 0, fmt.Errorf("read partition %d boundaries: %w", partition.Partition, partition.Error)
		}
		start := max(partition.FirstOffset, next[partition.Partition])
		lag += max(0, partition.LastOffset-start)
	}
	return lag, nil
}
