package trip

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/infra/postgres/transaction"
	"github.com/ArtemIushin123/template/internal/model"
)

func (r *Repository) EnqueueCompleted(ctx context.Context, t *trip.Trip) error {
	tx, ok := transaction.CheckTransaction(ctx)
	if !ok {
		return errors.New("outbox insert requires a transaction")
	}
	e, err := model.CompletedEvent(t, *t.FinishedAt)
	if err != nil {
		return fmt.Errorf("encode trip completed: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(id,aggregate_type,aggregate_id,event_type,payload)
 VALUES($1,'trip',$2,$3,$4)`, e.ID, e.TripID, e.Type, e.Payload)
	return err
}

func (r *Repository) Pending(ctx context.Context) (int64, float64, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	var count int64
	var age float64
	err := r.pool.QueryRow(ctx, `SELECT count(*),coalesce(extract(epoch from now()-min(created_at)),0)
 FROM outbox_events WHERE published_at IS NULL`).Scan(&count, &age)
	return count, age, err
}

func (r *Repository) LockBatch(ctx context.Context, limit int) ([]model.OutboxEvent, error) {
	tx, ok := transaction.CheckTransaction(ctx)
	if !ok {
		return nil, errors.New("outbox lock requires a transaction")
	}
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	rows, err := tx.Query(ctx, `SELECT e.id,e.aggregate_id,e.event_type,e.payload,e.attempts
 FROM outbox_events e
 WHERE e.published_at IS NULL AND e.next_attempt_at<=now()
 AND NOT EXISTS (
 SELECT 1 FROM outbox_events older
 WHERE older.aggregate_id=e.aggregate_id AND older.aggregate_type=e.aggregate_type
 AND older.published_at IS NULL AND (older.created_at,older.id)<(e.created_at,e.id))
 ORDER BY e.created_at,e.id LIMIT $1 FOR UPDATE OF e SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[model.OutboxEvent])
}

func (r *Repository) RecordDelivery(ctx context.Context, e model.OutboxEvent, failure error, delay time.Duration) error {
	tx, ok := transaction.CheckTransaction(ctx)
	if !ok {
		return errors.New("delivery update requires a transaction")
	}
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	if failure != nil {
		_, err := tx.Exec(ctx, `UPDATE outbox_events SET attempts=attempts+1,last_error=$2,
 next_attempt_at=clock_timestamp()+$3::interval WHERE id=$1`, e.ID, failure.Error(), delay)
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE outbox_events SET published_at=clock_timestamp(),last_error=NULL WHERE id=$1`, e.ID)
	return err
}
