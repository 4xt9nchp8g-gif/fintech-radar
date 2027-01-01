package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const incomeSourcesPageSize = 5

type incomeSourcesSession struct {
	location       *time.Location
	userID, chatID int64
	messageID      int
	expiresAt      time.Time
	step           string
	page           int
	selectedID     int64
	editing        bool
	editField      string
	req            service.IncomeSourceRequest
	snapshot       storage.IncomeSource
	operationID    pgtype.UUID
}

type incomeSourcesFlow struct {
	sessions map[int64]incomeSourcesSession
}

func newIncomeSourcesFlow() *incomeSourcesFlow {
	return &incomeSourcesFlow{sessions: make(map[int64]incomeSourcesSession)}
}

func incButton(label, action string) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(label, "inc:"+action)
}

func incRow(buttons ...tgbotapi.InlineKeyboardButton) []tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardRow(buttons...)
}

func incKeyboard(rows ...[]tgbotapi.InlineKeyboardButton) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func incomeSourcePeriod(source storage.IncomeSource) string {
	switch source.Frequency {
	case "once":
		return "Разовый доход"
	case "weekly":
		weekdays := []string{"воскресенье", "понедельник", "вторник", "среду", "четверг", "пятницу", "субботу"}
		prefix := "Каждый "
		if source.NextIncomeDate.Time.Weekday() == time.Wednesday || source.NextIncomeDate.Time.Weekday() == time.Friday || source.NextIncomeDate.Time.Weekday() == time.Saturday {
			prefix = "Каждую "
		}
		if source.NextIncomeDate.Time.Weekday() == time.Sunday {
			prefix = "Каждое "
		}
		return prefix + weekdays[int(source.NextIncomeDate.Time.Weekday())]
	case "biweekly":
		return "Каждые 2 недели"
	case "monthly":
		return fmt.Sprintf("Ежемесячно, %d числа", source.AnchorDay.Int16)
	default:
		return "Неизвестная периодичность"
	}
}

func incRequestPeriod(req service.IncomeSourceRequest) string {
	return incomeSourcePeriod(storage.IncomeSource{
		Frequency:      req.Frequency,
		NextIncomeDate: pgtype.Date{Time: req.NextIncomeDate, Valid: true},
		AnchorDay:      pgtype.Int2{Int16: int16(req.AnchorDay), Valid: req.Frequency == "monthly"},
	})
}

func incRequest(source storage.IncomeSource) service.IncomeSourceRequest {
	return service.IncomeSourceRequest{UserID: source.UserID, Title: source.Title, CategoryID: source.CategoryID, AmountCents: source.AmountCents, NextIncomeDate: source.NextIncomeDate.Time, Frequency: source.Frequency, AnchorDay: int(source.AnchorDay.Int16)}
}

func incLabel(title string) string {
	runes := []rune(strings.Join(strings.Fields(title), " "))
	if len(runes) > 30 {
		return string(runes[:29]) + "…"
	}
	return string(runes)
}

func (f *incomeSourcesFlow) clear(bot *tgbotapi.BotAPI, id int64) {
	s, ok := f.sessions[id]
	if !ok {
		return
	}
	delete(f.sessions, id)
	if s.messageID != 0 {
		empty := tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}}
		_, _ = bot.Request(tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID, empty))
	}
}

// A session is bound to the exact message and chat, so old buttons are inert.
func (f *incomeSourcesFlow) publish(bot *tgbotapi.BotAPI, id int64, s incomeSourcesSession, text string, keyboard tgbotapi.InlineKeyboardMarkup, pngBytes []byte) {
	f.clear(bot, id)
	var sent tgbotapi.Message
	var err error
	if len(pngBytes) > 0 {
		photo := tgbotapi.NewPhoto(s.chatID, tgbotapi.FileBytes{Name: "income-sources.png", Bytes: pngBytes})
		photo.ReplyMarkup = keyboard
		// Captions stay below Telegram's limit; the full text is the fallback.
		switch s.step {
		case "receive":
			photo.Caption = "Выберите фактически полученный доход."
		case "manage":
			photo.Caption = "Выберите источник для управления."
		}
		sent, err = bot.Send(photo)
	}
	if len(pngBytes) == 0 || err != nil {
		msg := tgbotapi.NewMessage(s.chatID, text)
		msg.ReplyMarkup = keyboard
		sent, err = bot.Send(msg)
	}
	if err != nil {
		log.Println("Не удалось открыть раздел доходов")
		moneyReply(bot, s.chatID, "Не удалось открыть раздел. Попробуйте ещё раз.", mainKeyboard())
		return
	}
	s.messageID = sent.MessageID
	s.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[id] = s
}

