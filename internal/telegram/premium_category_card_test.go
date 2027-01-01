package telegram

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
	"time"

	"fintech-radar/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestPremiumCategoryCatalog(t *testing.T) {
	other, known := categoryForName("Другое")
	fallback, recognized := categoryForName("Зал")
	if !known || recognized || other != fallback || other.id != "other" {
		t.Fatal("unknown categories must share the other avatar")
	}

	used := map[int]bool{}
	for _, cat := range operationCategories {
		if used[cat.icon] || cat.icon < 0 || cat.icon >= 28 {
			t.Fatalf("invalid or duplicate avatar index: %v", cat)
		}
		used[cat.icon] = true
	}
	for _, name := range []string{"Перевод", " перевод ", "ПЕРЕВОД"} {
		cat, ok := categoryForName(name)
		if !ok || cat.id != "transfer" {
			t.Fatalf("transfer lookup: %q", name)
		}
	}
	for _, id := range []string{"transfer", "gift", "other"} {
		a, aok := selectableCategory("income", id)
		b, bok := selectableCategory("expense", id)
		if !aok || !bok || a != b {
			t.Fatalf("shared category differs: %s", id)
		}
	}
	if _, ok := selectableCategory("income", "groceries"); ok {
		t.Fatal("expense-only quick category in income")
	}
	if cat, ok := categoryForName("Моя новая категория"); ok || cat.id != "other" {
		t.Fatal("unknown category should have fallback avatar")
	}

	for _, kind := range []string{"expense", "income"} {
		var session moneySession
		session.request.Type = kind
		session.request.OperationID.Valid = true
		markup := moneyCategoryMarkup(session)
		for _, row := range markup.InlineKeyboard {
			for _, btn := range row {
				if btn.CallbackData == nil || strings.Contains(*btn.CallbackData, "txn:custom:") || len(*btn.CallbackData) > 64 || !strings.HasPrefix(*btn.CallbackData, "txn:") {
					t.Fatalf("invalid callback: %v", btn)
				}
			}
		}
	}
}

func TestPremiumCategoryCardPNG(t *testing.T) {
	for _, kind := range []string{"income", "expense"} {
		raw, err := renderMoneyCategoryCard(kind, 150000)
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if im.Bounds().Dx() != 900 || im.Bounds().Dy() != 480 {
			t.Fatal("wrong category card dimensions")
		}
	}
}

func TestPremiumHistoryCardPNG(t *testing.T) {
	date := pgtype.Timestamptz{Time: time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC), Valid: true}
	prev := pgtype.Timestamptz{Time: date.Time.AddDate(0, 0, -1), Valid: true}
	rows := []storage.ListUserTransactionsPageRow{
		{ID: 1, Type: "income", AmountCents: 500000, Category: "Перевод", CreatedAt: date},
		{ID: 2, Type: "expense", AmountCents: 150000, Category: "Продукты", CreatedAt: date},
		{ID: 3, Type: "income", AmountCents: 100000, Category: "Подарок", CreatedAt: prev, IsReversed: true, ReversalType: "expense", ReversalAmountCents: 100000},
	}
	if historyCanReverse(rows[2]) || !historyCanReverse(rows[0]) {
		t.Fatal("wrong reversal eligibility")
	}
	for _, s := range []historySession{{pages: 1}, {pages: 1, rows: rows}, {pages: 1, rows: rows, choosing: true}} {
		raw, err := renderTransactionHistoryCard(s)
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if im.Bounds().Dx() != 900 || im.Bounds().Dy() < 300 {
			t.Fatal("wrong history dimensions")
		}
	}
}
