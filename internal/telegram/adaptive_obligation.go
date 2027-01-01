package telegram

import (
	"context"
	"fmt"
	"time"

	"fintech-radar/internal/storage"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type obligationShortfallData struct {
	Title           string
	Amount, Balance int64
	Date            time.Time
}

func (d obligationShortfallData) valid() bool {
	return d.Balance >= 0 && d.Amount > d.Balance
}

func showObligationShortfall(bot *tgbotapi.BotAPI, chatID int64, d obligationShortfallData) {
	if !d.valid() {
		sendMenuRecovery(bot, chatID, "Баланс изменился. Откройте обязательство повторно. Оплата не записана.")
		return
	}
	picture, err := renderObligationShortfallCard(d)
	if err != nil {
		picture = nil
	}
	text := fmt.Sprintf("Недостаточно средств\n%s\nПлатёж: %s\nДата: %s\nТекущий баланс: %s\nНе хватает: %s\nОбязательство не оплачено.",
		d.Title, formatMoney(d.Amount), d.Date.Format("02.01.2006"), formatMoney(d.Balance), formatMoney(d.Amount-d.Balance))
	sendAdaptivePhoto(bot, chatID, "obligation_shortfall", "", text, picture)
}

// Reload the default account after definitive service refusal. Never invent
// a missing amount when the account could not be refreshed.
func showObligationRefusal(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, userID, chatID int64, title string, amount int64, date time.Time) {
	preview := loadBalancePreview(ctx, q, userID, 0, "expense", amount)
	if preview.Insufficient {
		showObligationShortfall(bot, chatID, obligationShortfallData{title, amount, preview.Before, date})
		return
	}
	sendMenuRecovery(bot, chatID, "Оплата не записана: недостаточно средств. Проверьте текущий баланс и откройте обязательство снова.")
}
