package service

import (
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestSumProjectedObligationsRegression(t *testing.T) {
	today := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	incomeDate := time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)

	internet := storage.Obligation{
		ID:          1,
		AmountCents: 80000,
		DueDate: pgtype.Date{
			Time:  time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC),
			Valid: true,
		},
		IsRecurring: true,
		AnchorDay: pgtype.Int2{
			Int16: 10,
			Valid: true,
		},
	}

	total, err := SumProjectedObligations(
		[]storage.Obligation{internet},
		today,
		incomeDate,
	)

	if err != nil {
		t.Fatal(err)
	}

	if total != 160000 {
		t.Fatalf("ожидали 160000 копеек, получили %d", total)
	}

	t.Log("Два ежемесячных платежа: OK")

	limit := domain.CalculateDailySafeToSpend(
		10450000,
		total,
		61,
	)

	if limit != 168688 {
		t.Fatalf("ожидали лимит 168688 копеек, получили %d", limit)
	}

	t.Log("Дневной лимит: OK")

	// Имитируем перенос обязательства после оплаты января.
	internet.DueDate.Time = time.Date(
		2027, 2, 10, 0, 0, 0, 0, time.UTC,
	)

	total, err = SumProjectedObligations(
		[]storage.Obligation{internet},
		today,
		incomeDate,
	)

	if err != nil {
		t.Fatal(err)
	}

	if total != 80000 {
		t.Fatalf("после оплаты ожидали 80000 копеек, получили %d", total)
	}

	t.Log("Перенос обязательства после оплаты: OK")

	limit = domain.CalculateDailySafeToSpend(
		10370000,
		total,
		61,
	)

	if limit != 168688 {
		t.Fatalf("после оплаты ожидали лимит 168688, получили %d", limit)
	}

	t.Log("Сохранение дневного лимита после оплаты: OK")
}
