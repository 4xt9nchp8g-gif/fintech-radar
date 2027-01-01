package telegram

import tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

const (
	buttonOperations    = "💸 Операции"
	buttonSettings      = "⚙️ Настройки и помощь"
	buttonNotifications = "🔔 Уведомления"
	buttonGuide         = "📖 Как пользоваться"
	buttonStatus        = "💰 Финансовый статус"
	buttonSuggestions   = "📍 Найти заведения"
	buttonIncome        = "💵 Источники дохода"
	buttonDeposit       = "➕ Пополнить баланс"
	buttonExpense       = "➖ Записать расход"
	buttonObligations   = "📅 Обязательства"
	buttonHistory       = "📊 История операций"
	buttonHome          = "🏠 Моя геопозиция"
	buttonSetHome       = "📍 Сохранить дом"
	buttonDeleteHome    = "🗑 Удалить дом"
	buttonBack          = "⬅️ Главное меню"
	buttonCancel        = "❌ Отмена"
)

// mainKeyboard создаёт главное меню приложения.
func mainKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonStatus), tgbotapi.NewKeyboardButton(buttonOperations)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonIncome), tgbotapi.NewKeyboardButton(buttonObligations)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonSuggestions), tgbotapi.NewKeyboardButton(buttonSettings)),
	)
	keyboard.ResizeKeyboard = true
	return keyboard
}

// operationsKeyboard группирует существующие финансовые сценарии.
func operationsKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonDeposit), tgbotapi.NewKeyboardButton(buttonExpense)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonHistory), tgbotapi.NewKeyboardButton(buttonBack)),
	)
	keyboard.ResizeKeyboard = true
	return keyboard
}

// homeKeyboard создаёт меню управления домашней точкой.
func homeKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonSetHome), tgbotapi.NewKeyboardButton(buttonDeleteHome)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonSettings)),
	)
	keyboard.ResizeKeyboard = true
	return keyboard
}

// menuCommand связывает нажатия кнопок
// с существующими обработчиками команд.
func menuCommand(message *tgbotapi.Message) string {
	switch message.Text {
	case buttonNotifications:
		return "notifications"
	case buttonSettings:
		return "settings"
	case buttonOperations:
		return "operations"
	case buttonGuide, "📖 Гайд по боту", "📘 Гайд по боту":
		return "guide"
	case buttonStatus:
		return "status"
	case buttonSuggestions:
		return "searchmenu"
	case buttonDeposit:
		return "deposit"
	case buttonExpense:
		return "expense"
	case buttonObligations, "📅 Обязательства и подписки":
		return "obligations"
	case buttonHistory:
		return "history"
	case buttonIncome, "💵 Мои источники дохода", "💵 Настроить доход", "💸 Настроить доход":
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

func settingsKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonHome)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonGuide)),
		tgbotapi.NewKeyboardButtonRow(tgbotapi.NewKeyboardButton(buttonBack)),
	)
	keyboard.ResizeKeyboard = true
	return keyboard
}
