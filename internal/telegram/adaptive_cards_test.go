package telegram

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func adaptiveExample(balance, limit int64) adaptiveStatusData {
	return adaptiveStatusData{IncomeKnown: true, statusData: statusData{
		BalanceCents: balance, LimitCents: limit, ObligationsCents: 80000, IncomeCents: 10000,
		IncomeDate: time.Date(2027, 1, 30, 0, 0, 0, 0, time.UTC), DaysLeft: 29,
	}}
}

func TestAdaptiveStatusSelection(t *testing.T) {
	normal := adaptiveExample(300000, 7586)
	zero := adaptiveExample(80000, 0)
	gap := adaptiveExample(40000, 0)
	gap.GapDate = time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	gap.ShortfallCents = 40000
	noIncome := adaptiveStatusData{statusData: statusData{BalanceCents: 40000}}
	gapNoIncome := gap
	gapNoIncome.IncomeKnown = false
	gapWithLimit := gap
	gapWithLimit.LimitCents = 100
	for _, tc := range []struct {
		name string
		data adaptiveStatusData
		want adaptiveStatusKind
	}{
		{"normal", normal, adaptiveNormal},
		{"zero", zero, adaptiveZero},
		{"gap wins over zero", gap, adaptiveGap},
		{"gap wins with positive limit", gapWithLimit, adaptiveGap},
		{"no income", noIncome, adaptiveNoIncome},
		{"known gap without income", gapNoIncome, adaptiveGap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.data.kind(); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAdaptiveCardPNG(t *testing.T) {
	gap := adaptiveExample(40000, 0)
	gap.GapDate = time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	gap.ShortfallCents = 40000
	zero := adaptiveExample(80000, 0)
	unknown := adaptiveStatusData{statusData: statusData{BalanceCents: 40000}}
	bill := obligationShortfallData{"Тестовая подписка", 80000, 40000, gap.GapDate}
	dir := os.Getenv("RADAR_CARD_PREVIEWS")
	if dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		w, h   int
		render func() ([]byte, error)
	}{
		{"01-obligation", 1448, 1086, func() ([]byte, error) { return renderObligationShortfallCard(bill) }},
		{"02-gap", 1122, 1402, func() ([]byte, error) { return renderAdaptiveStatusCard(gap) }},
		{"03-zero", 1122, 1402, func() ([]byte, error) { return renderAdaptiveStatusCard(zero) }},
		{"04-no-income", 1122, 1402, func() ([]byte, error) { return renderAdaptiveStatusCard(unknown) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := tc.render()
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != tc.w || img.Bounds().Dy() != tc.h {
				t.Fatal(img.Bounds())
			}
			if dir != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.name+".png"), b, 0644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	changed := gap
	changed.ShortfallCents = 50000
	a, err := renderAdaptiveStatusCard(gap)
	if err != nil {
		t.Fatal(err)
	}
	b, err := renderAdaptiveStatusCard(changed)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Fatal("dynamic amount not rendered")
	}
	bill.Amount = math.MaxInt64
	bill.Title = "Очень длинное название обязательства с проверкой ширины строки"
	if _, err := renderObligationShortfallCard(bill); err != nil {
		t.Fatal(err)
	}
	zero.BalanceCents = math.MaxInt64
	zero.ObligationsCents = math.MaxInt64
	if _, err := renderAdaptiveStatusCard(zero); err != nil {
		t.Fatal(err)
	}
	bill.Amount = bill.Balance
	if _, err := renderObligationShortfallCard(bill); err == nil {
		t.Fatal("invalid shortfall accepted")
	}
}

func TestAdaptiveNavigation(t *testing.T) {
	for _, tc := range []struct{ section, action, label string }{
		{"status_obligations", "nav:obligations", buttonObligations},
		{"status_income", "nav:income", buttonIncome},
		{"status_normal", "nav:menu", buttonBack},
		{"obligation_shortfall", "nav:deposit", buttonDeposit},
		{"obligation_shortfall", "nav:cancel", buttonCancel},
	} {
		if got, ok := premiumNavLabel(tc.section, tc.action); !ok || got != tc.label {
			t.Fatalf("%s %s: %q %v", tc.section, tc.action, got, ok)
		}
	}
	if _, ok := premiumNavLabel("status_obligations", "nav:expense"); ok {
		t.Fatal("unexpected action permitted")
	}
}