func (f *incomeSourcesFlow) start(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, message *tgbotapi.Message) {
	id := message.From.ID
	f.clear(bot, id)
	for key, s := range f.sessions {
		if time.Now().After(s.expiresAt) {
			delete(f.sessions, key)
		}
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	userID, err := q.GetUserIDByTelegramID(dbCtx, id)
	cancel()
	if err != nil {
		moneyReply(bot, message.Chat.ID, userLookupError(err), mainKeyboard())
		return
	}
	f.show(ctx, bot, q, id, incomeSourcesSession{userID: userID, chatID: message.Chat.ID, step: "home"})
}

func (f *incomeSourcesFlow) show(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, id int64, s incomeSourcesSession) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	loc, err := service.UserLocation(dbCtx, q, s.userID)
	if err != nil {
		f.clear(bot, id)
		sendMenuRecovery(bot, s.chatID, "Не удалось получить часовой пояс.")
		cancel()
		return
	}
	s.location = loc
	items, err := q.ListIncomeSources(dbCtx, s.userID)
	defer cancel()
	if err != nil {
		log.Printf("ListIncomeSources: %v", err)
		f.clear(bot, id)
		moneyReply(bot, s.chatID, "Не удалось получить источники дохода.", mainKeyboard())
		return
	}
	pages := max(1, (len(items)+incomeSourcesPageSize-1)/incomeSourcesPageSize)
	s.page = max(0, min(s.page, pages-1))
	summary := financeListSummary{
		today: incomeToday(s.location),
		label: "Ближайшие поступления",
		value: "Не рассчитано",
	}

	if income, err := service.GetNextIncome(
		dbCtx, q, s.userID, incomeToday(s.location),
	); err == nil {

		summary.value = formatMoney(income.AmountCents)
		summary.label += " · " +
			income.Date.Format("02.01.2006")

	} else if errors.Is(err, service.ErrIncomeDue) {
		summary.label = "Подтвердите ожидаемые поступления"
		summary.value = ""
	} else if errors.Is(err, service.ErrIncomeNotConfigured) {
		summary.label = "Нет запланированных поступлений"
		summary.value = ""
	}

	first := s.page * incomeSourcesPageSize
	items = items[first:min(first+incomeSourcesPageSize, len(items))]
	var text strings.Builder
	text.WriteString("💵 Мои источники дохода\n\n")
	if len(items) == 0 {
		text.WriteString("Нет активных источников дохода.\n")
	}
	var rows [][]tgbotapi.InlineKeyboardButton
	for n, source := range items {
		fmt.Fprintf(&text, "%s — %s\n%s\nСледующая дата: %s", source.Title, formatMoney(source.AmountCents), incomeSourcePeriod(source), source.NextIncomeDate.Time.Format("02.01.2006"))
		if !source.NextIncomeDate.Time.After(incomeToday(s.location)) {
			text.WriteString(" · Требует подтверждения")
		}
		text.WriteString("\n\n")
		if s.step == "receive" || s.step == "manage" {
			cat := categoryForStored(source.CategoryID, source.Title)
			rows = append(rows, incRow(incButton(fmt.Sprintf("%s %d. %s · %s", cat.emoji, n+1, historyLabel(source.Title, 25), formatMoney(source.AmountCents)), fmt.Sprintf("select:%d", source.ID))))
		}
	}
	if pages > 1 {
		var nav []tgbotapi.InlineKeyboardButton
		if s.page > 0 {
			nav = append(nav, incButton("‹", fmt.Sprintf("page:%d", s.page-1)))
		}
		nav = append(nav, incButton(fmt.Sprintf("%d / %d", s.page+1, pages), "noop"))
		if s.page+1 < pages {
			nav = append(nav, incButton("›", fmt.Sprintf("page:%d", s.page+1)))
		}
		rows = append(rows, nav)
	}
	var picture []byte
	if s.step == "home" {
		if len(items) > 0 {
			rows = append(rows, incRow(incButton("✅ Получить доход", "receive")))
			rows = append(rows, incRow(incButton("⚙️ Управление источниками", "manage")))
		}
		rows = append(rows, incRow(incButton("➕ Добавить источник дохода", "add")))
		rows = append(rows, incRow(incButton("⬅️ Главное меню", "exit")))

	} else {
		if s.step == "receive" {
			text.WriteString("Выберите полученный доход. Подтверждайте только фактически поступившие деньги.")
		}
		if s.step == "manage" {
			text.WriteString("Выберите источник для редактирования или отключения.")
		}
		rows = append(rows, incRow(incButton("⬅️ Назад", "home")))
	}
	s.selectedID = 0
	s.editing = false
	s.editField = ""
	s.req = service.IncomeSourceRequest{}
	s.snapshot = storage.IncomeSource{}
	s.operationID = pgtype.UUID{}
	fmt.Fprintf(
		&text, "\n%s: %s\n",
		summary.label, summary.value,
	)

	picture, err = renderIncomeSourcesCard(
		items, s.page, pages, summary,
	)

	if err != nil {
		log.Printf("renderIncomeSourcesCard: %v", err)
		picture = nil
	}

	f.publish(bot, id, s, strings.TrimSpace(text.String()), incKeyboard(rows...), picture)
}

