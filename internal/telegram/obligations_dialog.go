package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const obligationPageSize = 5

type obligationSession struct {
	location       *time.Location
	categoryID     string
	userID, chatID int64
	messageID      int
	step           string
	expiresAt      time.Time
	page           int
	selection      string

	title     string
	amount    int64
	recurring bool
	dueDate   time.Time
	anchorDay int

	selectedID  int64
	operationID pgtype.UUID
}

type obligationFlow struct {
	sessions map[int64]obligationSession
}

func newObligationFlow() *obligationFlow {
	return &obligationFlow{sessions: make(map[int64]obligationSession)}
}

func removeObligationButtons(bot *tgbotapi.BotAPI, s obligationSession) {
	if s.messageID == 0 {
		return
	}
	edit := tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID,
		tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}})
	_, _ = bot.Request(edit)
}

func (f *obligationFlow) clear(bot *tgbotapi.BotAPI, telegramID int64) {
	if s, ok := f.sessions[telegramID]; ok {
		delete(f.sessions, telegramID)
		removeObligationButtons(bot, s)
	}
}

// publish выдаёт новые кнопки и делает предыдущие недействительными.
func (f *obligationFlow) publish(
	bot *tgbotapi.BotAPI, telegramID int64, s obligationSession,
	text string, keyboard tgbotapi.InlineKeyboardMarkup,
	pictures ...[]byte,
) {
	removeObligationButtons(bot, s)
	delete(f.sessions, telegramID)
	var sent tgbotapi.Message
	var err error

	if len(pictures) > 0 && len(pictures[0]) > 0 {
		photo := tgbotapi.NewPhoto(
			s.chatID,
			tgbotapi.FileBytes{
				Name:  "obligations.png",
				Bytes: pictures[0],
			},
		)

		photo.ReplyMarkup = keyboard
		if s.step == "list" && s.selection == "pay" {
			photo.Caption = "Выберите оплаченный платёж."
		}
		if s.step == "list" && s.selection == "manage" {
			photo.Caption = "Выберите обязательство для управления."
		}
		sent, err = bot.Send(photo)
	}

	if len(pictures) == 0 || len(pictures[0]) == 0 || err != nil {
		msg := tgbotapi.NewMessage(s.chatID, text)
		msg.ReplyMarkup = keyboard
		sent, err = bot.Send(msg)
	}
	if err != nil {
		log.Println("Не удалось отправить меню обязательств")
		moneyReply(bot, s.chatID, "Не удалось открыть меню. Откройте раздел ещё раз.", mainKeyboard())
		return
	}
	s.messageID = sent.MessageID
	s.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[telegramID] = s
}

func oblButton(label, data string) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(label, "obl:"+data)
}

func oblTitle(title string) string {
	runes := []rune(strings.Join(strings.Fields(title), " "))
	if len(runes) > 60 {
		return string(runes[:59]) + "…"
	}
	return string(runes)
}

func oblPeriod(ob storage.Obligation) string {
	if ob.IsRecurring {
		if ob.AnchorDay.Valid {
			return fmt.Sprintf("Ежемесячно, %d числа", ob.AnchorDay.Int16)
		}
		return "Ежемесячно"
	}
	return "Разовый платёж"
}

func (f *obligationFlow) start(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	message *tgbotapi.Message,
) {
	now := time.Now()
	for id, s := range f.sessions {
		if now.After(s.expiresAt) {
			delete(f.sessions, id)
		}
	}
	id := message.From.ID
	f.clear(bot, id)
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	userID, err := queries.GetUserIDByTelegramID(dbCtx, id)
	cancel()
	if err != nil {
		moneyReply(bot, message.Chat.ID, userLookupError(err), mainKeyboard())
		return
	}
	moneyReply(bot, message.Chat.ID, "📅 Управление обязательствами", mainKeyboard())
	f.show(ctx, bot, queries, id, obligationSession{userID: userID, chatID: message.Chat.ID})
}

