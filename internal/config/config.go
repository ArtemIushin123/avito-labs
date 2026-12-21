package config

import (
	"fmt"
	"math"
	"net"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	GRPCAddr              string        `env:"GRPC_ADDR" env-required:"true"`
	HTTPAddr              string        `env:"HTTP_ADDR" env-required:"true"`
	HTTPReadTimeout       time.Duration `env:"HTTP_READ_TIMEOUT" env-required:"true"`
	HTTPReadHeaderTimeout time.Duration `env:"HTTP_READ_HEADER_TIMEOUT" env-required:"true"`
	HTTPWriteTimeout      time.Duration `env:"HTTP_WRITE_TIMEOUT" env-required:"true"`
	HTTPIdleTimeout       time.Duration `env:"HTTP_IDLE_TIMEOUT" env-required:"true"`

	LogLevel        string        `env:"LOG_LEVEL" env-required:"true"`
	OtelServiceName string        `env:"OTEL_SERVICE_NAME" env-default:"trip-service"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" env-required:"true"`

	DatabaseURL                string        `env:"DATABASE_URL" env-required:"true"`
	DatabaseMaxConns           int32         `env:"DATABASE_MAX_CONNS" env-required:"true"`
	DatabaseMinConns           int32         `env:"DATABASE_MIN_CONNS" env-required:"true"`
	DatabaseMaxConnLifetime    time.Duration `env:"DATABASE_MAX_CONN_LIFETIME" env-required:"true"`
	DatabaseConnectTimeout     time.Duration `env:"DATABASE_CONNECT_TIMEOUT" env-required:"true"`
	DatabaseQueryTimeout       time.Duration `env:"DATABASE_QUERY_TIMEOUT" env-required:"true"`
	DatabaseTransactionTimeout time.Duration `env:"DATABASE_TRANSACTION_TIMEOUT" env-required:"true"`

	PositionCheckInterval time.Duration `env:"POSITION_CHECK_INTERVAL"`
	PositionStaleAfter    time.Duration `env:"POSITION_STALE_AFTER"`
	PositionWorkers       int           `env:"POSITION_WORKERS"`
	PositionQueueSize     int           `env:"POSITION_QUEUE_SIZE"`
	PushGRPCAddr          string        `env:"PUSH_GRPC_ADDR" env-required:"true"`
	PushRequestTimeout    time.Duration `env:"PUSH_REQUEST_TIMEOUT"`

	BrokerBrokers        []string      `env:"BROKER_BROKERS" env-required:"true"`
	BrokerRequestTimeout time.Duration `env:"BROKER_REQUEST_TIMEOUT" env-required:"true"`
	TripEventsTopic      string        `env:"TRIP_EVENTS_TOPIC" env-required:"true"`
	TripCommandsTopic    string        `env:"TRIP_COMMANDS_TOPIC" env-required:"true"`
	TripCommandsDLQTopic string        `env:"TRIP_COMMANDS_DLQ_TOPIC" env-required:"true"`
	ConsumerGroup        string        `env:"CONSUMER_GROUP" env-required:"true"`

	PushRetryMaxAttempts        int           `env:"PUSH_RETRY_MAX_ATTEMPTS" env-required:"true"`
	PushBackoffInitial          time.Duration `env:"PUSH_BACKOFF_INITIAL" env-required:"true"`
	PushBackoffMax              time.Duration `env:"PUSH_BACKOFF_MAX" env-required:"true"`
	PushBackoffMultiplier       float64       `env:"PUSH_BACKOFF_MULTIPLIER" env-required:"true"`
	PushBackoffJitter           float64       `env:"PUSH_BACKOFF_JITTER" env-required:"true"`
	BrokerRetryMaxAttempts      int           `env:"BROKER_RETRY_MAX_ATTEMPTS" env-required:"true"`
	BrokerBackoffInitial        time.Duration `env:"BROKER_BACKOFF_INITIAL" env-required:"true"`
	BrokerBackoffMax            time.Duration `env:"BROKER_BACKOFF_MAX" env-required:"true"`
	BrokerBackoffMultiplier     float64       `env:"BROKER_BACKOFF_MULTIPLIER" env-required:"true"`
	BrokerBackoffJitter         float64       `env:"BROKER_BACKOFF_JITTER" env-required:"true"`
	PushRateLimitRPS            int           `env:"PUSH_RATE_LIMIT_RPS" env-required:"true"`
	PushRateLimitBurst          int           `env:"PUSH_RATE_LIMIT_BURST" env-required:"true"`
	PushBreakerFailureThreshold int           `env:"PUSH_BREAKER_FAILURE_THRESHOLD" env-required:"true"`
	PushBreakerOpenTimeout      time.Duration `env:"PUSH_BREAKER_OPEN_TIMEOUT" env-required:"true"`
	PushBreakerSuccessThreshold int           `env:"PUSH_BREAKER_SUCCESS_THRESHOLD" env-required:"true"`
	OutboxPollInterval          time.Duration `env:"OUTBOX_POLL_INTERVAL" env-required:"true"`
	OutboxBatchSize             int           `env:"OUTBOX_BATCH_SIZE" env-required:"true"`
}

func Load() (*Config, error) {
	var config Config

	if err := cleanenv.ReadEnv(&config); err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	if err := validate(&config); err != nil {
		return nil, fmt.Errorf("invalid values in config: %w", err)
	}

	return &config, nil
}

