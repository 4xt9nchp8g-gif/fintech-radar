package telegram

import (
	"bytes"
	"image/png"
	"math"
	"testing"
	"time"
)

func TestCardMoneyFormatting(t *testing.T) {
	tests := []struct {
		cents int64
		want  string
	}{
		{0, "0 ₽"},
		{65000, "650 ₽"},
		{6000000, "60 000 ₽"},
		{123456, "1 234,56 ₽"},
		{-1, "-0,01 ₽"},
		{math.MinInt64, "-92 233 720 368 547 758,08 ₽"},
	}
	for _, tt := range tests {
		if got := formatMoney(tt.cents); got != tt.want {
			t.Errorf("formatMoney(%d) = %q; want %q", tt.cents, got, tt.want)
		}
	}
}

func TestCardPNG(t *testing.T) {
	data := statusData{
		BalanceCents: 1300000,
		IncomeCents:  6000000,
		LimitCents:   65000,
		IncomeDate:   time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC),
		DaysLeft:     20,
	}
	b1, err := renderStatusCard(data)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b1))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Size(); got.X != 1122 || got.Y != 1402 {
		t.Fatalf("unexpected card size: %v", got)
	}
	data.ObligationsCents = 160000
	obligationsPNG, err := renderStatusCard(data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(b1, obligationsPNG) {
		t.Fatal("changing obligations did not change the PNG")
	}

	data.LimitCents = 0
	b2, err := renderStatusCard(data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(b1, b2) {
		t.Fatal("changing the limit did not change the PNG")
	}
	data.LimitCents = math.MaxInt64
	data.BalanceCents = math.MaxInt64
	data.IncomeCents = math.MaxInt64
	data.ObligationsCents = math.MaxInt64
	if _, err := renderStatusCard(data); err != nil {
		t.Fatalf("large amounts: %v", err)
	}
}
