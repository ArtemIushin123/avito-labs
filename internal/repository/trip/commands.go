package trip

import (
	"context"
	"errors"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/infra/postgres/transaction"
)

func (r *Repository) CreateForCommand(ctx context.Context, commandID uuid.UUID, tr *trip.Trip) (bool, error) {
	if _, ok := transaction.CheckTransaction(ctx); !ok {
		return false, errors.New("creating a trip for a command requires a transaction")
	}

	const reserveCommand = `WITH accepted_command AS (
		INSERT INTO processed_commands (command_id, trip_id)
		VALUES (?, ?)
		ON CONFLICT (command_id) DO NOTHING
		RETURNING command_id
	)`
	values := fromDomain(tr).values()
	acceptedTrip := squirrel.Select().
		Column(squirrel.Expr(squirrel.Placeholders(len(values)), values...)).
		From("accepted_command")
	return r.insertTrip(ctx, r.tripInsert().Prefix(reserveCommand, commandID, tr.ID).Select(acceptedTrip))
}
