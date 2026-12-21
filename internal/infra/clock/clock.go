package clock

import (
	"context"
	"time"
)

type Clock struct{}

func (Clock) Now() time.Time { return time.Now() }
func (Clock) Wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}
