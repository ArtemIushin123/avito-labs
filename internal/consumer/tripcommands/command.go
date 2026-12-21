package tripcommands

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ArtemIushin123/template/internal/domain/trip"
	"github.com/ArtemIushin123/template/internal/model"
)

type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type CreateTripCommand struct {
	ID       uuid.UUID    `json:"command_id"`
	UserID   uuid.UUID    `json:"user_id"`
	DriverID uuid.UUID    `json:"driver_id"`
	Start    *coordinates `json:"start_point"`
	End      *coordinates `json:"end_point"`
	Price    *int64       `json:"price"`
	IssuedAt *time.Time   `json:"issued_at"`
}

func decodeCommand(body []byte) (CreateTripCommand, error) {
	var command CreateTripCommand
	if err := json.Unmarshal(body, &command); err != nil {
		return command, fmt.Errorf("decode create trip command: %w", err)
	}
	return command, command.validate()
}

func (c CreateTripCommand) validate() error {
	for _, field := range []struct {
		name string
		id   uuid.UUID
	}{
		{"command_id", c.ID}, {"user_id", c.UserID}, {"driver_id", c.DriverID},
	} {
		if field.id == uuid.Nil {
			return &trip.ValidationError{Field: field.name, Message: "must be a non-empty UUID"}
		}
	}
	if c.Price == nil {
		return &trip.ValidationError{Field: "price", Message: "is required"}
	}
	if c.IssuedAt == nil {
		return &trip.ValidationError{Field: "issued_at", Message: "must be a valid UTC timestamp"}
	}
	if _, offset := c.IssuedAt.Zone(); offset != 0 {
		return &trip.ValidationError{Field: "issued_at", Message: "must be in UTC"}
	}
	for _, field := range []struct {
		name  string
		point *coordinates
	}{
		{"start_point", c.Start}, {"end_point", c.End},
	} {
		if field.point == nil || field.point.Latitude == nil || field.point.Longitude == nil {
			return &trip.ValidationError{Field: field.name, Message: "latitude and longitude are required"}
		}
	}
	return nil
}

func (c CreateTripCommand) input() model.CreateTripInput {
	return model.CreateTripInput{
		UserID: c.UserID, DriverID: c.DriverID, Price: *c.Price,
		StartPoint: trip.Coordinate{Latitude: *c.Start.Latitude, Longitude: *c.Start.Longitude},
		EndPoint:   trip.Coordinate{Latitude: *c.End.Latitude, Longitude: *c.End.Longitude},
	}
}
