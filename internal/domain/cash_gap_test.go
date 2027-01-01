package domain

import (
	"testing"
	"time"
)

func TestPredictCashGapFirstShortfall(t *testing.T) {
	start := time.Date(2026, time.December, 14, 0, 0, 0, 0, time.UTC)
	gapDay := start.AddDate(0, 0, 1)
	payments := []Obligation{
		{DueDate: gapDay, AmountCents: 7000},
		{DueDate: gapDay, AmountCents: 5000},
		{DueDate: start.AddDate(0, 0, 2), AmountCents: 1000},
	}

	got := PredictCashGap(start, 10000, payments, start.AddDate(0, 0, 3), 5000)

	if len(got.Days) != 30 {
		t.Fatalf("получили %d дней, ожидали 30", len(got.Days))
	}
	if !got.FirstGapDate.Equal(gapDay) || got.ShortfallCents != 2000 {
		t.Fatalf("ожидали разрыв 15 декабря на 2000 копеек, получили %v и %d",
			got.FirstGapDate, got.ShortfallCents)
	}
	if got.Days[3].BalanceCents != 2000 {
		t.Fatalf("после зарплаты ожидали 2000 копеек, получили %d", got.Days[3].BalanceCents)
	}
}

func TestPredictCashGapZeroBalance(t *testing.T) {
	start := time.Date(2026, time.December, 14, 0, 0, 0, 0, time.UTC)
	payments := []Obligation{{DueDate: start, AmountCents: 10000}}

	got := PredictCashGap(start, 10000, payments, start.AddDate(0, 0, 1), 500)

	if got.Days[0].BalanceCents != 0 || !got.FirstGapDate.IsZero() || got.ShortfallCents != 0 {
		t.Fatal("ожидали нулевой остаток в первый день и отсутствие разрыва")
	}
}

func TestPredictCashGapWithMultipleIncomes(t *testing.T) {
	start := time.Date(
		2027, time.January, 1,
		0, 0, 0, 0, time.UTC,
	)

	incomes := []ExpectedPayment{
		{
			Date:        start.AddDate(0, 0, 1),
			AmountCents: 500000,
		},
		{
			Date:        start.AddDate(0, 0, 1),
			AmountCents: 300000,
		},
		{
			Date:        start.AddDate(0, 0, 3),
			AmountCents: 1000000,
		},
	}

	obligations := []Obligation{
		{
			DueDate:     start.AddDate(0, 0, 2),
			AmountCents: 400000,
		},
	}

	got := PredictCashGapWithIncomes(
		start,
		200000,
		obligations,
		incomes,
	)

	if got.Days[1].BalanceCents != 1000000 {
		t.Fatal("неверная сумма доходов за один день")
	}

	if got.Days[2].BalanceCents != 600000 {
		t.Fatal("неверный баланс после расхода")
	}

	if got.Days[3].BalanceCents != 1600000 {
		t.Fatal("неверный баланс после следующего дохода")
	}

	if !got.FirstGapDate.IsZero() {
		t.Fatal("кассового разрыва быть не должно")
	}
}
