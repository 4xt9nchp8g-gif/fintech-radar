package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5/pgtype"
)

// ErrHomeNotConfigured означает, что пользователь
// ещё не сохранил домашнюю геопозицию.
var ErrHomeNotConfigured = errors.New("домашняя геопозиция не настроена")

// Location представляет географическую точку.
type Location struct {
	Latitude  float64
	Longitude float64
}

// Validate проверяет корректность координат.
func (l Location) Validate() error {
	if math.IsNaN(l.Latitude) ||
		l.Latitude < -90 || l.Latitude > 90 {
		return errors.New("некорректная широта")
	}

	if math.IsNaN(l.Longitude) ||
		l.Longitude < -180 || l.Longitude > 180 {
		return errors.New("некорректная долгота")
	}

	return nil
}

// SetHomeLocation сохраняет домашнюю геопозицию пользователя.
func SetHomeLocation(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	location Location,
) error {
	if err := location.Validate(); err != nil {
		return err
	}

	params := storage.SetHomeLocationParams{
		ID: userID,
		HomeLatitude: pgtype.Float8{
			Float64: location.Latitude,
			Valid:   true,
		},
		HomeLongitude: pgtype.Float8{
			Float64: location.Longitude,
			Valid:   true,
		},
	}

	if err := queries.SetHomeLocation(ctx, params); err != nil {
		return fmt.Errorf("сохранить геопозицию: %w", err)
	}

	return nil
}

// GetHomeLocation получает сохранённую домашнюю геопозицию.
func GetHomeLocation(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
) (Location, error) {
	row, err := queries.GetHomeLocation(ctx, userID)
	if err != nil {
		return Location{}, fmt.Errorf("получить геопозицию: %w", err)
	}

	if !row.HomeLatitude.Valid || !row.HomeLongitude.Valid {
		return Location{}, ErrHomeNotConfigured
	}

	return Location{
		Latitude:  row.HomeLatitude.Float64,
		Longitude: row.HomeLongitude.Float64,
	}, nil
}

// DeleteHomeLocation удаляет домашнюю геопозицию пользователя.
func DeleteHomeLocation(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
) error {
	if err := queries.DeleteHomeLocation(ctx, userID); err != nil {
		return fmt.Errorf("удалить геопозицию: %w", err)
	}

	return nil
}
