package telegram

import (
	"bytes"
	"image/png"
	"math"
	"testing"
)

func TestInsufficientFundsCardPNG(t *testing.T) {
	tests := []insufficientFundsData{
		{Name: "Продукты", CategoryID: "groceries", Amount: 800000, Balance: 500000},
		{Name: "Кафе и рестораны", CategoryID: "cafe", Amount: 10050, Balance: 0},
		{Name: "Транспорт", CategoryID: "transport", Amount: 5000, Balance: 4999},
		{Amount: 800000, Balance: 500000},
		{Name: "Другое", CategoryID: "other", Amount: math.MaxInt64, Balance: 1},
	}
	for i, data := range tests {
		picture, err := renderInsufficientFundsCard(data)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		img, err := png.Decode(bytes.NewReader(picture))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != 1448 || img.Bounds().Dy() != 1086 {
			t.Fatalf("unexpected dimensions: %v", img.Bounds())
		}
	}
}

func TestInsufficientFundsShortfall(t *testing.T) {
	tests := []struct {
		amount, balance, want int64
		ok                    bool
	}{
		{800000, 500000, 300000, true},
		{1, 0, 1, true},
		{500000, 500000, 0, false},
		{1, 2, 0, false},
		{0, 0, 0, false},
		{1, -1, 0, false},
		{math.MaxInt64, 0, math.MaxInt64, true},
	}
	for _, tc := range tests {
		got, ok := (insufficientFundsData{Amount: tc.amount, Balance: tc.balance}).shortfall()
		if got != tc.want || ok != tc.ok {
			t.Errorf("amount=%d balance=%d: got %d,%v", tc.amount, tc.balance, got, ok)
		}
	}
}
