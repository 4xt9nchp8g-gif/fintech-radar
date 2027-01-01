package telegram

import (
	"bytes"
	"image/png"
	"math"
	"testing"
)

func TestBalancePreviewCalculation(t *testing.T) {
	for _, tc := range []struct {
		name, kind             string
		balance, amount, after int64
		valid                  bool
	}{
		{"income", "income", 100, 25, 125, true},
		{"expense", "expense", 100, 25, 75, true},
		{"entire balance", "expense", 100, 100, 0, true},
		{"insufficient", "expense", 100, 101, 0, false},
		{"overflow", "income", math.MaxInt64, 1, 0, false},
		{"zero amount", "expense", 100, 0, 0, false},
		{"unknown kind", "other", 100, 25, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := calculateBalancePreview(tc.balance, tc.kind, tc.amount)
			if p.Valid != tc.valid || (p.Valid && (p.Before != tc.balance || p.After != tc.after)) {
				t.Fatalf("unexpected preview: %+v", p)
			}
		})
	}
}

func TestOperationConfirmationCardPNG(t *testing.T) {
	for _, kind := range []string{"expense", "income"} {
		t.Run(kind, func(t *testing.T) {
			data := operationConfirmationData{
				Heading: "Подтвердить операцию?", Name: "Тестовый перевод",
				Kind: kind, Amount: 50000,
				Preview: calculateBalancePreview(10290000, kind, 50000),
				Details: []string{"Плановая дата: 31.12.2026", "Следующий доход: 31.01.2027"},
			}
			b, err := renderOperationConfirmationCard(data)
			if err != nil {
				t.Fatal(err)
			}
			i, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if i.Bounds().Dx() != 1448 || i.Bounds().Dy() != 1086 {
				t.Fatalf("unexpected dimensions: %v", i.Bounds())
			}
			data.Preview.Valid = false
			if picture := operationConfirmationPicture(data); len(picture) != 0 {
				t.Fatal("invalid preview must use text fallback")
			}
		})
	}
}
