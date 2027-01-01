package telegram

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"fintech-radar/internal/domain"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type adaptiveStatusKind string

const (
	adaptiveNormal   adaptiveStatusKind = "normal"
	adaptiveGap      adaptiveStatusKind = "gap"
	adaptiveZero     adaptiveStatusKind = "zero"
	adaptiveNoIncome adaptiveStatusKind = "no_income"
)

type adaptiveStatusData struct {
	statusData
	IncomeKnown    bool
	GapDate        time.Time
	ShortfallCents int64
}

func (d adaptiveStatusData) kind() adaptiveStatusKind {
	if d.ShortfallCents > 0 && !d.GapDate.IsZero() {
		return adaptiveGap
	}
	if !d.IncomeKnown {
		return adaptiveNoIncome
	}
	if d.LimitCents <= 0 {
		return adaptiveZero
	}
	return adaptiveNormal
}

// Read-only: reuse all existing domain/service calculations, never modify a
// balance or a schedule. The date is local to the user, normalized as SQL DATE.
func loadAdaptiveStatus(ctx context.Context, q *storage.Queries, telegramID int64) (adaptiveStatusData, string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	id, err := q.GetUserIDByTelegramID(ctx, telegramID)
	if err != nil {
		return adaptiveStatusData{}, userLookupError(err)
	}
	loc, err := service.UserLocation(ctx, q, id)
	if err != nil {
		return adaptiveStatusData{}, "Не удалось получить часовой пояс."
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	balance, err := q.GetUserTotalBalance(ctx, id)
	if err != nil {
		return adaptiveStatusData{}, "Не удалось получить баланс."
	}
	income, err := service.GetNextIncome(ctx, q, id, today)
	known := err == nil
	if err != nil && !errors.Is(err, service.ErrIncomeNotConfigured) && !errors.Is(err, service.ErrIncomeDue) {
		return adaptiveStatusData{}, "Не удалось получить ожидаемый доход."
	}
	items, err := q.ListUnpaidObligations(ctx, id)
	if err != nil {
		return adaptiveStatusData{}, "Не удалось получить обязательные платежи."
	}
	end := today.AddDate(0, 0, 30)
	if known {
		end = income.Date
	}
	bills, err := service.SumProjectedObligations(items, today, end)
	if err != nil {
		return adaptiveStatusData{}, "Не удалось рассчитать обязательства."
	}
	data := adaptiveStatusData{IncomeKnown: known, statusData: statusData{
		BalanceCents: balance, ObligationsCents: bills, DueCount: income.DueCount,
	}}
	if known {
		data.IncomeCents = income.AmountCents
		data.IncomeDate = income.Date
		data.DaysLeft = int64(income.Date.Sub(today) / (24 * time.Hour))
		data.LimitCents = domain.CalculateDailySafeToSpend(balance, bills, data.DaysLeft)
	}
	forecast, err := service.GetForecastFromSources(ctx, q, id, today)
	if err != nil || forecast == nil {
		return adaptiveStatusData{}, "Не удалось рассчитать прогноз. Попробуйте ещё раз."
	}
	data.GapDate, data.ShortfallCents = forecast.FirstGapDate, forecast.ShortfallCents
	return data, ""
}

func (d adaptiveStatusData) text() string {
	if d.kind() == adaptiveNormal {
		return statusText(d.statusData)
	}
	limit, income, billsLabel := "Не рассчитано", "Не указан", "Обязательства за 30 дней"
	if d.IncomeKnown {
		limit = formatMoney(d.LimitCents)
		income = formatMoney(d.IncomeCents) + " · " + d.IncomeDate.Format("02.01.2006")
		billsLabel = "Обязательства до дохода"
	}
	heading := "Ваш бюджет"
	if d.kind() == adaptiveGap {
		heading = "Риск кассового разрыва"
	}
	message := fmt.Sprintf("%s\n\nДоступно сегодня: %s\nТекущий баланс: %s\nБлижайший доход: %s\n%s: %s",
		heading, limit, formatMoney(d.BalanceCents), income, billsLabel, formatMoney(d.ObligationsCents))
	if d.kind() == adaptiveGap {
		message += fmt.Sprintf("\nПервый прогнозируемый дефицит: %s · %s", d.GapDate.Format("02.01.2006"), formatMoney(d.ShortfallCents))
	}
	if d.kind() == adaptiveNoIncome {
		message += "\nУкажите будущий доход для расчёта лимита."
	}
	if d.DueCount > 0 {
		message += "\n\n" + incomeDueWarning(d.DueCount)
	}
	return message
}

// Use the existing message-bound navigation registry. All actions are
// navigation only; no new financial callback or mutation.
func sendAdaptivePhoto(bot *tgbotapi.BotAPI, chatID int64, section, caption, fallback string, picture []byte) {
	clearPremiumNavigation(bot, chatID)
	keyboard := premiumInlineKeyboard(section)
	var sent tgbotapi.Message
	var err error
	if len(picture) > 0 {
		photo := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{Name: "radar-status.png", Bytes: picture})
		photo.Caption = caption
		photo.ReplyMarkup = keyboard
		sent, err = bot.Send(photo)
	} else {
		msg := tgbotapi.NewMessage(chatID, fallback)
		msg.ReplyMarkup = keyboard
		sent, err = bot.Send(msg)
	}
	if err != nil {
		log.Println("Не удалось отправить карточку Fintech Radar")
		// Avoid repeating the photo after an ambiguous transport error.
		sendMenuRecovery(bot, chatID, fallback)
		return
	}
	now := time.Now()
	premiumNav.remember(premiumNavKey{bot, chatID}, premiumNavSession{
		messageID: sent.MessageID, section: section, expiresAt: now.Add(premiumNavTTL),
	}, now)
}

func sendAdaptiveStatus(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, telegramID, chatID int64) {
	d, message := loadAdaptiveStatus(ctx, q, telegramID)
	if message != "" {
		sendMenuRecovery(bot, chatID, message)
		return
	}
	var picture []byte
	var err error
	section := "status_obligations"
	switch d.kind() {
	case adaptiveNormal:
		picture, err = renderStatusCard(d.statusData)
		section = "status_normal"
	case adaptiveNoIncome:
		picture, err = renderAdaptiveStatusCard(d)
		section = "status_income"
	default:
		picture, err = renderAdaptiveStatusCard(d)
	}
	if err != nil {
		log.Println("Не удалось отрисовать финансовый статус")
		picture = nil
	}
	caption := ""
	if d.DueCount > 0 {
		caption = incomeDueWarning(d.DueCount)
	}
	if d.kind() == adaptiveGap {
		if caption != "" {
			caption += "\n"
		}
		caption += "Прогноз на 30 дней по запланированным поступлениям и платежам."
	}
	sendAdaptivePhoto(bot, chatID, section, caption, d.text(), picture)
}
