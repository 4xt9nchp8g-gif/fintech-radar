package domain

import (
	"time"
)

// Obligation — один будущий обязательный платёж. Это вход для расчёта.
type Obligation struct {
	DueDate     time.Time
	AmountCents int64
}

// DailyBalance — прогноз остатка на конец одного дня.
type DailyBalance struct {
	Date         time.Time // За какой день посчитан остаток.
	BalanceCents int64     // Сколько денег останется к концу дня, в копейках.
}

// CashGapResult — результат всего расчёта на 30 дней.

type CashGapResult struct {
	Days           []DailyBalance
	FirstGapDate   time.Time // Первый день с отрицательным остатком. Нулевая дата, если разрыва нет.
	ShortfallCents int64     // Сколько копеек не хватит в первый день разрыва. 0, если разрыва нет.
}

func PredictCashGap(
	startDate time.Time,
	balance int64,
	obligations []Obligation,
	salaryDate time.Time,
	salaryAmount int64,
) *CashGapResult {
	changesByDay := make(map[string]int64)
	for _, val := range obligations {
		date := val.DueDate.Format(time.DateOnly)
		changesByDay[date] -= val.AmountCents
	}
	date := salaryDate.Format(time.DateOnly)
	changesByDay[date] += salaryAmount
	result := &CashGapResult{}
	for i := 0; i < 30; i++ {
		date := startDate.AddDate(0, 0, i)
		balance += changesByDay[date.Format(time.DateOnly)]
		if balance < 0 && result.FirstGapDate.IsZero() {
			result.FirstGapDate = date
			result.ShortfallCents = -balance
		}
		result.Days = append(result.Days, DailyBalance{date, balance})
	}
	return result
}
