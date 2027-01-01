package telegram

import (
	"bytes"
	"image/png"
	"testing"
)

func TestPremiumScheduleListPNG(t *testing.T) {
	for _, isIncome := range []bool{false, true} {
		for _, items := range [][]financeListRow{
			nil,
			{{title: "World Class", amount: "3 500 ₽", period: "Ежемесячно, 31 числа", date: "Дата: 31.01.2027", warning: true}},
			{{title: "Основной доход", amount: "80 000 ₽", period: "Ежемесячно", date: "Дата: 31.01.2027"}, {title: "Интернет", amount: "800 ₽", period: "Ежемесячно", date: "Дата: 10.02.2027"}},
		} {
			raw, err := renderFinanceListCard("Обязательства", "Нет платежей", items, 0, 1, isIncome, financeListSummary{label: "Ближайшие платежи", value: "84 300 ₽"})
			if err != nil {
				t.Fatal(err)
			}
			im, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if im.Bounds().Dx() != 900 || im.Bounds().Dy() < 300 {
				t.Fatal("wrong list dimensions")
			}
		}
		raw, err := renderSchedulePreview("Новое обязательство", "World Class", "Ежемесячно", "15.01.2027", "Баланс изменится только после оплаты.", 350000, isIncome)
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if im.Bounds().Dx() != 900 || im.Bounds().Dy() != 650 {
			t.Fatal("wrong preview dimensions")
		}
	}
}

func TestPremiumScheduleAvatarCatalog(t *testing.T) {
	if err := loadPremiumListAssets(); err != nil {
		t.Fatal(err)
	}
	atlas := premiumListAssets.icons.Bounds()
	w := atlas.Dx() / 4
	if w <= 0 || atlas.Dy()%w != 0 {
		t.Fatal("invalid icon atlas")
	}
	for _, cat := range operationCategories {
		if cat.icon < 0 || cat.icon >= 4*(atlas.Dy()/w) {
			t.Fatalf("icon out of range: %v", cat)
		}
	}
	for name, id := range map[string]string{"World Class": "sport", "Яндекс Плюс": "subscriptions", "Аванс": "advance", "ЖКХ": "utilities", "Кредиты": "credit"} {
		cat, ok := categoryForName(name)
		if !ok || cat.id != id {
			t.Fatalf("wrong icon for %s", name)
		}
	}
}
