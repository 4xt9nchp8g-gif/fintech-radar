package domain

import (
	"testing"
	"time"
)

func TestNextMonthlyDueDate(t *testing.T) {
	tests := []struct {
		name      string
		dueDate   string
		anchorDay int
		want      string
		wantErr   bool
	}{
		{"Обычный февраль", "2027-01-31", 31, "2027-02-28", false},
		{"Високосный февраль", "2028-01-31", 31, "2028-02-29", false},
		{"Возвращение к 31 числу", "2027-02-28", 31, "2027-03-31", false},
		{"Апрель", "2027-03-31", 31, "2027-04-30", false},
		{"Переход года", "2027-12-31", 31, "2028-01-31", false},
		{"Обычный платёж", "2027-01-15", 15, "2027-02-15", false},
		{"Граница 2100 года", "2100-01-31", 31, "2100-02-28", false},
		{"Нулевой день", "2027-01-15", 0, "", true},
		{"День больше 31", "2027-01-15", 32, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dueDate, err := time.Parse(time.DateOnly, tt.dueDate)
			if err != nil {
				t.Fatal(err)
			}

			got, err := NextMonthlyDueDate(dueDate, tt.anchorDay)

			if tt.wantErr {
				if err == nil {
					t.Fatal("ожидалась ошибка")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got.Format(time.DateOnly) != tt.want {
				t.Errorf(
					"получили %s, ожидали %s",
					got.Format(time.DateOnly),
					tt.want,
				)
			}
		})
	}
}

func TestNextRecurringIncomeDate(t *testing.T) {
	tests := []struct {
		date      string
		frequency string
		anchorDay int
		want      string
	}{
		{"2026-12-29", "weekly", 0, "2027-01-05"},
		{"2026-12-29", "biweekly", 0, "2027-01-12"},
		{"2027-01-31", "monthly", 31, "2027-02-28"},
		{"2027-02-28", "monthly", 31, "2027-03-31"},
		{"2028-01-31", "monthly", 31, "2028-02-29"},
	}

	for _, tt := range tests {
		t.Run(tt.frequency+"_"+tt.date, func(t *testing.T) {
			date, err := time.Parse(time.DateOnly, tt.date)
			if err != nil {
				t.Fatal(err)
			}

			got, err := NextRecurringIncomeDate(
				date,
				tt.frequency,
				tt.anchorDay,
			)
			if err != nil {
				t.Fatal(err)
			}

			if got.Format(time.DateOnly) != tt.want {
				t.Fatalf("получили %s, ожидали %s",
					got.Format(time.DateOnly), tt.want)
			}
		})
	}
}

func TestNextRecurringIncomeDateErrors(t *testing.T) {
	validDate := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		date      time.Time
		frequency string
		anchorDay int
	}{
		{"Нулевая дата", time.Time{}, "weekly", 0},
		{"Некорректная периодичность", validDate, "daily", 0},
		{"Пустая периодичность", validDate, "", 0},
		{"Нулевой день месяца", validDate, "monthly", 0},
		{"День месяца больше 31", validDate, "monthly", 32},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NextRecurringIncomeDate(
				tt.date,
				tt.frequency,
				tt.anchorDay,
			)

			if err == nil {
				t.Fatal("ожидалась ошибка")
			}

			if !got.IsZero() {
				t.Errorf("ожидалась нулевая дата, получили %v", got)
			}
		})
	}
}
