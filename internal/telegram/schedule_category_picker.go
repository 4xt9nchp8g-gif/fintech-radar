package telegram

import (
	"fintech-radar/internal/domain"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"strings"
)

func scheduleCategoryFromAction(action string, income bool) (operationCategory, bool) {
	if !strings.HasPrefix(action, "category:") {
		return operationCategory{}, false
	}
	id := strings.TrimPrefix(action, "category:")
	if !domain.ValidScheduleCategory(id, income) {
		return operationCategory{}, false
	}
	return categoryByID(id)
}

func scheduleCategoryLabel(cat operationCategory, income bool) string {
	if income && cat.id == "housing" {
		return "Аренда"
	}
	if income && cat.id == "freelance" {
		return "Фриланс / подработка"
	}
	return cat.name
}

func scheduleCategoryKeyboard(income bool) tgbotapi.InlineKeyboardMarkup {
	prefix := "obl:"
	back := "back"
	if income {
		prefix = "inc:"
		back = "home"
	}
	var rows [][]tgbotapi.InlineKeyboardButton
	var row []tgbotapi.InlineKeyboardButton
	for _, id := range domain.ScheduleCategoryIDs(income) {
		cat, ok := categoryByID(id)
		if !ok {
			continue
		}
		label := scheduleCategoryLabel(cat, income)
		row = append(row, tgbotapi.NewInlineKeyboardButtonData(cat.emoji+" "+label, prefix+"category:"+id))
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", prefix+back)))
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func scheduleCategoryPicture(income, editing bool) []byte {
	c, err := newPremiumListCanvas(900, 350)
	if err != nil {
		return nil
	}
	title := "Категория платежа"
	if income {
		title = "Категория дохода"
	}
	c.line(c.normal, "FINTECH RADAR", 64, 82, 30, 772, operationGold, false)
	c.line(c.italic, title, 64, 160, 52, 772, operationCream, false)
	premiumRule(c.image, 64, 836, 190)
	c.line(c.normal, "Выберите подходящую категорию", 64, 242, 32, 772, operationCream, false)
	if !editing {
		c.line(c.normal, "Шаг 1 из 5", 64, 293, 26, 772, operationMuted, false)
	}
	png, err := c.png()
	if err != nil {
		return nil
	}
	return png
}
