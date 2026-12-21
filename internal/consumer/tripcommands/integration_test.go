//go:build integration

package tripcommands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	broker "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/ArtemIushin123/template/internal/infra/kafka"
	"github.com/ArtemIushin123/template/internal/infra/postgres/pgtest"
	"github.com/ArtemIushin123/template/internal/infra/postgres/transaction"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	triprepo "github.com/ArtemIushin123/template/internal/repository/trip"
	"github.com/ArtemIushin123/template/internal/usecase/trip/create"
)

func TestCommandsFromKafka(t *testing.T) {
	address := os.Getenv("BROKER_BROKERS")
	if address == "" {
		t.Fatal("BROKER_BROKERS is not set: use make test-integration with the lab 5 environment")
	}
	brokers := strings.Split(address, ",")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	suffix := "-" + uuid.NewString()
	topic, dlq, group := commandsTopic+suffix, dlqTopic+suffix, "trip-service"+suffix
	admin := &broker.Client{Addr: broker.TCP(brokers...), Timeout: pgtest.QueryTimeout}
	createTestTopics(t, ctx, admin, 1, topic, dlq)

	pool := pgtest.Pool(t)
	repo := triprepo.New(pool, pgtest.QueryTimeout)
	manager := transaction.New(pool, pgtest.QueryTimeout)
	meter := noop.NewMeterProvider().Meter("test")
	spans := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test")
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	events, err := telemetry.NewTripEvents(logger, meter)
	if err != nil {
		t.Fatal(err)
	}
	first, second := pgtest.NewTrip(t), pgtest.NewTrip(t)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), pgtest.QueryTimeout)
		defer stop()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE driver_id IN ($1, $2)", first.DriverID, second.DriverID); err != nil {
			t.Errorf("delete test trips: %v", err)
		}
	})
	createTrip := create.New(repo, manager, events, time.Now, uuid.New)
	producer, err := kafka.NewProducer(brokers, pgtest.QueryTimeout, meter, tracer, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close() })
	handler, err := New(create.NewCommand(createTrip, repo), producer, dlq, logger, meter)
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := kafka.StartConsumer(t.Context(), brokers, group, topic, pgtest.QueryTimeout, handler.Handle, logger, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := consumer.Shutdown(stopCtx); err != nil {
			t.Error(err)
		}
	})

	commandID, nextID := uuid.New(), uuid.New()
	malformed := []byte(`{"command_id":`)
	firstMessage := commandMessage(t, topic, commandID, first.UserID, first.DriverID)
	nextMessage := commandMessage(t, topic, nextID, second.UserID, second.DriverID)
	for _, message := range []broker.Message{
		firstMessage, firstMessage,
		{Topic: topic, Key: firstMessage.Key, Value: malformed},
		nextMessage,
	} {
		if err := producer.Publish(ctx, message); err != nil {
			t.Fatal(err)
		}
	}

	reader := broker.NewReader(broker.ReaderConfig{Brokers: brokers, Topic: dlq, Dialer: &broker.Dialer{Timeout: pgtest.QueryTimeout}})
	t.Cleanup(func() { _ = reader.Close() })
	dead, err := reader.FetchMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dead.Value, malformed) || !bytes.Equal(dead.Key, firstMessage.Key) {
		t.Fatalf("unexpected DLQ message: %s", dead.Value)
	}
	waitForCommit(t, ctx, admin, topic, group, 0, 4)
	assertTrips(t, ctx, pool, commandID, nextID, first.DriverID, second.DriverID)
	waitForKafkaTrace(t, ctx, spans)
}

func createTestTopics(t *testing.T, ctx context.Context, admin *broker.Client, partitions int, names ...string) {
	t.Helper()
	configs := make([]broker.TopicConfig, 0, len(names))
	for _, name := range names {
		configs = append(configs, broker.TopicConfig{Topic: name, NumPartitions: partitions, ReplicationFactor: 1})
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), pgtest.QueryTimeout)
		defer cancel()
		res, err := admin.DeleteTopics(cleanup, &broker.DeleteTopicsRequest{Topics: names})
		if err != nil {
			t.Errorf("delete test topics: %v", err)
			return
		}
		for name, err := range res.Errors {
			if err != nil {
				t.Errorf("delete test topic %s: %v", name, err)
			}
		}
	})
	res, err := admin.CreateTopics(ctx, &broker.CreateTopicsRequest{Topics: configs})
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range res.Errors {
		if err != nil {
			t.Fatalf("create test topic %s: %v", name, err)
		}
	}
}

func commandMessage(t *testing.T, topic string, id, user, driver uuid.UUID) broker.Message {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"command_id": id, "user_id": user, "driver_id": driver,
		"price": 1450, "issued_at": "2026-08-24T12:00:00Z",
		"start_point": map[string]float64{latitude: 59.9398, longitude: 30.3146},
		"end_point":   map[string]float64{latitude: 59.9290, longitude: 30.3626},
	})
	if err != nil {
		t.Fatal(err)
	}
	return broker.Message{
		Topic: topic, Key: []byte(driver.String()), Value: body,
		Headers: []broker.Header{{Key: "content-type", Value: []byte("application/json")}},
	}
}

func waitForCommit(t *testing.T, ctx context.Context, admin *broker.Client, topic, group string, partition int, offset int64) {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		res, err := admin.OffsetFetch(ctx, &broker.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: {partition}}})
		if err == nil && res.Error == nil {
			partitions := res.Topics[topic]
			if len(partitions) == 1 && partitions[0].Error == nil && partitions[0].CommittedOffset == offset {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("consumer did not commit partition %d offset %d: %v, last fetch: %+v / %v",
				partition, offset, ctx.Err(), res, err)
		case <-tick.C:
		}
	}
}