// show выводит ближайшие неоплаченные обязательства с постраничной навигацией.
func (f *obligationFlow) show(
	ctx context.Context, bot *tgbotapi.BotAPI, queries *storage.Queries,
	id int64, s obligationSession,
) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	loc, err := service.UserLocation(dbCtx, queries, s.userID)
	if err != nil {
		f.clear(bot, id)
		sendMenuRecovery(bot, s.chatID, "Не удалось получить часовой пояс.")
		cancel()
		return
	}
	s.location = loc
	items, err := queries.ListUnpaidObligations(dbCtx, s.userID)
	if err != nil {
		log.Printf("ListUnpaidObligations: %v", err)
		f.clear(bot, id)
		moneyReply(bot, s.chatID, "Не удалось получить обязательства.", mainKeyboard())
		return
	}
	pages := (len(items) + obligationPageSize - 1) / obligationPageSize
	if pages == 0 {
		pages = 1
	}
	if s.page < 0 {
		s.page = 0
	}
	if s.page >= pages {
		s.page = pages - 1
	}

	var text strings.Builder
	text.WriteString("📅 Обязательства и подписки\n\n")
	if s.selection == "pay" {
		text.WriteString("Выберите оплаченный платёж.\n\n")
	}
	if s.selection == "manage" {
		text.WriteString("Выберите обязательство для управления.\n\n")
	}
	var rows [][]tgbotapi.InlineKeyboardButton
	if len(items) == 0 {
		text.WriteString("Неоплаченных платежей пока нет.\n")
	}
	start := s.page * obligationPageSize
	end := min(start+obligationPageSize, len(items))
	for i := start; i < end; i++ {
		ob := items[i]
		n := i - start + 1
		status := ""
		if ob.DueDate.Time.Before(incomeToday(s.location)) {
			status = " · Просрочено"
		}
		fmt.Fprintf(&text, "%d. %s — %s\n%s · %s%s\n\n",
			n, oblTitle(ob.Title), formatMoney(ob.AmountCents),
			ob.DueDate.Time.Format("02.01.2006"), oblPeriod(ob), status)
		cat := categoryForStored(ob.CategoryID, ob.Title)
		switch s.selection {
		case "pay":
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton(
				fmt.Sprintf("%s %d. %s · %s", cat.emoji, n, historyLabel(ob.Title, 26), formatMoney(ob.AmountCents)), fmt.Sprintf("pay:%d", ob.ID))))
		case "manage":
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton(
				fmt.Sprintf("%s %d. %s", cat.emoji, n, historyLabel(ob.Title, 36)), fmt.Sprintf("manage:%d", ob.ID))))
		}

	}
	// Сумма всех неоплаченных платежей до дохода, а не только текущей страницы.
	projectionToday := incomeToday(s.location)

	summary := financeListSummary{
		today: incomeToday(s.location),
		label: "Платежи до ближайшего дохода",
		value: "Не рассчитано",
	}

	if income, err := service.GetNextIncome(
		dbCtx, queries, s.userID, projectionToday,
	); err == nil {

		total, err := service.SumProjectedObligations(
			items, projectionToday, income.Date,
		)

		if err != nil {
			log.Printf("SumProjectedObligations: %v", err)
		} else {
			summary.value = formatMoney(total)
		}
	}

	fmt.Fprintf(
		&text, "%s: %s\n",
		summary.label, summary.value,
	)

	if pages > 1 {
		var nav []tgbotapi.InlineKeyboardButton
		if s.page > 0 {
			nav = append(nav, oblButton("‹", fmt.Sprintf("page:%d", s.page-1)))
		}
		nav = append(nav, oblButton(fmt.Sprintf("%d / %d", s.page+1, pages), "noop"))
		if s.page+1 < pages {
			nav = append(nav, oblButton("›", fmt.Sprintf("page:%d", s.page+1)))
		}
		rows = append(rows, nav)
	}
	if s.selection == "" {
		if len(items) > 0 {
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton("✅ Оплатить обязательство", "choosepay")))
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton("⚙️ Управление обязательствами", "choosemanage")))
		}
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton("➕ Добавить платёж", "add")))
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton("⬅️ Главное меню", "exit")))
	} else {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(oblButton("⬅️ Назад", "back")))
	}

	s.step = "list"
	s.selectedID = 0
	s.operationID = pgtype.UUID{}
	picture, err := renderObligationsCard(
		items[start:end], s.page, pages, summary,
	)

	if err != nil {
		log.Printf("renderObligationsCard: %v", err)
		picture = nil
	}

	f.publish(
		bot, id, s,
		strings.TrimSpace(text.String()),
		tgbotapi.NewInlineKeyboardMarkup(rows...),
		picture,
	)
}

