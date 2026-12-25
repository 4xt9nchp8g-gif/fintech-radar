package service

import (
	"context"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
)

func CreateObligation(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID int64,
	title string,
	amountCents int64,
	dueDate time.Time,
) (int64, error) {

	params := storage.CreateObligationParams{
		UserID:      userID,
		Title:       title,
		AmountCents: amountCents,
		DueDate: pgtype.Date{
			Time:  dueDate,
			Valid: true,
		},
	}

	id, err := queries.CreateObligation(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("создать обязательство: %w", err)
	}

	if err := InvalidateUserStatus(ctx, rdb, userID); err != nil {
		log.Printf("InvalidateUserStatus: %v", err)
	}

	return id, nil
}
