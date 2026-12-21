package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"

	"github.com/ArtemIushin123/template/internal/config"
	"github.com/ArtemIushin123/template/internal/consumer/tripcommands"
	"github.com/ArtemIushin123/template/internal/gateway/push"
	grpcserver "github.com/ArtemIushin123/template/internal/grpc/server"
	grpctrip "github.com/ArtemIushin123/template/internal/grpc/trip"
	gadd "github.com/ArtemIushin123/template/internal/grpc/trip/addposition"
	gcreate "github.com/ArtemIushin123/template/internal/grpc/trip/create"
	gfinish "github.com/ArtemIushin123/template/internal/grpc/trip/finish"
	gget "github.com/ArtemIushin123/template/internal/grpc/trip/get"
	glist "github.com/ArtemIushin123/template/internal/grpc/trip/listpositions"
	"github.com/ArtemIushin123/template/internal/http/health"
	"github.com/ArtemIushin123/template/internal/http/middleware"
	hposition "github.com/ArtemIushin123/template/internal/http/position/create"
	hpositionlist "github.com/ArtemIushin123/template/internal/http/position/list"
	"github.com/ArtemIushin123/template/internal/http/router"
	hcreate "github.com/ArtemIushin123/template/internal/http/trip/create"
	hfinish "github.com/ArtemIushin123/template/internal/http/trip/finish"
	hget "github.com/ArtemIushin123/template/internal/http/trip/get"
	"github.com/ArtemIushin123/template/internal/infra/clock"
	"github.com/ArtemIushin123/template/internal/infra/kafka"
	"github.com/ArtemIushin123/template/internal/infra/postgres"
	"github.com/ArtemIushin123/template/internal/infra/postgres/transaction"
	"github.com/ArtemIushin123/template/internal/infra/retry"
	"github.com/ArtemIushin123/template/internal/infra/telemetry"
	triprepo "github.com/ArtemIushin123/template/internal/repository/trip"
	uposition "github.com/ArtemIushin123/template/internal/usecase/position/create"
	upositionlist "github.com/ArtemIushin123/template/internal/usecase/position/list"
	ucreate "github.com/ArtemIushin123/template/internal/usecase/trip/create"
	ufinish "github.com/ArtemIushin123/template/internal/usecase/trip/finish"
	uget "github.com/ArtemIushin123/template/internal/usecase/trip/get"
	"github.com/ArtemIushin123/template/internal/worker/outbox"
	"github.com/ArtemIushin123/template/internal/worker/positions"
)

var version = "dev"

const instrumentationName = "github.com/ArtemIushin123/template"

type Container struct {
	Server *http.Server
	GRPC   *grpcserver.Server
	Logger *slog.Logger

	outbox                *outbox.Worker
	pushClient            *push.Client
	producer              *kafka.Producer
	consumer              *kafka.Consumer
	positionWorkers       *positions.Pool
	positionScanner       *positions.Scanner
	db                    *pgxpool.Pool
	stopActiveTripsMetric func()
	stopGroupLag          func() error
	shutdownTelemetry     func(context.Context) error
}

func New(ctx context.Context, cfg *config.Config) (*Container, error) {
	logger, err := telemetry.NewLogger(cfg.LogLevel, cfg.OtelServiceName)
	if err != nil {
		return nil, fmt.Errorf("create logger: %w", err)
	}

	shutdownTelemetry, err := telemetry.Setup(ctx, logger, version)
	if err != nil {
		return nil, fmt.Errorf("setup telemetry: %w", err)
	}

	c, err := build(ctx, cfg, logger)
	if err != nil {
		_ = shutdownTelemetry(ctx)
		return nil, err
	}
	c.shutdownTelemetry = shutdownTelemetry

	return c, nil
}