func (f *obligationFlow) handleMessage(
	bot *tgbotapi.BotAPI, message *tgbotapi.Message, command string,
) bool {
	id, chatID := message.From.ID, message.Chat.ID
	s, ok := f.sessions[id]
	if !ok || s.chatID != chatID {
		return false
	}
	if command == "cancel" {
		f.clear(bot, id)
		moneyReply(bot, chatID, "Диалог закрыт. Если оплата уже подтверждалась, проверьте историю.", mainKeyboard())
		return true
	}
	if command != "" {
		f.clear(bot, id)
		return false
	}
	if time.Now().After(s.expiresAt) {
		f.clear(bot, id)
		moneyReply(bot, chatID, "Время диалога истекло. Откройте раздел заново.", mainKeyboard())
		return true
	}
	text := strings.TrimSpace(message.Text)
	switch s.step {
	case "title":
		if text == "" || utf8.RuneCountInString(text) > 60 || strings.ContainsAny(text, "\r\n") {
			moneyReply(bot, chatID, "Введите название платежа одной строкой, до 60 символов.", moneyKeyboard())
			return true
		}
		s.title = text
		s.step = "amount"
		s.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = s
		moneyReply(bot, chatID, "Шаг 3 из 5. Введите сумму в рублях, например 1500.", moneyKeyboard())
	case "amount":
		amount, err := parseMoneyCents(text)
		if err != nil {
			moneyReply(bot, chatID, "Введите положительную сумму в рублях, до двух знаков после запятой.", moneyKeyboard())
			return true
		}
		s.amount = amount
		s.step = "period"
		f.publish(bot, id, s, "Шаг 4 из 5. Как часто повторяется платёж?", tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(oblButton("Разовый", "once"), oblButton("Ежемесячный", "monthly")),
			tgbotapi.NewInlineKeyboardRow(oblButton("❌ Отмена", "cancel")),
		))
	default:
		moneyReply(bot, chatID, "Выберите действие кнопкой под предыдущим сообщением.", nil)
	}
	return true
}

func (f *obligationFlow) createConfirmation(bot *tgbotapi.BotAPI, id int64, s obligationSession) {
	s.step = "create"
	period := "Разовый платёж"
	if s.recurring {
		period = fmt.Sprintf("Ежемесячно, %d числа", s.anchorDay)
	}
	f.publish(bot, id, s, fmt.Sprintf("Добавить обязательство?\n\n%s\nСумма: %s\nДата: %s\n%s\n\nБаланс изменится только после записи оплаты. Дневной лимит может уменьшиться уже сейчас.",
		s.title, formatMoney(s.amount), s.dueDate.Format("02.01.2006"), period),
		tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(oblButton("✅ Сохранить", "save"), oblButton("❌ Отмена", "cancel")),
		), schedulePreviewPicture("Новое обязательство", s.title, period, s.dueDate.Format("02.01.2006"), "Баланс изменится только после оплаты.", s.amount, false, s.categoryID))
}