func (f *incomeSourcesFlow) input(bot *tgbotapi.BotAPI, id int64, s incomeSourcesSession, step, text string) {
	f.clear(bot, id)
	s.messageID = 0
	s.step = step
	s.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[id] = s
	moneyReply(bot, s.chatID, text, moneyKeyboard())
}

func (f *incomeSourcesFlow) period(bot *tgbotapi.BotAPI, id int64, s incomeSourcesSession) {
	s.step = "period"
	text := "Шаг 4 из 5. Как часто вы получаете этот доход?"
	if s.editing {
		text = "Выберите периодичность дохода."
	}
	f.publish(bot, id, s, text, incKeyboard(
		incRow(incButton("Разово", "freq:once"), incButton("Каждую неделю", "freq:weekly")),
		incRow(incButton("Каждые 2 недели", "freq:biweekly"), incButton("Каждый месяц", "freq:monthly")),
		incRow(incButton("❌ Отмена", "home"))), nil)
}

func (f *incomeSourcesFlow) calendar(bot *tgbotapi.BotAPI, id int64, s incomeSourcesSession) {
	s.step = "date"
	month := incomeToday(s.location)
	if s.editing && !s.req.NextIncomeDate.Before(month) {
		month = s.req.NextIncomeDate
	}
	text := "Шаг 5 из 5. Выберите дату ближайшего поступления."
	if s.editing {
		text = "Выберите новую дату ближайшего поступления."
	}
	f.publish(bot, id, s, text, calendarKeyboardFor(month, "inc", true, incomeToday(s.location)), nil)
}

func (f *incomeSourcesFlow) confirmSave(bot *tgbotapi.BotAPI, id int64, s incomeSourcesSession) {
	s.step = "save"
	verb := "Добавить источник дохода?"
	if s.editing {
		verb = "Сохранить изменения?"
	}
	text := fmt.Sprintf("%s\n\n%s\nСумма: %s\nДата: %s\n%s\n\nБаланс изменится только после подтверждения получения.", verb, s.req.Title, formatMoney(s.req.AmountCents), s.req.NextIncomeDate.Format("02.01.2006"), incRequestPeriod(s.req))
	f.publish(bot, id, s, text, incKeyboard(incRow(incButton("✅ Сохранить", "save"), incButton("❌ Отмена", "home"))),
		schedulePreviewPicture(verb, s.req.Title, incRequestPeriod(s.req), s.req.NextIncomeDate.Format("02.01.2006"), "Баланс изменится только после получения.", s.req.AmountCents, true, s.req.CategoryID))
}

