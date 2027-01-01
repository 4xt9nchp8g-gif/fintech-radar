package service

import (
	"math"
	"testing"
)

func TestCalculateExpenseRisk(t *testing.T) {
	tests := []struct {
		name                                         string
		balance, bills, days, amount, limit, deficit int64
		exceeded, invalid                            bool
	}{
		{"zero limit and existing deficit", 70000, 80000, 29, 50000, 0, 60000, true, false},
		{"zero limit no initial deficit", 80000, 80000, 29, 100, 0, 100, true, false},
		{"exceeds limit without deficit", 100000, 20000, 10, 10000, 8000, 0, true, false},
		{"exact limit", 100000, 20000, 10, 8000, 8000, 0, false, false},
		{"under limit", 100000, 20000, 10, 7999, 8000, 0, false, false},
		{"spend entire balance", 70000, 80000, 29, 70000, 0, 80000, true, false},
		{"insufficient balance", 70000, 80000, 29, 70001, 0, 0, false, true},
		{"no days", 70000, 80000, 0, 100, 0, 0, false, true},
		{"negative amount", 70000, 80000, 1, -1, 0, 0, false, true},
		{"max values", math.MaxInt64, math.MaxInt64, 1, math.MaxInt64, 0, math.MaxInt64, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := calculateExpenseRisk(tc.balance, tc.bills, tc.days, tc.amount)
			if tc.invalid {
				if err == nil {
					t.Fatal("expected invalid forecast")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !got.Known || got.Exceeded != tc.exceeded || got.DailyLimit != tc.limit || got.DeficitAfter != tc.deficit {
				t.Fatalf("unexpected risk: %+v", got)
			}
		})
	}
}