func waitForKafkaTrace(t *testing.T, ctx context.Context, recorder *tracetest.SpanRecorder) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		published := make(map[trace.SpanID]trace.TraceID)
		spans := recorder.Ended()
		for _, span := range spans {
			if span.Name() == "publish" {
				published[span.SpanContext().SpanID()] = span.SpanContext().TraceID()
			}
		}
		for _, span := range spans {
			if span.Name() == "consume" && span.Parent().IsRemote() &&
				published[span.Parent().SpanID()] == span.SpanContext().TraceID() {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("Kafka publish and consume spans did not form one trace")
		case <-tick.C:
		}
	}
}

func TestPartitionRecoversAfterDLQReturns(t *testing.T) {
	address := os.Getenv("BROKER_BROKERS")
	if address == "" {
		t.Fatal("BROKER_BROKERS is not set")
	}
	brokers := strings.Split(address, ",")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	suffix := "-" + uuid.NewString()
	topic, dlq, group := commandsTopic+suffix, dlqTopic+suffix, "trip-service"+suffix
	admin := &broker.Client{Addr: broker.TCP(brokers...), Timeout: pgtest.QueryTimeout}
	createTestTopics(t, ctx, admin, 2, topic)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	meter := noop.NewMeterProvider().Meter("test")
	tracer := sdktrace.NewTracerProvider().Tracer("test")
	producer, err := kafka.NewProducer(brokers, pgtest.QueryTimeout, meter, tracer, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close() })
	creator := NewMockcommandCreator(gomock.NewController(t))
	commandID, nextID := uuid.New(), uuid.New()
	creator.EXPECT().CreateFromCommand(gomock.Any(), commandID, gomock.Any()).Return(false, nil).Times(2)
	creator.EXPECT().CreateFromCommand(gomock.Any(), nextID, gomock.Any()).Return(false, nil)
	handler, err := New(creator, producer, dlq, logger, meter)
	if err != nil {
		t.Fatal(err)
	}

	var handled atomic.Int32
	failed := make(chan error, 1)
	consume := func(ctx context.Context, message broker.Message) func(context.Context) error {
		deliver := handler.Handle(ctx, message)
		if message.Partition != 0 || message.Offset != 0 {
			return deliver
		}
		handled.Add(1)
		if deliver == nil {
			failed <- errors.New("malformed command did not prepare a DLQ record")
			return nil
		}
		return func(ctx context.Context) error {
			err := deliver(ctx)
			if err != nil {
				select {
				case failed <- err:
				default:
				}
			}
			return err
		}
	}
	consumer, err := kafka.StartConsumer(t.Context(), brokers, group, topic, pgtest.QueryTimeout, consume, logger, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := consumer.Shutdown(stopCtx); err != nil {
			t.Error(err)
		}
	})

	valid := commandMessage(t, topic, commandID, uuid.New(), uuid.New())
	writer := &broker.Writer{
		Addr: broker.TCP(brokers...), Topic: topic, BatchSize: 1, RequiredAcks: broker.RequireAll,
		Balancer: broker.BalancerFunc(func(message broker.Message, _ ...int) int { return message.Partition }),
	}
	t.Cleanup(func() { _ = writer.Close() })
	write := func(message broker.Message) {
		t.Helper()
		message.Topic = ""
		if err := writer.WriteMessages(ctx, message); err != nil {
			t.Fatal(err)
		}
	}
	valid.Partition = 1
	write(valid)
	waitForCommit(t, ctx, admin, topic, group, 1, 1)
	malformed := []byte(`{"command_id":`)
	write(broker.Message{Partition: 0, Value: malformed})
	select {
	case err := <-failed:
		if !errors.Is(err, broker.UnknownTopicOrPartition) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected error publishing to missing DLQ: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("failed command was not handled")
	}
	write(valid)
	write(commandMessage(t, topic, nextID, uuid.New(), uuid.New()))
	waitForCommit(t, ctx, admin, topic, group, 1, 2)

	offsets, err := admin.OffsetFetch(ctx, &broker.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: {0}}})
	if err != nil || offsets.Error != nil || len(offsets.Topics[topic]) != 1 || offsets.Topics[topic][0].CommittedOffset != -1 {
		t.Fatalf("failed partition must remain uncommitted: %+v, %v", offsets, err)
	}
	createTestTopics(t, ctx, admin, 1, dlq)
	waitForCommit(t, ctx, admin, topic, group, 0, 2)
	reader := broker.NewReader(broker.ReaderConfig{Brokers: brokers, Topic: dlq, Dialer: &broker.Dialer{Timeout: pgtest.QueryTimeout}})
	t.Cleanup(func() { _ = reader.Close() })
	dead, err := reader.FetchMessage(ctx)
	if err != nil || !bytes.Equal(dead.Value, malformed) {
		t.Fatalf("unexpected DLQ message after recovery: %s (%v)", dead.Value, err)
	}
	if attempts := handled.Load(); attempts != 1 {
		t.Fatalf("malformed record was handled %d times, want 1", attempts)
	}
}

func assertTrips(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id, nextID, driver, nextDriver uuid.UUID) {
	t.Helper()
	for _, pair := range [][2]uuid.UUID{{id, driver}, {nextID, nextDriver}} {
		var got uuid.UUID
		err := pool.QueryRow(ctx, `SELECT trips.driver_id
			FROM processed_commands JOIN trips ON trips.id = processed_commands.trip_id
			WHERE command_id = $1`, pair[0]).Scan(&got)
		if err != nil || got != pair[1] {
			t.Fatalf("command %s: driver=%s, error=%v", pair[0], got, err)
		}
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id = $1", driver).Scan(&count); err != nil || count != 1 {
		t.Fatalf("trips after duplicate = %d, error = %v", count, err)
	}
}