func (f *incomeSourcesFlow) handleMessage(bot *tgbotapi.BotAPI, message *tgbotapi.Message, command string) bool {
	id, chatID := message.From.ID, message.Chat.ID
	s, ok := f.sessions[id]
	if !ok || s.chatID != chatID {
		return false
	}
	if command == "cancel" {
		f.clear(bot, id)
		moneyReply(bot, chatID, "Действие отменено. При необходимости проверьте историю.", mainKeyboard())
		return true
	}
	if command != "" {
		f.clear(bot, id)
		return false
	}
	if time.Now().After(s.expiresAt) {
		f.clear(bot, id)
		moneyReply(bot, chatID, "Диалог устарел. Откройте раздел заново.", mainKeyboard())
		return true
	}
	value := strings.TrimSpace(message.Text)
	switch s.step {
	case "title":
		if value == "" || utf8.RuneCountInString(value) > 60 || strings.ContainsAny(value, "\r\n") {
			moneyReply(bot, chatID, "Введите название одной строкой, до 60 символов.", moneyKeyboard())
			return true
		}
		s.req.Title = value
		if s.editing && s.editField == "title" {
			f.confirmSave(bot, id, s)
			return true
		}
		f.input(bot, id, s, "amount", "Шаг 3 из 5. Введите сумму дохода в рублях. Например: 50000.")
	case "amount":
		amount, err := parseMoneyCents(value)
		if err != nil {
			moneyReply(bot, chatID, "Укажите положительную сумму в рублях, до двух знаков после запятой.", moneyKeyboard())
			return true
		}
		s.req.AmountCents = amount
		if s.editing && s.editField == "amount" {
			f.confirmSave(bot, id, s)
			return true
		}
		f.period(bot, id, s)
	default:
		moneyReply(bot, chatID, "Выберите действие кнопкой под предыдущим сообщением.", nil)
	}
	return true
}

func (f *incomeSourcesFlow) confirmReceive(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	q *storage.Queries,
	id int64,
	s incomeSourcesSession,
	source storage.IncomeSource,
) {
	s.step = "confirmReceive"
	s.selectedID = source.ID
	s.snapshot = source
	s.req = incRequest(source)
	next := "Разовый доход: источник будет отключён."
	if source.Frequency != "once" {
		date, err := domain.NextRecurringIncomeDate(source.NextIncomeDate.Time, source.Frequency, int(source.AnchorDay.Int16))
		if err != nil {
			moneyReply(bot, s.chatID, "Неверная периодичность. Проверьте настройки источника.", mainKeyboard())
			return
		}
		next = "Следующий доход: " + date.Format("02.01.2006")
	}
	text := fmt.Sprintf("Подтвердите получение дохода\n\n%s\n+%s\nДата поступления: %s\n%s\n\nПосле подтверждения сумма будет добавлена к вашему текущему балансу.", source.Title, formatMoney(source.AmountCents), source.NextIncomeDate.Time.Format("02.01.2006"), next)
	preview := loadBalancePreview(ctx, q, s.userID, 0, "income", source.AmountCents)
	text += preview.text()
	picture := operationConfirmationPicture(operationConfirmationData{
		Heading: "Подтвердить доход?", Name: source.Title, CategoryID: source.CategoryID,
		Kind: "income", Amount: source.AmountCents, Preview: preview,
		Details: []string{"Дата поступления: " + source.NextIncomeDate.Time.Format("02.01.2006"), next},
	})

	f.publish(bot, id, s, text, incKeyboard(incRow(incButton("✅ Деньги получены", "receiveok")), incRow(incButton("⬅️ Назад", "receive"))), picture)
}

