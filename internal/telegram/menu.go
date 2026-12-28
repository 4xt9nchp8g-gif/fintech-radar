package telegram

import tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

const (
	buttonStatus      = "💰 Финансовый статус"
	buttonSuggestions = "📍 Найти заведения"
	buttonIncome      = "💵 Настроить доход"
	buttonHome        = "🏠 Моя геопозиция"
	buttonSetHome     = "📍 Сохранить дом"
	buttonDeleteHome  = "🗑 Удалить дом"
	buttonBack        = "⬅️ Главное меню"
	buttonCancel      = "❌ Отмена"
)

// mainKeyboard создаёт главное меню приложения.
func mainKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonStatus),
			tgbotapi.NewKeyboardButton(buttonSuggestions),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonIncome),
			tgbotapi.NewKeyboardButton(buttonHome),
		),
	)

	keyboard.ResizeKeyboard = true

	return keyboard
}

// homeKeyboard создаёт меню управления домашней точкой.
func homeKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonSetHome),
			tgbotapi.NewKeyboardButton(buttonDeleteHome),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonBack),
		),
	)

	keyboard.ResizeKeyboard = true

	return keyboard
}

// menuCommand связывает нажатия кнопок
// с существующими обработчиками команд.
func menuCommand(message *tgbotapi.Message) string {
	switch message.Text {
	case buttonStatus:
		return "status"
	case buttonSuggestions:
		return "searchmenu"
	case buttonIncome:
		return "income"
	case buttonHome:
		return "homemenu"
	case buttonSetHome:
		return "sethome"
	case buttonDeleteHome:
		return "deletehome"
	case buttonBack:
		return "menu"
	case buttonCancel:
		return "cancel"
	default:
		return message.Command()
	}
}
