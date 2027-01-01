package telegram

import (
	"context"
	"encoding/hex"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// A rejected expense is still a draft, not a financial transaction.
func (f *moneyFlow) showInsufficientFunds(bot *tgbotapi.BotAPI, id int64, session moneySession, balance int64) {
	data := insufficientFundsData{
		Name: session.request.Category, Amount: session.request.AmountCents, Balance: balance,
	}
	missing, ok := data.shortfall()
	if !ok {
		return
	}
	removeMoneyButtons(bot, session.chatID, session.confirmID)
	removeMoneyButtons(bot, session.chatID, session.categoryID)
	session.confirmID, session.categoryID = 0, 0
	session.step = 1
	session.attempted = false
	session.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[id] = session

	token := hex.EncodeToString(session.request.OperationID.Bytes[:])
	markup := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("✏️ Изменить сумму", "txn:change:"+token)),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("➕ Пополнить баланс", "txn:topup:"+token)),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "txn:cancel:"+token)),
	)
	text := fmt.Sprintf("Недостаточно средств.\nРасход: %s\nТекущий баланс: %s\nНе хватает: %s\nБаланс не изменился.",
		formatMoney(data.Amount), formatMoney(balance), formatMoney(missing))
	picture, err := renderInsufficientFundsCard(data)
	var sent tgbotapi.Message
	if err == nil {
		photo := tgbotapi.NewPhoto(session.chatID, tgbotapi.FileBytes{Name: "insufficient_funds.png", Bytes: picture})
		photo.ReplyMarkup = markup
		sent, err = bot.Send(photo)
	}
	if err != nil {
		msg := tgbotapi.NewMessage(session.chatID, text)
		msg.ReplyMarkup = markup
		sent, err = bot.Send(msg)
	}
	if err != nil {
		log.Println("Не удалось показать недостаток средств")
		moneyReply(bot, session.chatID, text+"\nВведите другую сумму.", moneyKeyboard())
		return
	}
	session.confirmID = sent.MessageID
	f.sessions[id] = session
}

func (f *moneyFlow) handleInsufficientFundsCallback(ctx context.Context, bot *tgbotapi.BotAPI, queries *storage.Queries, query *tgbotapi.CallbackQuery, session moneySession, token string) {
	id := query.From.ID
	switch query.Data {
	case "txn:change:" + token:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
		removeMoneyButtons(bot, session.chatID, session.confirmID)
		session.confirmID = 0
		session.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = session
		moneyReply(bot, session.chatID, "Введите новую сумму расхода в рублях.", moneyKeyboard())
	case "txn:topup:" + token:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
		draft := session.request
		f.clear(bot, id)
		message := *query.Message
		message.From = query.From
		f.start(ctx, bot, queries, &message, "income")
		if topup, ok := f.sessions[id]; ok && topup.request.Type == "income" {
			topup.pendingExpense = &draft
			f.sessions[id] = topup
		}
	case "txn:cancel:" + token:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Диалог закрыт"))
		f.clear(bot, id)
		moneyReply(bot, session.chatID, "Операция отменена.", mainKeyboard())
	default:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Устаревшая кнопка."))
	}
}

// A confirmed top-up does not confirm the original expense.
func (f *moneyFlow) resumeExpense(ctx context.Context, bot *tgbotapi.BotAPI, queries *storage.Queries, id, chatID int64, draft *service.TransactionRequest, loc *time.Location) {
	if draft == nil {
		return
	}
	op, err := newMoneyUUID()
	if err != nil {
		moneyReply(bot, chatID, "Не удалось восстановить расход. Запишите его заново.", mainKeyboard())
		return
	}
	req := *draft
	req.OperationID = op
	session := moneySession{location: loc, request: req, chatID: chatID, step: 1, expiresAt: time.Now().Add(15 * time.Minute)}
	f.sessions[id] = session

	preview := loadBalancePreview(ctx, queries, req.UserID, req.AccountID, req.Type, req.AmountCents)
	if preview.Insufficient {
		f.showInsufficientFunds(bot, id, session, preview.Before)
		return
	}
	if !preview.Valid {
		moneyReply(bot, chatID, "Не удалось обновить баланс. Введите сумму расхода ещё раз.", moneyKeyboard())
		return
	}
	session.step = 2
	f.sessions[id] = session
	if req.Category != "" {
		f.confirmCategory(ctx, bot, queries, id, session, req.Category)
		return
	}
	f.showCategories(bot, id, session)
}
