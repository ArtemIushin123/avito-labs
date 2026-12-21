//go:build integration

package outbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/mock/gomock"

	"github.com/ArtemIushin123/template/internal/infra/postgres/pgtest"
	"github.com/ArtemIushin123/template/internal/infra/postgres/transaction"
	"github.com/ArtemIushin123/template/internal/infra/retry"
	"github.com/ArtemIushin123/template/internal/model"
	triprepo "github.com/ArtemIushin123/template/internal/repository/trip"
)

func isolatedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	root := pgtest.Pool(t)
	schema := "outbox_" + uuid.NewString()
	name := pgx.Identifier{schema}.Sanitize()
	if _, err := root.Exec(t.Context(), "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), pgtest.QueryTimeout)
		defer cancel()
		if _, err := root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg := root.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), "CREATE TABLE outbox_events (LIKE public.outbox_events INCLUDING ALL)"); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestOutboxRecoveryAndReplicas(t *testing.T) {
	pool := isolatedPool(t)
	tx := transaction.New(pool, pgtest.QueryTimeout)
	repo := triprepo.New(pool, pgtest.QueryTimeout)
	pub := NewMockpublisher(gomock.NewController(t))
	makeWorker := func() *Worker {
		w, err := New(repo, tx, pub, retry.Policy{Initial: time.Hour, Multiplier: 2, Max: time.Hour}, noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	a, b := makeWorker(), makeWorker()
	ctx, cancel := context.WithTimeout(t.Context(), pgtest.QueryTimeout)
	defer cancel()
	id, next, tripID := uuid.New(), uuid.New(), uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO outbox_events(id,aggregate_type,aggregate_id,event_type,payload,created_at)
 VALUES($1,'trip',$3,'trip.completed','{}',now()-interval '1 second'),($2,'trip',$3,'trip.completed','{}',now())`, id, next, tripID)
	if err != nil {
		t.Fatal(err)
	}
	poll := func(w *Worker) {
		t.Helper()
		if err := w.Poll(ctx, 10); err != nil {
			t.Fatal(err)
		}
	}
	pub.EXPECT().PublishEvent(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e model.OutboxEvent) error {
		if e.ID != id {
			t.Fatal("out of order")
		}
		return errors.New("offline")
	})
	poll(a)
	var failed bool
	err = pool.QueryRow(ctx, `SELECT published_at IS NULL AND attempts=1 AND last_error='offline' AND next_attempt_at>now() FROM outbox_events WHERE id=$1`, id).Scan(&failed)
	if err != nil || !failed {
		t.Fatalf("failure not persisted: %v", err)
	}
	poll(b)
	if _, err := pool.Exec(ctx, "UPDATE outbox_events SET next_attempt_at=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	pub.EXPECT().PublishEvent(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e model.OutboxEvent) error {
		if e.ID != id || e.Attempts != 1 {
			t.Fatal(e)
		}
		poll(b)
		return nil
	})
	poll(a)
	pub.EXPECT().PublishEvent(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e model.OutboxEvent) error {
		if e.ID != next {
			t.Fatal(e)
		}
		return nil
	})
	poll(b)
	count, _, err := repo.Pending(ctx)
	if err != nil || count != 0 {
		t.Fatalf("pending=%d err=%v", count, err)
	}
}
