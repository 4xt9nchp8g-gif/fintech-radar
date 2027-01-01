package domain

import (
	"fmt"
	"time"
)

// NextMonthlyDueDate рассчитывает дату следующего
// ежемесячного платежа с учётом длины месяца.
func NextMonthlyDueDate(
	dueDate time.Time,
	anchorDay int,
) (time.Time, error) {
	if anchorDay < 1 || anchorDay > 31 {
		return time.Time{}, fmt.Errorf(
			"некорректный день платежа: %d", anchorDay,
		)
	}

	// Получаем первый день следующего месяца.
	nextMonth := time.Date(
		dueDate.Year(),
		dueDate.Month()+1,
		1,
		0, 0, 0, 0,
		time.UTC,
	)

	// Определяем количество дней в следующем месяце.
	lastDay := time.Date(
		nextMonth.Year(),
		nextMonth.Month()+1,
		0,
		0, 0, 0, 0,
		time.UTC,
	).Day()

	// Если нужного дня нет, выбираем последний день месяца.
	day := min(anchorDay, lastDay)

	return time.Date(
		nextMonth.Year(),
		nextMonth.Month(),
		day,
		0, 0, 0, 0,
		time.UTC,
	), nil
}

// NextRecurringIncomeDate рассчитывает следующую дату
// получения регулярного дохода.
func NextRecurringIncomeDate(
	scheduledDate time.Time,
	frequency string,
	anchorDay int,
) (time.Time, error) {

	if scheduledDate.IsZero() {
		return time.Time{}, fmt.Errorf("некорректная дата дохода")
	}

	scheduledDate = time.Date(
		scheduledDate.Year(),
		scheduledDate.Month(),
		scheduledDate.Day(),
		0, 0, 0, 0, time.UTC,
	)

	switch frequency {

	case "weekly":
		return scheduledDate.AddDate(0, 0, 7), nil

	case "biweekly":
		return scheduledDate.AddDate(0, 0, 14), nil

	case "monthly":
		return NextMonthlyDueDate(scheduledDate, anchorDay)

	default:
		return time.Time{}, fmt.Errorf(
			"некорректная периодичность регулярного дохода: %s",
			frequency,
		)
	}
}
