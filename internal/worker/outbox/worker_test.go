package outbox

import (
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	clocks "github.com/ArtemIushin123/template/internal/infra/clock"
	"github.com/ArtemIushin123/template/internal/infra/retry"
)

func TestShutdown(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		w, err := New(repo, NewMocktransactions(ctrl), NewMockpublisher(ctrl), retry.Policy{}, noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		repo.EXPECT().Pending(gomock.Any()).Return(int64(0), 0.0, nil)
		w.Start(t.Context(), clocks.Clock{}, time.Hour, 10, slog.Default())
		<-time.After(time.Hour + time.Second)
		if err := w.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}
