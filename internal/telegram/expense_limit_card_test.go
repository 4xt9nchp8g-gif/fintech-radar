package telegram

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"fintech-radar/internal/service"
)

func TestExpenseLimitCardPNG(t *testing.T) {
	for _, deficit := range []int64{0, 60000} {
		picture, err := renderExpenseLimitCard("Кафе и рестораны", 50000,
			balancePreviewData{Valid: true, Before: 70000, After: 20000},
			service.ExpenseRisk{Known: true, Exceeded: true, DeficitAfter: deficit})
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(picture))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != 1448 || img.Bounds().Dy() != 1086 {
			t.Fatalf("unexpected image bounds: %v", img.Bounds())
		}
	}
}

func TestExpenseLimitWarningText(t *testing.T) {
	if got := expenseLimitWarningText(service.ExpenseRisk{}); !strings.Contains(got, "недоступен") {
		t.Fatal(got)
	}
	if got := expenseLimitWarningText(service.ExpenseRisk{Known: true, Exceeded: true, DailyLimit: 0, DeficitAfter: 60000}); !strings.Contains(got, "Не хватит до дохода") {
		t.Fatal(got)
	}
	if got := expenseLimitWarningText(service.ExpenseRisk{Known: true, Exceeded: true, DailyLimit: 100}); strings.Contains(got, "Не хватит") {
		t.Fatal(got)
	}
	if got := expenseLimitWarningText(service.ExpenseRisk{Known: true}); got != "" {
		t.Fatal(got)
	}
}

func TestExpenseRiskNeedsRefresh(t *testing.T) {
	normal := service.ExpenseRisk{Known: true, DailyLimit: 10000}
	warning := service.ExpenseRisk{Known: true, Exceeded: true, DeficitAfter: 60000}
	changed := warning
	changed.DeficitAfter = 70000
	for _, tc := range []struct {
		name                   string
		before, after          service.ExpenseRisk
		oldBalance, newBalance int64
		want                   bool
	}{
		{"new warning", normal, warning, 70000, 70000, true},
		{"same warning", warning, warning, 70000, 70000, false},
		{"changed deficit", warning, changed, 70000, 70000, true},
		{"changed displayed balance", warning, warning, 70000, 65000, true},
		{"warning resolved", warning, normal, 70000, 70000, true},
		{"forecast unavailable", warning, service.ExpenseRisk{}, 70000, 70000, true},
		{"still normal", normal, normal, 70000, 70000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := expenseRiskNeedsRefresh(tc.before, tc.after, tc.oldBalance, tc.newBalance); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
