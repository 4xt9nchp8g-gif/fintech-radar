package telegram

import "strings"

// Category IDs are stable keys shared by schedules and transaction history.
type operationCategory struct {
	id, name, emoji string
	icon            int
}

var operationCategories = []operationCategory{
	{"transfer", "Перевод", "🔁", 0},
	{"groceries", "Продукты", "🛒", 1},
	{"cafe", "Кафе и рестораны", "☕", 2},
	{"transport", "Транспорт", "🚗", 3},
	{"entertainment", "Развлечения", "🎮", 4},
	{"health", "Здоровье", "❤️", 5},
	{"clothes", "Одежда", "👕", 6},
	{"housing", "Жильё", "🏠", 7},
	{"internet", "Интернет", "🌐", 8},
	{"subscriptions", "Подписки", "📅", 9},
	{"gift", "Подарок", "🎁", 10},
	{"salary", "Зарплата", "💼", 11},
	{"freelance", "Подработка", "💻", 12},
	{"sale", "Продажа", "🏷️", 13},
	{"cashback", "Кешбэк", "💳", 14},
	{"other", "Другое", "📦", 15},
	{"refund", "Возврат покупки", "↩️", 16},
	{"mobile", "Мобильная связь", "📱", 20},
	{"utilities", "Коммунальные услуги", "💡", 21},
	{"sport", "Спорт", "🏋️", 22},
	{"education", "Образование", "🎓", 23},
	{"credit", "Кредиты", "💳", 24},
	{"business", "Бизнес", "🏢", 25},
	{"advance", "Аванс", "💵", 26},
	{"scholarship", "Стипендия", "🎓", 27},
}

var expenseCategoryIDs = []string{"transfer", "groceries", "cafe", "transport", "entertainment", "health", "clothes", "housing", "internet", "subscriptions", "gift", "other"}
var incomeCategoryIDs = []string{"transfer", "salary", "gift", "freelance", "sale", "cashback", "refund", "other"}

func categoryByID(id string) (operationCategory, bool) {
	for _, cat := range operationCategories {
		if cat.id == id {
			return cat, true
		}
	}
	return operationCategory{}, false
}

func categoriesFor(kind string) []operationCategory {
	ids := expenseCategoryIDs
	if kind == "income" {
		ids = incomeCategoryIDs
	}
	out := make([]operationCategory, 0, len(ids))
	for _, id := range ids {
		if cat, ok := categoryByID(id); ok {
			out = append(out, cat)
		}
	}
	return out
}

func selectableCategory(kind, id string) (operationCategory, bool) {
	for _, cat := range categoriesFor(kind) {
		if cat.id == id {
			return cat, true
		}
	}
	return operationCategory{}, false
}

func categoryKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(name), " ")), "ё", "е")
}

func categoryForName(name string) (operationCategory, bool) {
	key := categoryKey(name)
	for _, cat := range operationCategories {
		if categoryKey(cat.name) == key {
			return cat, true
		}
	}
	aliases := map[string]string{
		"подарки": "gift", "аренда": "housing", "квартира": "housing",
		"основной доход": "salary", "регулярные доходы": "salary",
		"обязательные платежи": "subscriptions", "подписка": "subscriptions",
		"тестовая подписка": "subscriptions", "кэшбэк": "cashback", "кешбек": "cashback",
		"кафе": "cafe", "рестораны": "cafe", "возврат": "refund",
		"тренажерка": "sport", "world class": "sport", "спортзал": "sport",
		"ростелеком": "internet", "яндекс плюс": "subscriptions", "spotify": "subscriptions",
		"жкх": "utilities", "коммуналка": "utilities", "телефон": "mobile",
		"кредит": "credit", "ипотека": "credit", "фриланс": "freelance",
		"продажи": "sale", "основная работа": "salary",
	}
	if id, ok := aliases[key]; ok {
		return categoryByID(id)
	}
	cat, _ := categoryByID("other")
	return cat, false
}

// Explicit "other" must not fall through to a title heuristic.
func categoryForStored(id, legacyName string) operationCategory {
	if id == "" {
		cat, _ := categoryForName(legacyName)
		return cat
	}
	if cat, ok := categoryByID(id); ok {
		return cat
	}
	cat, _ := categoryByID("other")
	return cat
}