func validate(config *Config) error {
	checks := []struct {
		name  string
		value time.Duration
	}{
		{"PUSH_BACKOFF_INITIAL", config.PushBackoffInitial},
		{"PUSH_BACKOFF_MAX", config.PushBackoffMax},
		{"BROKER_BACKOFF_INITIAL", config.BrokerBackoffInitial},
		{"BROKER_BACKOFF_MAX", config.BrokerBackoffMax},
		{"PUSH_BREAKER_OPEN_TIMEOUT", config.PushBreakerOpenTimeout},
		{"OUTBOX_POLL_INTERVAL", config.OutboxPollInterval},
		{"HTTP_READ_TIMEOUT", config.HTTPReadTimeout},
		{"HTTP_READ_HEADER_TIMEOUT", config.HTTPReadHeaderTimeout},
		{"HTTP_WRITE_TIMEOUT", config.HTTPWriteTimeout},
		{"HTTP_IDLE_TIMEOUT", config.HTTPIdleTimeout},
		{"SHUTDOWN_TIMEOUT", config.ShutdownTimeout},
		{"DATABASE_MAX_CONN_LIFETIME", config.DatabaseMaxConnLifetime},
		{"DATABASE_CONNECT_TIMEOUT", config.DatabaseConnectTimeout},
		{"DATABASE_QUERY_TIMEOUT", config.DatabaseQueryTimeout},
		{"DATABASE_TRANSACTION_TIMEOUT", config.DatabaseTransactionTimeout},
		{"POSITION_CHECK_INTERVAL", config.PositionCheckInterval},
		{"POSITION_STALE_AFTER", config.PositionStaleAfter},
		{"PUSH_REQUEST_TIMEOUT", config.PushRequestTimeout},
		{"BROKER_REQUEST_TIMEOUT", config.BrokerRequestTimeout},
	}

	for _, c := range checks {
		if c.value <= 0 {
			return fmt.Errorf("%s must be > 0, got %s", c.name, c.value)
		}
	}

	if config.DatabaseMaxConns <= 0 {
		return fmt.Errorf("DATABASE_MAX_CONNS must be > 0, got %d", config.DatabaseMaxConns)
	}
	if config.DatabaseMinConns < 0 {
		return fmt.Errorf("DATABASE_MIN_CONNS must be >= 0, got %d", config.DatabaseMinConns)
	}
	if config.DatabaseMinConns > config.DatabaseMaxConns {
		return fmt.Errorf("DATABASE_MIN_CONNS (%d) must be <= DATABASE_MAX_CONNS (%d)",
			config.DatabaseMinConns, config.DatabaseMaxConns)
	}

	if config.HTTPAddr == "" {
		return fmt.Errorf("HTTP_ADDR must not be empty")
	}
	if config.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL must not be empty")
	}
	if config.PositionWorkers <= 0 {
		return fmt.Errorf("POSITION_WORKERS must be > 0, got %d", config.PositionWorkers)
	}
	if config.PositionQueueSize <= 0 {
		return fmt.Errorf("POSITION_QUEUE_SIZE must be > 0, got %d", config.PositionQueueSize)
	}
	if host, port, err := net.SplitHostPort(config.PushGRPCAddr); err != nil || host == "" || port == "" {
		return fmt.Errorf("PUSH_GRPC_ADDR must be a host:port address")
	}
	for i, addr := range config.BrokerBrokers {
		addr = strings.TrimSpace(addr)
		if host, port, err := net.SplitHostPort(addr); err != nil || host == "" || port == "" {
			return fmt.Errorf("BROKER_BROKERS must contain comma-separated host:port addresses")
		}
		config.BrokerBrokers[i] = addr
	}
	if len(config.BrokerBrokers) == 0 {
		return fmt.Errorf("BROKER_BROKERS must not be empty")
	}
	return validateResilience(config)
}

func validateResilience(c *Config) error {
	for name, value := range map[string]int{
		"PUSH_RETRY_MAX_ATTEMPTS":        c.PushRetryMaxAttempts,
		"BROKER_RETRY_MAX_ATTEMPTS":      c.BrokerRetryMaxAttempts,
		"PUSH_RATE_LIMIT_RPS":            c.PushRateLimitRPS,
		"PUSH_RATE_LIMIT_BURST":          c.PushRateLimitBurst,
		"PUSH_BREAKER_FAILURE_THRESHOLD": c.PushBreakerFailureThreshold,
		"PUSH_BREAKER_SUCCESS_THRESHOLD": c.PushBreakerSuccessThreshold,
		"OUTBOX_BATCH_SIZE":              c.OutboxBatchSize,
	} {
		if value <= 0 {
			return fmt.Errorf("%s must be positive", name)
		}
	}
	for _, p := range []struct {
		prefix             string
		initial, max       time.Duration
		multiplier, jitter float64
	}{
		{"PUSH", c.PushBackoffInitial, c.PushBackoffMax, c.PushBackoffMultiplier, c.PushBackoffJitter},
		{"BROKER", c.BrokerBackoffInitial, c.BrokerBackoffMax, c.BrokerBackoffMultiplier, c.BrokerBackoffJitter},
	} {
		if p.initial > p.max {
			return fmt.Errorf("%s_BACKOFF_MAX must be >= initial", p.prefix)
		}
		if !(p.multiplier > 1) || math.IsInf(p.multiplier, 1) {
			return fmt.Errorf("%s_BACKOFF_MULTIPLIER must be finite and > 1", p.prefix)
		}
		if !(p.jitter > 0 && p.jitter <= 1) {
			return fmt.Errorf("%s_BACKOFF_JITTER must be in (0,1]", p.prefix)
		}
	}
	return nil
}
