package domain

func CalculateDailySafeToSpend(
	currentBalance int64,
	upcomingBillSum int64,
	daysUntilIncome int64,
) int64 {
	if daysUntilIncome <= 0 || currentBalance <= upcomingBillSum {
		return 0
	}
	result := (currentBalance - upcomingBillSum) / daysUntilIncome
	return result
}
