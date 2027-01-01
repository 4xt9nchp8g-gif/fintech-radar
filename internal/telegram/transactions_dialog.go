package telegram

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type moneySession struct {
	location       *time.Location
	request        service.TransactionRequest
	chatID         int64
	step           int
	expiresAt      time.Time
	confirmID      int
	categoryID     int
	attempted      bool
	pendingExpense *service.TransactionRequest
	expenseRisk    service.ExpenseRisk
	riskBalance    int64
}

type moneyFlow struct {
	sessions map[int64]moneySession
}

func newMoneyFlow() *moneyFlow {
	return &moneyFlow{sessions: make(map[int64]moneySession)}
}

// moneyReply sends an ordinary reply without logging Telegram request URLs.
func moneyReply(bot *tgbotapi.BotAPI, chatID int64, text string, markup interface{}) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = markup
	if _, err := bot.Send(msg); err != nil {
		log.Println("Ошибка отправки финансового сообщения")
	}
}

func moneyKeyboard(rows ...[]string) tgbotapi.ReplyKeyboardMarkup {
	var buttons [][]tgbotapi.KeyboardButton
	for _, row := range rows {
		var keys []tgbotapi.KeyboardButton
		for _, label := range row {
			keys = append(keys, tgbotapi.NewKeyboardButton(label))
		}
		buttons = append(buttons, keys)
	}
	buttons = append(buttons, tgbotapi.NewKeyboardButtonRow(
		tgbotapi.NewKeyboardButton(buttonCancel),
	))
	keyboard := tgbotapi.NewReplyKeyboard(buttons...)
	keyboard.ResizeKeyboard = true
	return keyboard
}

func moneyCategoryMarkup(session moneySession) tgbotapi.InlineKeyboardMarkup {
	token := hex.EncodeToString(session.request.OperationID.Bytes[:])
	categories := categoriesFor(session.request.Type)
	var rows [][]tgbotapi.InlineKeyboardButton
	for i := 0; i < len(categories); i += 2 {
		var row []tgbotapi.InlineKeyboardButton
		for _, cat := range categories[i:min(i+2, len(categories))] {
			row = append(row, tgbotapi.NewInlineKeyboardButtonData(cat.emoji+" "+cat.name, "txn:cat:"+token+":"+cat.id))
		}
		rows = append(rows, row)
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "txn:cancel:"+token)))
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func removeMoneyButtons(bot *tgbotapi.BotAPI, chatID int64, messageID int) {
	if messageID == 0 {
		return
	}
	edit := tgbotapi.NewEditMessageReplyMarkup(chatID, messageID, tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}})
	_, _ = bot.Request(edit)
}

func (f *moneyFlow) showCategories(bot *tgbotapi.BotAPI, id int64, session moneySession) {
	keyboard := moneyCategoryMarkup(session)
	picture, err := renderMoneyCategoryCard(session.request.Type, session.request.AmountCents)
	var sent tgbotapi.Message
	if err == nil {
		photo := tgbotapi.NewPhoto(session.chatID, tgbotapi.FileBytes{Name: "categories.png", Bytes: picture})
		photo.ReplyMarkup = keyboard
		sent, err = bot.Send(photo)
	}
	if err != nil {
		msg := tgbotapi.NewMessage(session.chatID, "Шаг 2 из 3. Выберите категорию.\n"+historyAmount(session.request.Type, session.request.AmountCents))
		msg.ReplyMarkup = keyboard
		sent, err = bot.Send(msg)
	}
	if err != nil {
		moneyReply(bot, session.chatID, "Не удалось показать категории. Напишите название из списка, например «Другое», или отмените операцию.", tgbotapi.NewRemoveKeyboard(true))
		return
	}
	removeMoneyButtons(bot, session.chatID, session.categoryID)
	session.categoryID = sent.MessageID
	f.sessions[id] = session
}

func newMoneyUUID() (pgtype.UUID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return pgtype.UUID{}, err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return pgtype.UUID{Bytes: b, Valid: true}, nil
}

