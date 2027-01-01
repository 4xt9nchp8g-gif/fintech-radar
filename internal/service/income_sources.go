package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
)

var (
	ErrIncomeSourceNotFound = errors.New(
		"источник дохода не найден",
	)

	ErrIncomeSourceNotEditable = errors.New(
		"невозможно изменить источник дохода или выбранную дату",
	)
)

// IncomeSourceRequest содержит настройки источника дохода.
type IncomeSourceRequest struct {
	CategoryID     string
	UserID         int64
	Title          string
	AmountCents    int64
	NextIncomeDate time.Time
	Frequency      string
	AnchorDay      int
}

// incomeCalendarDate нормализует календарную дату.
func incomeCalendarDate(date time.Time) time.Time {
	return time.Date(
		date.Year(),
		date.Month(),
		date.Day(),
		0, 0, 0, 0, time.UTC,
	)
}

// validateIncomeSource проверяет настройки источника.
func validateIncomeSource(
	req IncomeSourceRequest,
	dates ...time.Time,
) (IncomeSourceRequest, pgtype.Int2, error) {

	var anchor pgtype.Int2

	req.Title = strings.TrimSpace(req.Title)
	if req.CategoryID != "" && !domain.ValidScheduleCategory(req.CategoryID, true) {
		return req, anchor, errors.New("некорректная категория дохода")
	}

	if req.UserID <= 0 {
		return req, anchor, errors.New("некорректный ID пользователя")
	}

	if req.Title == "" ||
		utf8.RuneCountInString(req.Title) > 60 ||
		strings.ContainsAny(req.Title, "\r\n") {
		return req, anchor, errors.New("некорректное название")
	}

	if req.AmountCents <= 0 {
		return req, anchor, errors.New("сумма должна быть положительной")
	}

	if req.NextIncomeDate.IsZero() {
		return req, anchor, errors.New("некорректная дата дохода")
	}

	req.NextIncomeDate = incomeCalendarDate(req.NextIncomeDate)

	today := userclock.Date(time.Now(), nil)
	if len(dates) > 0 {
		today = dates[0]
	}

	if req.NextIncomeDate.Before(today) {
		return req, anchor, errors.New("дата дохода уже прошла")
	}

	switch req.Frequency {

	case "once", "weekly", "biweekly":

		if req.AnchorDay != 0 {
			return req, anchor, errors.New(
				"день месяца применим только к ежемесячному доходу",
			)
		}

	case "monthly":

		if req.AnchorDay < 1 || req.AnchorDay > 31 {
			return req, anchor, errors.New(
				"некорректный день месяца",
			)
		}

		lastDay := time.Date(
			req.NextIncomeDate.Year(),
			req.NextIncomeDate.Month()+1,
			0, 0, 0, 0, 0, time.UTC,
		).Day()

		if req.NextIncomeDate.Day() != min(req.AnchorDay, lastDay) {
			return req, anchor, errors.New(
				"дата не соответствует дню ежемесячного дохода",
			)
		}

		anchor = pgtype.Int2{
			Int16: int16(req.AnchorDay),
			Valid: true,
		}

	default:
		return req, anchor, errors.New(
			"некорректная периодичность дохода",
		)
	}

	return req, anchor, nil
}

// CreateIncomeSource создаёт новый источник дохода.
func CreateIncomeSource(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	req IncomeSourceRequest,
) (int64, error) {

	loc, err := UserLocation(ctx, queries, req.UserID)
	if err != nil {
		return 0, err
	}
	req, anchor, err := validateIncomeSource(req, userclock.Date(time.Now(), loc))

	if err != nil {
		return 0, err
	}

	id, err := queries.CreateIncomeSource(
		ctx,
		storage.CreateIncomeSourceParams{UserID: req.UserID, Title: req.Title,
			CategoryID:  req.CategoryID,
			AmountCents: req.AmountCents,
			NextIncomeDate: pgtype.Date{
				Time:  req.NextIncomeDate,
				Valid: true,
			},
			Frequency: req.Frequency,
			AnchorDay: anchor,
		},
	)

	if err != nil {
		return 0, fmt.Errorf(
			"создать источник дохода: %w", err,
		)
	}

	invalidateTransactionCache(ctx, rdb, req.UserID)

	return id, nil
}

// UpdateIncomeSource изменяет настройки источника.
func UpdateIncomeSource(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	sourceID int64,
	req IncomeSourceRequest,
) error {

	if sourceID <= 0 {
		return ErrIncomeSourceNotFound
	}

	loc, err := UserLocation(ctx, queries, req.UserID)
	if err != nil {
		return err
	}
	req, anchor, err := validateIncomeSource(req, userclock.Date(time.Now(), loc))

	if err != nil {
		return err
	}

	_, err = queries.UpdateIncomeSource(
		ctx,
		storage.UpdateIncomeSourceParams{
			SourceID:    sourceID,
			UserID:      req.UserID,
			Title:       req.Title,
			AmountCents: req.AmountCents,
			NextIncomeDate: pgtype.Date{
				Time:  req.NextIncomeDate,
				Valid: true,
			},
			Frequency: req.Frequency,
			AnchorDay: anchor,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIncomeSourceNotEditable
	}

	if err != nil {
		return fmt.Errorf(
			"обновить источник дохода: %w", err,
		)
	}

	invalidateTransactionCache(ctx, rdb, req.UserID)

	return nil
}

// DeactivateIncomeSource отключает источник,
// не удаляя историю полученных доходов.
func DeactivateIncomeSource(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID, sourceID int64,
) error {

	if userID <= 0 || sourceID <= 0 {
		return errors.New("некорректный ID")
	}

	_, err := queries.DeactivateIncomeSource(
		ctx,
		storage.DeactivateIncomeSourceParams{
			ID:     sourceID,
			UserID: userID,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIncomeSourceNotFound
	}

	if err != nil {
		return fmt.Errorf(
			"деактивировать источник дохода: %w", err,
		)
	}

	invalidateTransactionCache(ctx, rdb, userID)

	return nil
}
