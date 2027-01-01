package service

import (
	"fintech-radar/internal/storage"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestProjectIncomeSources(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	date := func(day int) pgtype.Date { return pgtype.Date{Time: today.AddDate(0, 0, day), Valid: true} }
	items := []storage.IncomeSource{
		{ID: 1, IsActive: true, NextIncomeDate: date(1), AmountCents: 100, Frequency: "weekly"},
		{ID: 2, IsActive: true, NextIncomeDate: date(1), AmountCents: 200, Frequency: "once"},
		{ID: 3, IsActive: true, NextIncomeDate: date(0), AmountCents: 900, Frequency: "weekly"},
		{ID: 4, IsActive: false, NextIncomeDate: date(1), AmountCents: 900, Frequency: "once"},
	}
	got, err := projectIncomeSources(items, today, today.AddDate(0, 0, 30))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Fatalf("expected 6 income events, got %d", len(got))
	}
	if !got[4].Date.Equal(today.AddDate(0, 0, 29)) {
		t.Fatalf("wrong last weekly event: %s", got[4].Date)
	}
	if got[5].AmountCents != 200 {
		t.Fatal("one-time income lost")
	}
}

func TestProjectForecastObligations(t *testing.T) {
	today := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	items := []storage.Obligation{
		{ID: 1, DueDate: pgtype.Date{Time: time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC), Valid: true}, AmountCents: 100, IsRecurring: true, AnchorDay: pgtype.Int2{Int16: 31, Valid: true}},
	}
	got, err := projectForecastObligations(items, today, today.AddDate(0, 0, 30))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].DueDate.Equal(today) || got[1].DueDate.Day() != 28 {
		t.Fatalf("unexpected projected obligations: %+v", got)
	}
}

func TestIncomeConfirmationMatches(t *testing.T) {
	date := pgtype.Date{Time: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Valid: true}
	source := storage.IncomeSource{ID: 1, UserID: 2, Title: "Зарплата", AmountCents: 100, Frequency: "weekly", NextIncomeDate: date}
	if !incomeConfirmationMatches(source, source) {
		t.Fatal("same snapshot rejected")
	}
	changed := source
	changed.AmountCents = 200
	if incomeConfirmationMatches(changed, source) {
		t.Fatal("changed amount accepted")
	}
	changed = source
	changed.Frequency = "biweekly"
	if incomeConfirmationMatches(changed, source) {
		t.Fatal("changed frequency accepted")
	}
}