// parseMoneyCents accepts e.g. 1500, 149.90 or 149,90. No float64.
func parseMoneyCents(text string) (int64, error) {
	text = strings.ReplaceAll(strings.TrimSpace(text), ",", ".")
	parts := strings.Split(text, ".")
	bad := errors.New("введите положительную сумму в рублях")

	isDigits := func(s string) bool {
		if s == "" {
			return false
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}

	if len(parts) > 2 || !isDigits(parts[0]) {
		return 0, bad
	}
	rubles, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, bad
	}
	var kopecks int64
	if len(parts) == 2 {
		fraction := parts[1]
		if !isDigits(fraction) || len(fraction) > 2 {
			return 0, bad
		}
		if len(fraction) == 1 {
			fraction += "0"
		}
		kopecks, err = strconv.ParseInt(fraction, 10, 64)
		if err != nil {
			return 0, bad
		}
	}
	const maxInt64 = 1<<63 - 1
	if rubles > (maxInt64-kopecks)/100 {
		return 0, bad
	}
	amount := rubles*100 + kopecks
	if amount <= 0 {
		return 0, bad
	}
	return amount, nil
}

func (f *moneyFlow) clear(bot *tgbotapi.BotAPI, telegramID int64) {
	session, ok := f.sessions[telegramID]
	delete(f.sessions, telegramID)
	if ok {
		removeMoneyButtons(bot, session.chatID, session.confirmID)
		removeMoneyButtons(bot, session.chatID, session.categoryID)
	}
}