func build(ctx context.Context, cfg *config.Config, logger *slog.Logger) (_ *Container, err error) {
	pool, err := postgres.NewPool(ctx, postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	defer func() {
		if err != nil {
			pool.Close()
		}
	}()

	meter := otel.Meter(instrumentationName)
	tracer := otel.Tracer(instrumentationName)

	events, err := telemetry.NewTripEvents(logger, meter)
	if err != nil {
		return nil, fmt.Errorf("create trip events: %w", err)
	}
	policy := brokerPolicy(cfg)
	brokerRetry, err := retry.New(policy, clock.Clock{}, "kafka", meter)
	if err != nil {
		return nil, err
	}
	producer, err := kafka.NewProducer(cfg.BrokerBrokers, cfg.BrokerRequestTimeout, meter, tracer, brokerRetry)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = producer.Close()
		}
	}()

	protection, err := pushProtection(cfg, meter)
	if err != nil {
		return nil, err
	}
	brokerEvents, err := kafka.NewTripEvents(producer, cfg.TripEventsTopic, logger, meter)
	if err != nil {
		return nil, err
	}
	httpMetrics, err := middleware.NewMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("create http metrics: %w", err)
	}

	positionRequests, err := telemetry.NewPositionRequests(logger, meter)
	if err != nil {
		return nil, fmt.Errorf("create position request metrics: %w", err)
	}
	manager := transaction.New(pool, cfg.DatabaseTransactionTimeout)
	repo := triprepo.New(pool, cfg.DatabaseQueryTimeout)

	batchTimeout := cfg.DatabaseTransactionTimeout + time.Duration(cfg.OutboxBatchSize)*(cfg.BrokerRequestTimeout+cfg.DatabaseQueryTimeout)
	publisher, err := outbox.New(repo, transaction.New(pool, batchTimeout), brokerEvents, policy, meter)
	if err != nil {
		return nil, err
	}
	createUsecase := ucreate.New(repo, manager, events, now, uuid.New)
	commandHandler, err := tripcommands.New(ucreate.NewCommand(createUsecase, repo), producer, cfg.TripCommandsDLQTopic, logger, meter)
	if err != nil {
		return nil, err
	}
	finishUsecase := ufinish.New(repo, manager, events, now)
	getUsecase := uget.New(repo)
	positionQueue := positions.NewQueue(cfg.PositionQueueSize, positionRequests)
	positionUsecase := uposition.New(repo, manager, events, positionQueue, now)
	listPositionsUsecase := upositionlist.New(repo)

	rpc, err := grpcserver.New(grpctrip.New(
		gcreate.New(createUsecase), gget.New(getUsecase), gfinish.New(finishUsecase),
		gadd.New(positionUsecase), glist.New(listPositionsUsecase),
	), logger, meter, tracer)
	if err != nil {
		return nil, err
	}

	handler := router.New(
		hcreate.New(createUsecase),
		hget.New(getUsecase),
		hfinish.New(finishUsecase),
		hposition.New(positionUsecase),
		hpositionlist.New(listPositionsUsecase),
		health.New(pool, cfg.DatabaseConnectTimeout),
		logger,
		httpMetrics,
	)

	stopActiveTripsMetric, err := telemetry.ObserveActiveTrips(logger, meter, repo)
	if err != nil {
		return nil, err
	}
	pushClient, err := push.New(cfg.PushGRPCAddr, cfg.PushRequestTimeout, positionRequests, meter, &protection)
	if err != nil {
		stopActiveTripsMetric()
		return nil, fmt.Errorf("create push client: %w", err)
	}
	stopGroupLag, err := kafka.ObserveGroupLag(cfg.BrokerBrokers, cfg.ConsumerGroup, cfg.TripCommandsTopic,
		cfg.BrokerRequestTimeout, meter, logger)
	if err != nil {
		stopActiveTripsMetric()
		_ = pushClient.Close()
		return nil, err
	}
	backgroundCtx := context.WithoutCancel(ctx)
	consumer, err := kafka.StartConsumer(backgroundCtx, cfg.BrokerBrokers, cfg.ConsumerGroup,
		cfg.TripCommandsTopic, cfg.BrokerRequestTimeout, commandHandler.Handle, logger, tracer)
	if err != nil {
		stopActiveTripsMetric()
		_ = pushClient.Close()
		_ = stopGroupLag()
		return nil, err
	}

	publisher.Start(backgroundCtx, clock.Clock{}, cfg.OutboxPollInterval, cfg.OutboxBatchSize, logger)
	positionWorkers := positions.StartPool(backgroundCtx, positionQueue, pushClient, positionRequests,
		logger, tracer, cfg.PositionWorkers, cfg.PushRequestTimeout)
	positionScanner := positions.StartScanner(backgroundCtx, positionQueue, repo, logger,
		tracer, cfg.PositionCheckInterval, cfg.PositionStaleAfter)

	return &Container{
		outbox: publisher,
		Server: &http.Server{
			Addr:              cfg.HTTPAddr,
			Handler:           handler,
			ReadTimeout:       cfg.HTTPReadTimeout,
			ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
			WriteTimeout:      cfg.HTTPWriteTimeout,
			IdleTimeout:       cfg.HTTPIdleTimeout,
		},
		Logger:                logger,
		GRPC:                  rpc,
		db:                    pool,
		pushClient:            pushClient,
		producer:              producer,
		consumer:              consumer,
		positionWorkers:       positionWorkers,
		positionScanner:       positionScanner,
		stopActiveTripsMetric: stopActiveTripsMetric,
		stopGroupLag:          stopGroupLag,
	}, nil
}

func (c *Container) Shutdown(ctx context.Context) error {
	var shutdownErrors []error

	grpcDone := make(chan error, 1)
	go func() { grpcDone <- c.GRPC.Shutdown(ctx) }()
	if err := c.Server.Shutdown(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("graceful shutdown timed out, forcing close: %w", err))
		if closeErr := c.Server.Close(); closeErr != nil {
			shutdownErrors = append(shutdownErrors, closeErr)
		}
	}
	if err := <-grpcDone; err != nil {
		shutdownErrors = append(shutdownErrors, err)
	}
	if err := c.outbox.Shutdown(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, err)
	}
	if err := c.consumer.Shutdown(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, err)
	}
	if err := waitForClose(ctx, c.stopGroupLag); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("stop consumer lag metric: %w", err))
	}

	if err := c.positionScanner.Shutdown(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("stop position scanner: %w", err))
	}
	if err := c.positionWorkers.Shutdown(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("stop position workers: %w", err))
	}
	if err := c.pushClient.Close(); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("close push client: %w", err))
	}
	if err := waitForClose(ctx, c.producer.Close); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("close kafka producer: %w", err))
	}
	c.stopActiveTripsMetric()
	if err := waitForClose(ctx, func() error { c.db.Close(); return nil }); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("close pool: %w", err))
	}

	if err := c.shutdownTelemetry(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("stop telemetry: %w", err))
	}

	return errors.Join(shutdownErrors...)
}

func now() time.Time {
	return time.Now().UTC()
}

func waitForClose(ctx context.Context, closeResource func() error) error {
	done := make(chan error, 1)
	go func() { done <- closeResource() }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
