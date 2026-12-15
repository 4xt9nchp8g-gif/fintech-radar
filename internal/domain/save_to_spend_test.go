package domain

import "testing"

func TestCalculateDailySafeToSpend(t *testing.T) {
	if got := CalculateDailySafeToSpend(5_000_000, 3_500_000, 15); got != 100_000 {
		t.Errorf("обычный расчёт: получили %d, ожидали 100000", got)
	}

	if got := CalculateDailySafeToSpend(5_000_000, 5_300_000, 15); got != 0 {
		t.Errorf("платежи превышают баланс: получили %d, ожидали 0", got)
	}

	if got := CalculateDailySafeToSpend(5_000_000, 3_500_000, 0); got != 0 {
		t.Errorf("ноль дней до зарплаты: получили %d, ожидали 0", got)
	}
}