func (f *moneyFlow) start(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	message *tgbotapi.Message,
	kind string,
) {
	now := time.Now()
	for id, session := range f.sessions {
		if now.After(session.expiresAt) {
			delete(f.sessions, id)
		}
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	userID, err := queries.GetUserIDByTelegramID(dbCtx, message.From.ID)
	if err != nil {
		moneyReply(bot, message.Chat.ID, userLookupError(err), mainKeyboard())
		return
	}
	loc, err := service.UserLocation(dbCtx, queries, userID)
	if err != nil {
		sendMenuRecovery(bot, message.Chat.ID, "Не удалось получить часовой пояс.")
		return
	}
	account, err := queries.GetDefaultAccount(dbCtx, userID)
	if err != nil {
		log.Printf("GetDefaultAccount: %v", err)
		moneyReply(bot, message.Chat.ID, "Не удалось получить основной счёт.", mainKeyboard())
		return
	}
	id, err := newMoneyUUID()
	if err != nil {
		log.Printf("newMoneyUUID: %v", err)
		moneyReply(bot, message.Chat.ID, "Не удалось начать операцию. Попробуйте позже.", mainKeyboard())
		return
	}
	f.sessions[message.From.ID] = moneySession{
		location: loc,
		request: service.TransactionRequest{
			OperationID: id,
			UserID:      userID,
			AccountID:   account.ID,
			Type:        kind,
		},
		chatID:    message.Chat.ID,
		step:      1,
		expiresAt: now.Add(15 * time.Minute),
	}
	title := "➕ Пополнение баланса"
	if kind == "expense" {
		title = "➖ Запись расхода"
	}
	moneyReply(bot, message.Chat.ID,
		fmt.Sprintf("%s\n\nШаг 1 из 3.\nСчёт: %s\nБаланс: %s\n\nВведите сумму в рублях. Например: 1500.",
			title, account.Name, formatMoney(account.BalanceCents)),
		moneyKeyboard(),
	)
}

func (f *moneyFlow) handleMessage(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	message *tgbotapi.Message,
	command string,
) bool {
	id, chatID := message.From.ID, message.Chat.ID
	session, ok := f.sessions[id]
	if !ok {
		return false
	}
	if command == "cancel" {
		f.clear(bot, id)
		text := "Операция отменена."
		if session.attempted {
			text = "Диалог закрыт. Если операция уже подтверждалась, проверьте историю."
		}
		moneyReply(bot, chatID, text, mainKeyboard())
		return true
	}
	if command != "" {
		f.clear(bot, id)
		return false
	}
	if time.Now().After(session.expiresAt) {
		f.clear(bot, id)
		moneyReply(bot, chatID, "Время операции истекло. При необходимости проверьте историю.", mainKeyboard())
		return true
	}
	text := strings.TrimSpace(message.Text)
	switch session.step {
	case 1:
		amount, err := parseMoneyCents(text)
		if err != nil {
			moneyReply(bot, chatID, "Введите положительную сумму. Например: 1500.", moneyKeyboard())
			return true
		}
		// Early validation for the UI. The guarded debit in ApplyTransaction
		// is still required: the balance may change before confirmation.
		if session.request.Type == "expense" {
			dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			balance, err := queries.GetAccountBalance(dbCtx, storage.GetAccountBalanceParams{
				ID:     session.request.AccountID,
				UserID: session.request.UserID,
			})
			cancel()
			if err != nil {
				log.Printf("GetAccountBalance: %v", err)
				moneyReply(bot, chatID, "Не удалось проверить баланс. Попробуйте ввести сумму ещё раз.", moneyKeyboard())
				return true
			}
			if amount > balance {
				session.request.AmountCents = amount
				f.showInsufficientFunds(bot, id, session, balance)
				return true
			}
		}
		removeMoneyButtons(bot, chatID, session.confirmID)
		session.confirmID = 0
		session.request.AmountCents = amount
		session.step = 2
		session.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = session
		moneyReply(bot, chatID, "Сумма принята.", tgbotapi.NewRemoveKeyboard(true))
		if session.request.Type == "expense" && session.request.Category != "" {
			f.confirmCategory(ctx, bot, queries, id, session, session.request.Category)
		} else {
			f.showCategories(bot, id, session)
		}
	case 2:
		// Typed input may select a known preset, but cannot create a new category.
		cat, known := categoryForName(text)
		if _, allowed := selectableCategory(session.request.Type, cat.id); !known || !allowed {
			moneyReply(bot, chatID, "Выберите категорию кнопкой или напишите «Другое».", tgbotapi.NewRemoveKeyboard(true))
			if session.categoryID == 0 {
				f.showCategories(bot, id, session)
			}
			return true
		}
		f.confirmCategory(ctx, bot, queries, id, session, cat.name)
	case 3:
		moneyReply(bot, chatID, "Подтвердите операцию кнопкой под предыдущим сообщением или нажмите «Отмена».", moneyKeyboard())
	}
	return true
}

// Inline selections and known typed categories use the same path.
func (f *moneyFlow) confirmCategory(ctx context.Context, bot *tgbotapi.BotAPI, queries *storage.Queries, id int64, session moneySession, text string) bool {
	chatID := session.chatID
	session.request.Category = text
	session.step = 3
	session.expiresAt = time.Now().Add(15 * time.Minute)
	token := hex.EncodeToString(session.request.OperationID.Bytes[:])
	title := "Пополнение"
	if session.request.Type == "expense" {
		title = "Расход"
	}
	preview := loadBalancePreview(ctx, queries,
		session.request.UserID, session.request.AccountID,
		session.request.Type, session.request.AmountCents)
	if preview.Insufficient {
		f.showInsufficientFunds(bot, id, session, preview.Before)
		return true
	}
	risk := service.ExpenseRisk{}
	if session.request.Type == "expense" && preview.Valid {
		risk = loadExpenseRisk(ctx, queries, session)
	}
	session.expenseRisk = risk
	session.riskBalance = preview.Before
	warning := ""
	if session.request.Type == "expense" {
		warning = expenseLimitWarningText(risk)
	}
	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf(
		"Шаг 3 из 3. Подтверждение\n\n%s: %s\nКатегория: %s\n\nЗаписать эту операцию в Fintech Radar?",
		title, formatMoney(session.request.AmountCents), session.request.Category,
	)+preview.text())
	if warning != "" {
		msg.Text += "\n\n" + warning
	}
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Подтвердить", "txn:ok:"+token),
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "txn:cancel:"+token),
		),
	)
	heading := "Пополнить баланс?"
	if session.request.Type == "expense" {
		heading = "Записать расход?"
	}
	picture := operationConfirmationPicture(operationConfirmationData{
		Heading: heading, Name: session.request.Category,
		Kind: session.request.Type, Amount: session.request.AmountCents,
		Preview: preview,
	})
	if risk.Exceeded {
		msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("✅ Записать расход", "txn:ok:"+token)),
			tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("✏️ Изменить сумму", "txn:change:"+token)),
			tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "txn:cancel:"+token)),
		)
		// Never show the ordinary confirmation if the warning image fails.
		picture, _ = renderExpenseLimitCard(session.request.Category, session.request.AmountCents, preview, risk)
	}
	var sent tgbotapi.Message
	var err error
	if len(picture) > 0 {
		photo := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{Name: "confirmation.png", Bytes: picture})
		if session.request.Type == "expense" && !risk.Known {
			photo.Caption = warning
		}
		photo.ReplyMarkup = msg.ReplyMarkup
		sent, err = bot.Send(photo)
	}
	if len(picture) == 0 || err != nil {
		sent, err = bot.Send(msg)
	}
	if err != nil {
		log.Println("Не удалось отправить подтверждение операции")
		moneyReply(bot, chatID, "Не удалось показать подтверждение. Выберите категорию ещё раз.", tgbotapi.NewRemoveKeyboard(true))
		// Keep original session (step 2 and the same UUID).
		return true
	}
	removeMoneyButtons(bot, chatID, session.categoryID)
	removeMoneyButtons(bot, chatID, session.confirmID)
	session.categoryID = 0
	session.confirmID = sent.MessageID
	f.sessions[id] = session
	return true
}

