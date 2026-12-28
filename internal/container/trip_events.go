package container

import (
	"go.opentelemetry.io/otel/metric"

	"github.com/ArtemIushin123/template/internal/config"
	"github.com/ArtemIushin123/template/internal/gateway/push"
	"github.com/ArtemIushin123/template/internal/infra/breaker"
	"github.com/ArtemIushin123/template/internal/infra/clock"
	"github.com/ArtemIushin123/template/internal/infra/ratelimit"
	"github.com/ArtemIushin123/template/internal/infra/retry"
)

func brokerPolicy(c *config.Config) retry.Policy {
	return retry.Policy{Attempts: c.BrokerRetryMaxAttempts, Initial: c.BrokerBackoffInitial, Max: c.BrokerBackoffMax, Multiplier: c.BrokerBackoffMultiplier, Jitter: c.BrokerBackoffJitter}
}

func pushProtection(c *config.Config, meter metric.Meter) (push.Protection, error) {
	clk := clock.Clock{}
	policy := retry.Policy{Attempts: c.PushRetryMaxAttempts, Initial: c.PushBackoffInitial, Max: c.PushBackoffMax, Multiplier: c.PushBackoffMultiplier, Jitter: c.PushBackoffJitter}
	r, err := retry.New(policy, clk, "push", meter)
	if err != nil {
		return push.Protection{}, err
	}
	b, err := ratelimit.New(c.PushRateLimitRPS, c.PushRateLimitBurst, clk, meter)
	if err != nil {
		return push.Protection{}, err
	}
	cb, err := breaker.New(c.PushBreakerFailureThreshold, c.PushBreakerSuccessThreshold, c.PushBreakerOpenTimeout, clk.Now, meter)
	if err != nil {
		return push.Protection{}, err
	}
	return push.Protection{Retry: r, Bucket: b, Breaker: cb, Now: clk.Now}, nil
}
