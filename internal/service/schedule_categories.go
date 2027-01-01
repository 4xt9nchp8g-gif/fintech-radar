package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
)

func UpdateScheduleCategory(ctx context.Context, q *storage.Queries, userID, id int64, categoryID string, income bool) error {
	if userID <= 0 || id <= 0 || !domain.ValidScheduleCategory(categoryID, income) {
		return errors.New("некорректная категория или ID")
	}
	if income {
		_, err := q.UpdateActiveIncomeCategory(ctx, storage.UpdateActiveIncomeCategoryParams{ID: id, UserID: userID, CategoryID: categoryID})
		return err
	}
	_, err := q.UpdateUnpaidObligationCategory(ctx, storage.UpdateUnpaidObligationCategoryParams{ID: id, UserID: userID, CategoryID: categoryID})
	return err
}