func (f *moneyFlow) handleCallback(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	queries *storage.Queries,
	query *tgbotapi.CallbackQuery,
) {
	if query.From == nil || query.Message == nil || query.Message.Chat == nil || query.Message.Chat.Type != "private" {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Недоступно."))
		return
	}
	id, chatID := query.From.ID, query.Message.Chat.ID
	session, ok := f.sessions[id]
	if !ok || session.chatID != chatID || time.Now().After(session.expiresAt) {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Эта операция уже закрыта или истекла."))
		return
	}
	token := hex.EncodeToString(session.request.OperationID.Bytes[:])
	if session.step == 1 && session.confirmID != 0 && session.confirmID == query.Message.MessageID {
		f.handleInsufficientFundsCallback(ctx, bot, queries, query, session, token)
		return
	}
	if session.step == 2 && session.categoryID != 0 && session.categoryID == query.Message.MessageID {
		switch {
		case query.Data == "txn:cancel:"+token:
			_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Диалог закрыт"))
			f.clear(bot, id)
			moneyReply(bot, chatID, "Операция отменена.", mainKeyboard())
		case strings.HasPrefix(query.Data, "txn:cat:"+token+":"):
			cat, valid := selectableCategory(session.request.Type, strings.TrimPrefix(query.Data, "txn:cat:"+token+":"))
			if !valid {
				_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Категория недоступна."))
				return
			}
			_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
			f.confirmCategory(ctx, bot, queries, id, session, cat.name)
		default:
			_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Устаревшая кнопка."))
		}
		return
	}
	if session.step != 3 || session.confirmID != query.Message.MessageID {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Эта кнопка уже недоступна."))
		return
	}
	switch query.Data {
	case "txn:change:" + token:
		if !session.expenseRisk.Exceeded || session.attempted {
			_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Эта кнопка уже недоступна."))
			return
		}
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
		removeMoneyButtons(bot, chatID, session.confirmID)
		session.confirmID = 0
		session.step = 1
		session.expenseRisk = service.ExpenseRisk{}
		session.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = session
		moneyReply(bot, chatID, "Введите новую сумму расхода в рублях.", moneyKeyboard())
		return
	case "txn:cancel:" + token:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Диалог закрыт"))
		f.clear(bot, id)
		text := "Операция отменена."
		if session.attempted {
			text = "Диалог закрыт. Проверьте историю, если операция уже подтверждалась."
		}
		moneyReply(bot, chatID, text, mainKeyboard())
		return
	case "txn:ok:" + token:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Обрабатываем операцию…"))
	default:
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Устаревшая кнопка."))
		return
	}

	// Refresh advice before first confirmation. Never interrupt an uncertain
	// retry: ApplyTransaction must resolve the same operation UUID.
	if !session.attempted && session.request.Type == "expense" {
		fresh := loadBalancePreview(ctx, queries, session.request.UserID,
			session.request.AccountID, session.request.Type, session.request.AmountCents)
		if fresh.Insufficient {
			f.showInsufficientFunds(bot, id, session, fresh.Before)
			return
		}
		if fresh.Valid {
			risk := loadExpenseRisk(ctx, queries, session)
			if expenseRiskNeedsRefresh(session.expenseRisk, risk, session.riskBalance, fresh.Before) {
				f.confirmCategory(ctx, bot, queries, id, session, session.request.Category)
				return
			}
		}
	}

	// Retries always reuse this operation UUID, even after an uncertain error.
	session.attempted = true
	session.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[id] = session
	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	result, err := service.ApplyTransaction(opCtx, pool, rdb, session.request)
	cancel()
	if err != nil {
		switch {
		case errors.Is(err, service.ErrTransactionInsufficientFunds):
			preview := loadBalancePreview(ctx, queries,
				session.request.UserID, session.request.AccountID,
				session.request.Type, session.request.AmountCents)
			if preview.Insufficient {
				f.showInsufficientFunds(bot, id, session, preview.Before)
			} else {
				removeMoneyButtons(bot, chatID, session.confirmID)
				session.confirmID = 0
				session.step = 1
				session.attempted = false
				f.sessions[id] = session
				moneyReply(bot, chatID, "Баланс изменился. Введите сумму ещё раз.", moneyKeyboard())
			}
		case errors.Is(err, service.ErrTransactionAccountNotFound):
			f.clear(bot, id)
			moneyReply(bot, chatID, "Счёт не найден. Проверьте историю операций.", mainKeyboard())
		case errors.Is(err, service.ErrTransactionConflict):
			f.clear(bot, id)
			moneyReply(bot, chatID, "Не удалось подтвердить операцию. Проверьте историю.", mainKeyboard())
		default:
			log.Printf("ApplyTransaction: %v", err)
			moneyReply(bot, chatID, "Не удалось подтвердить результат. Повторите нажатие той же кнопки или проверьте историю. Не создавайте новую операцию, пока результат не ясен.", moneyKeyboard())
		}
		return
	}
	f.clear(bot, id)
	heading := "Баланс\nпополнен"

	if result.Type == "expense" {
		heading = "Расход\nзаписан"
	}

	sendTransactionReceipt(
		bot,
		chatID,
		heading,
		session.request.Category,
		result, session.location,
	)
	if session.pendingExpense != nil && session.request.Type == "income" {
		f.resumeExpense(ctx, bot, queries, id, chatID, session.pendingExpense, session.location)
	}
}