func (f *obligationFlow) handleCallback(
	ctx context.Context, bot *tgbotapi.BotAPI, pool *pgxpool.Pool,
	rdb *redis.Client, queries *storage.Queries, query *tgbotapi.CallbackQuery,
) {
	if query.From == nil || query.Message == nil || query.Message.Chat == nil || query.Message.Chat.Type != "private" {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Недоступно."))
		return
	}
	id := query.From.ID
	s, ok := f.sessions[id]
	if !ok || s.messageID != query.Message.MessageID || s.chatID != query.Message.Chat.ID || time.Now().After(s.expiresAt) {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Меню устарело."))
		if privateNavQuery(query) {
			sendMenuRecovery(bot, id, "Этот раздел уже неактуален. Вернитесь в главное меню.")
		}
		return
	}
	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
	action := strings.TrimPrefix(query.Data, "obl:")
	if s.step == "date" || s.step == "period" {
		db, cancel := context.WithTimeout(ctx, 5*time.Second)
		loc, err := service.UserLocation(db, queries, s.userID)
		cancel()
		if err != nil {
			sendMenuRecovery(bot, s.chatID, "Не удалось получить часовой пояс.")
			return
		}
		if s.location != nil && loc.String() != s.location.String() && s.step == "date" {
			s.location = loc
			today := incomeToday(loc)
			f.publish(bot, id, s, "Часовой пояс изменился. Выберите дату заново.", calendarKeyboardFor(today, "obl", true, today))
			return
		}
		s.location = loc
	}
	if action == "noop" {
		return
	}
	if action == "exit" {
		f.clear(bot, id)
		sendPremiumMenu(bot, s.chatID, "main")
		return
	}
	if action == "cancel" {
		f.clear(bot, id)
		moneyReply(bot, s.chatID, "Диалог закрыт. При необходимости проверьте список или историю операций.", mainKeyboard())
		return
	}
	if action == "back" {
		s.selection = ""
		f.show(ctx, bot, queries, id, s)
		return
	}

	switch s.step {
	case "list":
		switch {
		case action == "choosepay" || action == "choosemanage":
			if s.selection != "" {
				return
			}
			s.selection = "pay"
			if action == "choosemanage" {
				s.selection = "manage"
			}
			f.show(ctx, bot, queries, id, s)
		case action == "add":
			if s.selection != "" {
				return
			}
			removeObligationButtons(bot, s)
			s = obligationSession{location: s.location, userID: s.userID, chatID: s.chatID, step: "category"}
			f.publish(bot, id, s, "Шаг 1 из 5. Выберите категорию обязательства.", scheduleCategoryKeyboard(false), scheduleCategoryPicture(false, false))

		case strings.HasPrefix(action, "page:"):
			page, err := strconv.Atoi(strings.TrimPrefix(action, "page:"))
			if err != nil || page < 0 {
				return
			}
			s.page = page
			f.show(ctx, bot, queries, id, s)

		case strings.HasPrefix(action, "pay:") || strings.HasPrefix(action, "manage:"):
			if (strings.HasPrefix(action, "pay:") && s.selection != "pay") || (strings.HasPrefix(action, "manage:") && s.selection != "manage") {
				return
			}
			parts := strings.SplitN(action, ":", 2)
			obID, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || obID <= 0 {
				return
			}
			dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			ob, err := queries.GetObligationByID(dbCtx, storage.GetObligationByIDParams{ID: obID, UserID: s.userID})
			cancel()
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && ob.PaidAt.Valid) {
				moneyReply(bot, s.chatID, "Платёж уже закрыт или удалён.", mainKeyboard())
				f.show(ctx, bot, queries, id, s)
				return
			}
			if err != nil {
				log.Printf("GetObligationByID: %v", err)
				moneyReply(bot, s.chatID, "Не удалось получить платёж. Попробуйте ещё раз.", mainKeyboard())
				return
			}
			s.selectedID = obID
			if parts[0] == "pay" {
				uuid, err := newMoneyUUID()
				if err != nil {
					moneyReply(bot, s.chatID, "Не удалось начать оплату. Попробуйте ещё раз.", mainKeyboard())
					return
				}
				s.operationID = uuid
				s.step = "pay"
				s.amount = ob.AmountCents
				s.dueDate = ob.DueDate.Time
				s.title = ob.Title
				s.categoryID = ob.CategoryID
				preview := loadBalancePreview(ctx, queries, s.userID, 0, "expense", ob.AmountCents)
				if preview.Insufficient {
					f.clear(bot, id)
					showObligationShortfall(bot, s.chatID, obligationShortfallData{
						Title: ob.Title, Amount: ob.AmountCents, Balance: preview.Before, Date: ob.DueDate.Time,
					})
					return
				}
				picture := operationConfirmationPicture(operationConfirmationData{
					Heading: "Записать оплату?", Name: ob.Title, CategoryID: ob.CategoryID,
					Kind: "expense", Amount: ob.AmountCents, Preview: preview,
					Details: []string{"Плановая дата: " + ob.DueDate.Time.Format("02.01.2006")},
				})
				f.publish(bot, id, s, fmt.Sprintf("Записать оплату?\n\n%s\nСумма: %s\nДата: %s\n\nРасход будет списан с основного счёта в Fintech Radar.",
					oblTitle(ob.Title), formatMoney(ob.AmountCents), ob.DueDate.Time.Format("02.01.2006"))+
					preview.text(),
					tgbotapi.NewInlineKeyboardMarkup(
						tgbotapi.NewInlineKeyboardRow(oblButton("✅ Оплачено", "payok"), oblButton("⬅️ Назад", "back")),
					), picture)
			} else {
				s.step = "manageItem"
				s.title = ob.Title
				s.amount = ob.AmountCents
				f.publish(bot, id, s, fmt.Sprintf("%s — %s\n%s\n%s", oblTitle(ob.Title), formatMoney(ob.AmountCents), oblPeriod(ob), ob.DueDate.Time.Format("02.01.2006")),
					tgbotapi.NewInlineKeyboardMarkup(
						tgbotapi.NewInlineKeyboardRow(oblButton("🏷 Изменить категорию", "editcategory")),
						tgbotapi.NewInlineKeyboardRow(oblButton("🗑 Удалить платёж", "askdelete")),
						tgbotapi.NewInlineKeyboardRow(oblButton("⬅️ Назад", "back"))),
					schedulePreviewPicture("Обязательство", ob.Title, oblPeriod(ob), ob.DueDate.Time.Format("02.01.2006"), "Неоплаченный платёж", ob.AmountCents, false, ob.CategoryID))
			}
		}

	case "category":
		cat, ok := scheduleCategoryFromAction(action, false)
		if !ok {
			return
		}
		removeObligationButtons(bot, s)
		s.messageID = 0
		s.categoryID = cat.id
		s.step = "title"
		s.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = s
		moneyReply(bot, s.chatID, "Шаг 2 из 5. Введите название платежа. Категория: "+cat.name, moneyKeyboard())
	case "period":
		if action != "once" && action != "monthly" {
			return
		}
		s.recurring = action == "monthly"
		s.step = "date"
		f.publish(bot, id, s, "Шаг 5 из 5. Выберите дату ближайшего платежа.", calendarKeyboardFor(incomeToday(s.location), "obl", true, incomeToday(s.location)))

	case "date":
		switch {
		case strings.HasPrefix(action, "month:"):
			month, err := time.Parse("2006-01", strings.TrimPrefix(action, "month:"))
			if err != nil || month.Before(incomeMonth(incomeToday(s.location))) {
				return
			}
			edit := tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID, calendarKeyboardFor(month, "obl", true, incomeToday(s.location)))
			if _, err := bot.Request(edit); err != nil {
				log.Println("Не удалось обновить календарь обязательства")
			}
			s.expiresAt = time.Now().Add(15 * time.Minute)
			f.sessions[id] = s
		case strings.HasPrefix(action, "date:"):
			date, err := time.Parse(time.DateOnly, strings.TrimPrefix(action, "date:"))
			if err != nil || date.Before(incomeToday(s.location)) {
				today := incomeToday(s.location)
				_, _ = bot.Request(tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID, calendarKeyboardFor(today, "obl", true, today)))
				return
			}
			s.dueDate = date
			s.anchorDay = 0
			if s.recurring {
				s.anchorDay = date.Day()
				lastDay := time.Date(date.Year(), date.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
				if date.Day() == lastDay && lastDay < 31 {
					s.step = "anchor"
					var buttons []tgbotapi.InlineKeyboardButton
					for day := lastDay; day <= 31; day++ {
						buttons = append(buttons, oblButton(strconv.Itoa(day), fmt.Sprintf("anchor:%d", day)))
					}
					f.publish(bot, id, s, "Вы выбрали последний день короткого месяца. На какое число обычно приходится платёж?",
						tgbotapi.NewInlineKeyboardMarkup(buttons, tgbotapi.NewInlineKeyboardRow(oblButton("❌ Отмена", "cancel"))))
					return
				}
			}
			f.createConfirmation(bot, id, s)
		}

	case "anchor":
		if !strings.HasPrefix(action, "anchor:") {
			return
		}
		day, err := strconv.Atoi(strings.TrimPrefix(action, "anchor:"))
		if err != nil || day < s.dueDate.Day() || day > 31 {
			return
		}
		s.anchorDay = day
		f.createConfirmation(bot, id, s)

	case "create":
		if action != "save" {
			return
		}
		if s.dueDate.Before(incomeToday(s.location)) {
			s.step = "date"
			today := incomeToday(s.location)
			f.publish(bot, id, s, "Дата уже прошла. Выберите новую дату.", calendarKeyboardFor(today, "obl", true, today))
			return
		}
		// Закрываем сессию до INSERT: повторный callback не создаст копию.
		f.clear(bot, id)
		s.messageID = 0
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := service.CreateCategorizedObligation(dbCtx, rdb, queries, s.userID, s.title, s.amount, s.dueDate, s.recurring, s.anchorDay, s.categoryID)
		cancel()
		if err != nil {
			log.Printf("CreateScheduledObligation: %v", err)
			moneyReply(bot, s.chatID, "Не удалось подтвердить создание. Проверьте список перед повторным добавлением.", mainKeyboard())
		} else {
			moneyReply(bot, s.chatID, "✅ Обязательство сохранено. Дневной лимит будет пересчитан.", mainKeyboard())
		}
		s.page = 0
		f.show(ctx, bot, queries, id, s)

	case "pay":
		if action != "payok" {
			return
		}
		// Одна и та же кнопка повторяет запрос с прежним UUID.
		s.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = s
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		result, err := service.PayObligation(dbCtx, pool, rdb, s.userID, s.selectedID, s.operationID)
		cancel()
		if err != nil {
			switch {
			case errors.Is(err, service.ErrTransactionInsufficientFunds):
				f.clear(bot, id)
				showObligationRefusal(ctx, bot, queries, s.userID, s.chatID, s.title, s.amount, s.dueDate)
			case errors.Is(err, service.ErrObligationNotFound), errors.Is(err, service.ErrTransactionAccountNotFound), errors.Is(err, service.ErrTransactionConflict):
				moneyReply(bot, s.chatID, "Не удалось записать оплату. Проверьте список и историю.", mainKeyboard())
				f.show(ctx, bot, queries, id, s)
			default:
				log.Printf("PayObligation: %v", err)
				moneyReply(bot, s.chatID, "Результат не подтверждён. Повторите ту же кнопку или проверьте историю.", mainKeyboard())
			}
			return
		}
		f.clear(bot, id)

		sendTransactionReceipt(
			bot,
			s.chatID,
			"Оплата\nзаписана",
			result.Title,
			result, s.location,
		)

	case "manageItem":
		if s.selectedID <= 0 {
			return
		}
		if action == "editcategory" {
			s.step = "editCategory"
			f.publish(bot, id, s, "Выберите новую категорию платежа.", scheduleCategoryKeyboard(false), scheduleCategoryPicture(false, true))
			return
		}
		if action != "askdelete" {
			return
		}
		s.step = "delete"
		f.publish(bot, id, s, fmt.Sprintf("Удалить неоплаченный платёж «%s» на %s? Баланс не изменится. Для ежемесячного платежа прекратится создание следующих повторений.", s.title, formatMoney(s.amount)),
			tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(oblButton("🗑 Удалить", "delok"), oblButton("⬅️ Назад", "back"))))
	case "editCategory":
		cat, ok := scheduleCategoryFromAction(action, false)
		if !ok {
			return
		}
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := service.UpdateScheduleCategory(dbCtx, queries, s.userID, s.selectedID, cat.id, false)
		cancel()
		if err != nil {
			moneyReply(bot, s.chatID, "Не удалось изменить категорию. Проверьте список.", mainKeyboard())
		} else {
			moneyReply(bot, s.chatID, "✅ Категория сохранена.", mainKeyboard())
		}
		s.selection = ""
		f.show(ctx, bot, queries, id, s)
	case "delete":
		if action != "delok" {
			return
		}
		f.clear(bot, id)
		s.messageID = 0
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := service.DeleteScheduledObligation(dbCtx, rdb, queries, s.userID, s.selectedID)
		cancel()
		if err != nil {
			if !errors.Is(err, service.ErrObligationNotFound) {
				log.Printf("DeleteScheduledObligation: %v", err)
			}
			moneyReply(bot, s.chatID, "Не удалось подтвердить удаление. Проверьте список.", mainKeyboard())
		} else {
			moneyReply(bot, s.chatID, "✅ Неоплаченный платёж удалён. Дневной лимит будет пересчитан.", mainKeyboard())
		}
		s.selection = ""
		f.show(ctx, bot, queries, id, s)
	}
}