func (f *incomeSourcesFlow) handleCallback(ctx context.Context, bot *tgbotapi.BotAPI, pool *pgxpool.Pool, rdb *redis.Client, q *storage.Queries, query *tgbotapi.CallbackQuery) {
	if query.From == nil || query.Message == nil || query.Message.Chat == nil || query.Message.Chat.Type != "private" {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Недоступно."))
		return
	}
	id := query.From.ID
	s, ok := f.sessions[id]
	if !ok || s.chatID != query.Message.Chat.ID || s.messageID != query.Message.MessageID || time.Now().After(s.expiresAt) {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Меню устарело."))
		if privateNavQuery(query) {
			sendMenuRecovery(bot, id, "Этот раздел уже неактуален. Вернитесь в главное меню.")
		}
		return
	}
	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
	action := strings.TrimPrefix(query.Data, "inc:")
	if s.step == "date" || s.step == "period" {
		db, cancel := context.WithTimeout(ctx, 5*time.Second)
		loc, err := service.UserLocation(db, q, s.userID)
		cancel()
		if err != nil {
			sendMenuRecovery(bot, s.chatID, "Не удалось получить часовой пояс.")
			return
		}
		if s.location != nil && loc.String() != s.location.String() && s.step == "date" {
			s.location = loc
			today := incomeToday(loc)
			f.publish(bot, id, s, "Часовой пояс изменился. Выберите дату заново.", calendarKeyboardFor(today, "inc", true, today), nil)
			return
		}
		s.location = loc
	}
	switch action {
	case "noop":
		return
	case "exit":
		f.clear(bot, id)
		sendPremiumMenu(bot, s.chatID, "main")
		return
	case "home", "cancel", "receive", "manage":
		s.page = 0
		previousStep := s.step
		s.step = action
		if action == "cancel" {
			s.step = "home"
		}
		if action == "cancel" || (action == "home" && (previousStep == "period" || previousStep == "date" || previousStep == "anchor" || previousStep == "save")) {
			moneyReply(bot, s.chatID, "Изменения не сохранены.", mainKeyboard())
		}
		f.show(ctx, bot, q, id, s)
		return
	}

	switch s.step {
	case "home", "receive", "manage":
		if action == "add" && s.step == "home" {
			s.req = service.IncomeSourceRequest{UserID: s.userID}
			s.editing = false
			s.step = "category"
			f.publish(bot, id, s, "Шаг 1 из 5. Выберите категорию дохода.", scheduleCategoryKeyboard(true), scheduleCategoryPicture(true, false))
			return
		}
		if strings.HasPrefix(action, "page:") {
			page, err := strconv.Atoi(strings.TrimPrefix(action, "page:"))
			if err != nil || page < 0 {
				return
			}
			s.page = page
			f.show(ctx, bot, q, id, s)
			return
		}
		if s.step == "home" {
			switch {
			case strings.HasPrefix(action, "receive:"):
				s.step = "receive"
				action = "select:" +
					strings.TrimPrefix(action, "receive:")

			case strings.HasPrefix(action, "manage:"):
				s.step = "manage"
				action = "select:" +
					strings.TrimPrefix(action, "manage:")
			}
		}

		if !strings.HasPrefix(action, "select:") || s.step == "home" {
			return
		}
		sourceID, err := strconv.ParseInt(strings.TrimPrefix(action, "select:"), 10, 64)
		if err != nil || sourceID <= 0 {
			return
		}
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		source, err := q.GetIncomeSourceByID(dbCtx, storage.GetIncomeSourceByIDParams{ID: sourceID, UserID: s.userID})
		cancel()
		if err != nil || !source.IsActive {
			moneyReply(bot, s.chatID, "Источник недоступен. Обновите список.", mainKeyboard())
			f.show(ctx, bot, q, id, s)
			return
		}
		s.selectedID = source.ID
		s.snapshot = source
		s.req = incRequest(source)
		if s.step == "receive" {
			uuid, err := newMoneyUUID()
			if err != nil {
				moneyReply(bot, s.chatID, "Не удалось начать подтверждение. Попробуйте снова.", mainKeyboard())
				return
			}
			s.operationID = uuid
			f.confirmReceive(ctx, bot, q, id, s, source)
		} else {
			s.step = "editmenu"
			f.publish(bot, id, s, fmt.Sprintf("%s\n%s\n%s\nБлижайшая дата: %s", source.Title, formatMoney(source.AmountCents), incomeSourcePeriod(source), source.NextIncomeDate.Time.Format("02.01.2006")), incKeyboard(
				incRow(incButton("✏️ Редактировать", "edit")),
				incRow(incButton("🗑 Отключить", "deactivate")),
				incRow(incButton("⬅️ Назад", "manage"))), schedulePreviewPicture("Источник дохода", source.Title, incomeSourcePeriod(source), source.NextIncomeDate.Time.Format("02.01.2006"), "Запланированное поступление", source.AmountCents, true, source.CategoryID))
		}
	case "editmenu":
		switch action {
		case "edit":
			s.editing = true
			s.step = "editfields"
			f.publish(bot, id, s, "Что изменить в источнике «"+s.req.Title+"»?", incKeyboard(
				incRow(incButton("Название", "edit:title"), incButton("Сумму", "edit:amount")),
				incRow(incButton("Дату", "edit:date"), incButton("Периодичность", "edit:frequency")),
				incRow(incButton("Категорию", "edit:category")),
				incRow(incButton("⬅️ Назад", "manage"))), nil)
		case "deactivate":
			s.step = "deactivate"
			f.publish(bot, id, s, "Отключить источник «"+s.req.Title+"»?\n\nБудущие поступления перестанут учитываться. Баланс и история не изменятся.", incKeyboard(incRow(incButton("🗑 Отключить", "deactivateok"), incButton("❌ Отмена", "manage"))), nil)
		}
	case "editfields":
		if !strings.HasPrefix(action, "edit:") {
			return
		}
		s.editField = strings.TrimPrefix(action, "edit:")
		switch s.editField {
		case "category":
			s.step = "category"
			f.publish(bot, id, s, "Выберите новую категорию.", scheduleCategoryKeyboard(true), scheduleCategoryPicture(true, true))
		case "title":
			f.input(bot, id, s, "title", "Введите новое название. Сейчас: "+s.req.Title)
		case "amount":
			f.input(bot, id, s, "amount", "Введите новую сумму в рублях. Сейчас: "+formatMoney(s.req.AmountCents))
		case "date":
			f.calendar(bot, id, s)
		case "frequency":
			f.period(bot, id, s)
		}
	case "category":
		cat, ok := scheduleCategoryFromAction(action, true)
		if !ok {
			return
		}
		s.req.CategoryID = cat.id
		if s.editing {
			dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := service.UpdateScheduleCategory(dbCtx, q, s.userID, s.selectedID, cat.id, true)
			cancel()
			if err != nil {
				moneyReply(bot, s.chatID, "Не удалось изменить категорию. Проверьте список.", mainKeyboard())
			} else {
				moneyReply(bot, s.chatID, "✅ Категория сохранена.", mainKeyboard())
			}
			s.step = "home"
			f.show(ctx, bot, q, id, s)
		} else {
			f.input(bot, id, s, "title", "Шаг 2 из 5. Введите название источника. Категория: "+scheduleCategoryLabel(cat, true))
		}
	case "period":
		if !strings.HasPrefix(action, "freq:") {
			return
		}
		frequency := strings.TrimPrefix(action, "freq:")
		switch frequency {
		case "once", "weekly", "biweekly", "monthly":
		default:
			return
		}
		s.req.Frequency = frequency
		s.req.AnchorDay = 0
		f.calendar(bot, id, s)
	case "date":
		switch {
		case strings.HasPrefix(action, "month:"):
			month, err := time.Parse("2006-01", strings.TrimPrefix(action, "month:"))
			if err != nil || month.Before(incomeMonth(incomeToday(s.location))) {
				return
			}
			if _, err := bot.Request(tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID, calendarKeyboardFor(month, "inc", true, incomeToday(s.location)))); err != nil {
				log.Println("Ошибка обновления календаря дохода")
			}
			s.expiresAt = time.Now().Add(15 * time.Minute)
			f.sessions[id] = s
		case strings.HasPrefix(action, "date:"):
			date, err := time.Parse(time.DateOnly, strings.TrimPrefix(action, "date:"))
			if err != nil || date.Before(incomeToday(s.location)) {
				today := incomeToday(s.location)
				_, _ = bot.Request(tgbotapi.NewEditMessageReplyMarkup(s.chatID, s.messageID, calendarKeyboardFor(today, "inc", true, today)))
				return
			}
			s.req.NextIncomeDate = date
			s.req.AnchorDay = 0
			if s.req.Frequency == "monthly" {
				s.req.AnchorDay = date.Day()
				lastDay := time.Date(date.Year(), date.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
				if date.Day() == lastDay && lastDay < 31 {
					s.step = "anchor"
					var buttons []tgbotapi.InlineKeyboardButton
					for day := lastDay; day <= 31; day++ {
						buttons = append(buttons, incButton(strconv.Itoa(day), fmt.Sprintf("anchor:%d", day)))
					}
					f.publish(bot, id, s, "Выбран последний день короткого месяца. На какое число обычно приходится доход?", incKeyboard(buttons, incRow(incButton("❌ Отмена", "home"))), nil)
					return
				}
			}
			f.confirmSave(bot, id, s)
		}
	case "anchor":
		if !strings.HasPrefix(action, "anchor:") {
			return
		}
		day, err := strconv.Atoi(strings.TrimPrefix(action, "anchor:"))
		if err != nil || day < s.req.NextIncomeDate.Day() || day > 31 {
			return
		}
		s.req.AnchorDay = day
		f.confirmSave(bot, id, s)
	case "save":
		if action != "save" {
			return
		}
		f.clear(bot, id)
		s.messageID = 0
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		if s.editing {
			err = service.UpdateIncomeSource(dbCtx, rdb, q, s.selectedID, s.req)
		} else {
			_, err = service.CreateIncomeSource(dbCtx, rdb, q, s.req)
		}
		cancel()
		if err != nil {
			log.Printf("save income source: %v", err)
			moneyReply(bot, s.chatID, "Не удалось сохранить. Если дата уже прошла, сначала обновите дату. Проверьте список перед повтором.", mainKeyboard())
		} else {
			moneyReply(bot, s.chatID, "✅ Источник дохода сохранён. Лимит будет пересчитан.", mainKeyboard())
		}
		s.step = "home"
		s.page = 0
		f.show(ctx, bot, q, id, s)
	case "deactivate":
		if action != "deactivateok" {
			return
		}
		f.clear(bot, id)
		s.messageID = 0
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := service.DeactivateIncomeSource(dbCtx, rdb, q, s.userID, s.selectedID)
		cancel()
		if err != nil {
			log.Printf("DeactivateIncomeSource: %v", err)
			moneyReply(bot, s.chatID, "Не удалось подтвердить отключение. Проверьте список.", mainKeyboard())
		} else {
			moneyReply(bot, s.chatID, "✅ Источник отключён. История сохранена.", mainKeyboard())
		}
		s.step = "home"
		s.page = 0
		f.show(ctx, bot, q, id, s)
	case "confirmReceive":
		if action != "receiveok" {
			return
		}
		s.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[id] = s
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		// The receipt service checks the displayed snapshot under FOR UPDATE.
		result, err := service.ReceiveIncomeChecked(dbCtx, pool, rdb, s.userID, s.selectedID, s.req.NextIncomeDate, s.operationID, s.snapshot)
		cancel()
		if err != nil {
			if errors.Is(err, service.ErrIncomeSourceStale) || errors.Is(err, service.ErrIncomeSourceNotFound) || errors.Is(err, service.ErrTransactionConflict) || errors.Is(err, service.ErrTransactionAccountNotFound) {
				moneyReply(bot, s.chatID, "Не удалось подтвердить доход. Проверьте источник и историю.", mainKeyboard())
				s.step = "home"
				f.show(ctx, bot, q, id, s)
			} else {
				log.Printf("ReceiveIncome: %v", err)
				moneyReply(bot, s.chatID, "Результат не подтверждён. Повторите ту же кнопку или проверьте историю.", mainKeyboard())
			}
			return
		}
		f.clear(bot, id)

		sendTransactionReceipt(
			bot,
			s.chatID,
			"Доход\nполучен",
			result.Title,
			result, s.location,
		)
	}
}
