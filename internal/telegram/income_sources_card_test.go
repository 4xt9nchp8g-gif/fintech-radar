package telegram

import (
	"bytes"
	"fintech-radar/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"image/png"
	"math"
	"testing"
	"time"
)

func TestIncomeSourcesCardPNG(t *testing.T) {
	items := []storage.IncomeSource{
		{Title: "Основная зарплата", AmountCents: 8000000, Frequency: "monthly", AnchorDay: pgtype.Int2{Int16: 23, Valid: true}, NextIncomeDate: pgtype.Date{Time: time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC), Valid: true}},
		{Title: "Длинное название источника дохода для проверки размера строки", AmountCents: math.MaxInt64, Frequency: "weekly", NextIncomeDate: pgtype.Date{Time: time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC), Valid: true}},
	}
	data, err := renderIncomeSourcesCard(items, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 900 {
		t.Fatal("unexpected width")
	}
	empty, err := renderIncomeSourcesCard(nil, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(data, empty) {
		t.Fatal("card content did not change")
	}
}
