package create

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/model"
)

type CommandUsecase struct {
	create *Usecase
	repo   commandTripRepository
}

func NewCommand(create *Usecase, repo commandTripRepository) *CommandUsecase {
	return &CommandUsecase{create: create, repo: repo}
}

func (u *CommandUsecase) CreateFromCommand(ctx context.Context, commandID uuid.UUID, in model.CreateTripInput) (bool, error) {
	created, err := u.create.newTrip(in)
	if err != nil {
		return false, fmt.Errorf("create trip from command: %w", err)
	}

	var inserted bool
	err = u.create.tx.Do(ctx, func(ctx context.Context) error {
		var err error
		inserted, err = u.repo.CreateForCommand(ctx, commandID, created)
		if err != nil || !inserted {
			return err
		}
		return u.create.saveHistory(ctx, created)
	})
	if err != nil {
		return false, fmt.Errorf("create trip from command: %w", err)
	}
	if !inserted {
		return true, nil
	}
	u.create.events.TripCreated(ctx, created)
	return false, nil
}