func sendMoneyHistory(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	telegramID, chatID int64,
) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	userID, err := queries.GetUserIDByTelegramID(dbCtx, telegramID)
	if err != nil {
		moneyReply(bot, chatID, userLookupError(err), mainKeyboard())
		return
	}
	loc, err := service.UserLocation(dbCtx, queries, userID)
	if err != nil {
		sendMenuRecovery(bot, chatID, "Не удалось получить часовой пояс.")
		return
	}
	rows, err := queries.ListUserTransactions(dbCtx, userID)
	if err != nil {
		log.Printf("ListUserTransactions: %v", err)
		moneyReply(bot, chatID, "Не удалось получить историю.", mainKeyboard())
		return
	}
	if len(rows) == 0 {
		moneyReply(bot, chatID, "📊 История пока пуста.", mainKeyboard())
		return
	}
	var text strings.Builder
	text.WriteString("📊 Последние операции (до 20)\n\n")
	for _, row := range rows {
		sign := "+"
		if row.Type == "expense" {
			sign = "−"
		}
		category := strings.Join(strings.Fields(row.Category), " ")
		runes := []rune(category)
		if len(runes) > 48 {
			category = string(runes[:48]) + "…"
		}
		entry := fmt.Sprintf("%s · %s %s\n%s\n\n",
			row.CreatedAt.Time.In(loc).Format("02.01.2006"),
			sign, formatMoney(row.AmountCents), category,
		)
		// Keep the response below Telegram's message limit.
		if text.Len()+len(entry) > 3500 {
			text.WriteString("Показана часть истории.")
			break
		}
		text.WriteString(entry)
	}
	moneyReply(bot, chatID, strings.TrimSpace(text.String()), mainKeyboard())
}
