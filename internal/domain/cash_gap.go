package domain

import "time"

// Obligation — будущий обязательный платёж.
type Obligation struct {
	DueDate     time.Time
	AmountCents int64
}

// ExpectedPayment — одно ожидаемое поступление.
type ExpectedPayment struct {
	Date        time.Time
	AmountCents int64
}

// DailyBalance — прогноз остатка на конец дня.
type DailyBalance struct {
	Date         time.Time
	BalanceCents int64
}

// CashGapResult — результат прогноза на 30 дней.
type CashGapResult struct {
	Days           []DailyBalance
	FirstGapDate   time.Time
	ShortfallCents int64
}

// PredictCashGap сохраняет совместимость со старым кодом.
func PredictCashGap(
	startDate time.Time,
	balance int64,
	obligations []Obligation,
	salaryDate time.Time,
	salaryAmount int64,
) *CashGapResult {

	incomes := []ExpectedPayment{
		{
			Date:        salaryDate,
			AmountCents: salaryAmount,
		},
	}

	return PredictCashGapWithIncomes(
		startDate,
		balance,
		obligations,
		incomes,
	)
}

// PredictCashGapWithIncomes формирует прогноз
// с учётом нескольких ожидаемых поступлений.
func PredictCashGapWithIncomes(
	startDate time.Time,
	balance int64,
	obligations []Obligation,
	incomes []ExpectedPayment,
) *CashGapResult {

	changesByDay := make(map[string]int64)

	// Учитываем обязательные расходы.
	for _, obligation := range obligations {
		date := obligation.DueDate.Format(time.DateOnly)

		changesByDay[date] -= obligation.AmountCents
	}

	// Учитываем все ожидаемые доходы.
	for _, income := range incomes {
		date := income.Date.Format(time.DateOnly)

		changesByDay[date] += income.AmountCents
	}

	result := &CashGapResult{
		Days: make([]DailyBalance, 0, 30),
	}

	// Формируем прогноз на 30 дней.
	for i := 0; i < 30; i++ {

		date := startDate.AddDate(0, 0, i)

		balance += changesByDay[date.Format(time.DateOnly)]

		// Запоминаем первый кассовый разрыв.
		if balance < 0 && result.FirstGapDate.IsZero() {
			result.FirstGapDate = date
			result.ShortfallCents = -balance
		}

		result.Days = append(
			result.Days,
			DailyBalance{
				Date:         date,
				BalanceCents: balance,
			},
		)
	}

	return result
}
