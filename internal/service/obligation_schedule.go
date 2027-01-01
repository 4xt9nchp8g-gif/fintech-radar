package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
)

// CreateScheduledObligation создаёт плановый платёж, не списывая деньги.
func CreateScheduledObligation(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID int64,
	title string,
	amountCents int64,
	dueDate time.Time,
	recurring bool,
	anchorDay int,
) (int64, error) {
	return CreateCategorizedObligation(ctx, rdb, queries, userID, title, amountCents, dueDate, recurring, anchorDay, "")
}

func CreateCategorizedObligation(
	ctx context.Context, rdb *redis.Client, queries *storage.Queries,
	userID int64, title string, amountCents int64, dueDate time.Time,
	recurring bool, anchorDay int, categoryID string,
) (int64, error) {
	if categoryID != "" && !domain.ValidScheduleCategory(categoryID, false) {
		return 0, errors.New("некорректная категория обязательства")
	}
	title = strings.TrimSpace(title)
	if userID <= 0 || amountCents <= 0 || title == "" ||
		utf8.RuneCountInString(title) > 60 || strings.ContainsAny(title, "\r\n") ||
		dueDate.IsZero() {
		return 0, errors.New("некорректные данные обязательства")
	}
	dueDate = time.Date(dueDate.Year(), dueDate.Month(), dueDate.Day(), 0, 0, 0, 0, time.UTC)
	var anchor pgtype.Int2
	if recurring {
		lastDay := time.Date(dueDate.Year(), dueDate.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if anchorDay < 1 || anchorDay > 31 || dueDate.Day() != min(anchorDay, lastDay) {
			return 0, errors.New("некорректный день ежемесячного платежа")
		}
		anchor = pgtype.Int2{Int16: int16(anchorDay), Valid: true}
	} else if anchorDay != 0 {
		return 0, errors.New("разовый платёж не имеет дня повторения")
	}
	id, err := queries.CreateScheduledObligation(ctx, storage.CreateScheduledObligationParams{
		UserID:      userID,
		Title:       title,
		CategoryID:  categoryID,
		AmountCents: amountCents,
		DueDate:     pgtype.Date{Time: dueDate, Valid: true},
		IsRecurring: recurring,
		AnchorDay:   anchor,
	})
	if err != nil {
		return 0, fmt.Errorf("создать обязательство: %w", err)
	}
	invalidateTransactionCache(ctx, rdb, userID)
	return id, nil
}

// DeleteScheduledObligation удаляет только неоплаченный платёж своего пользователя.
func DeleteScheduledObligation(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID, obligationID int64,
) error {
	if userID <= 0 || obligationID <= 0 {
		return errors.New("некорректный ID")
	}
	_, err := queries.DeleteUnpaidObligation(ctx, storage.DeleteUnpaidObligationParams{
		ID: obligationID, UserID: userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrObligationNotFound
	}
	if err != nil {
		return fmt.Errorf("удалить обязательство: %w", err)
	}
	invalidateTransactionCache(ctx, rdb, userID)
	return nil
}
