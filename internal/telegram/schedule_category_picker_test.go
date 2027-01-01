package telegram

import (
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"testing"
)

func TestScheduleCategorySelection(t *testing.T) {
	for _, income := range []bool{false, true} {
		for _, id := range domain.ScheduleCategoryIDs(income) {
			if cat, ok := scheduleCategoryFromAction("category:"+id, income); !ok || cat.id != id {
				t.Fatalf("missing category %s", id)
			}
		}
		if len(scheduleCategoryPicture(income, false)) == 0 {
			t.Fatal("missing picker PNG")
		}
		if _, ok := scheduleCategoryFromAction("category:unknown", income); ok {
			t.Fatal("unknown category accepted")
		}
	}
	if _, ok := scheduleCategoryFromAction("category:salary", false); ok {
		t.Fatal("income category accepted for expense")
	}
	if cat := categoryForStored("subscriptions", "Яндекс"); cat.id != "subscriptions" {
		t.Fatal(cat)
	}
	if cat := categoryForStored("other", "Интернет"); cat.id != "other" {
		t.Fatal(cat)
	}
	if cat := categoryForStored("", "Интернет"); cat.id != "internet" {
		t.Fatal(cat)
	}
	if cat := historyCategory(storage.ListUserTransactionsPageRow{CategoryID: "sport", Category: "Обязательные платежи"}); cat.id != "sport" {
		t.Fatal(cat)
	}
}
