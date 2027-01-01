package telegram

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"log"
	"strconv"
	"strings"
	"time"

	"fintech-radar/internal/notification"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func reminderHeading(r notification.Reminder, now time.Time) string {
	day := now.In(r.Location()).Format(time.DateOnly)
	scheduled := r.Date.Format(time.DateOnly)
	if r.Kind == "income" {
		if scheduled > day {
			return "Завтра ожидается доход"
		}
		if scheduled < day {
			return "Ожидается подтверждение дохода"
		}
		return "День дохода"
	}
	if scheduled > day {
		return "Завтра платёж"
	}
	if scheduled < day {
		return "Ожидается оплата"
	}
	return "День платежа"
}

func reminderQuestion(r notification.Reminder) string {
	if r.Kind == "income" {
		return "Деньги уже поступили?"
	}
	return "Платёж уже прошёл?"
}

func reminderPicture(r notification.Reminder, now time.Time) ([]byte, error) {
	if err := loadOperationBackgrounds(); err != nil {
		return nil, err
	}
	c, err := newOperationCanvas(operationBackgrounds.confirmation)
	if err != nil {
		return nil, err
	}
	ink, _ := operationInks(r.Kind)
	// The confirmation artwork has a baked-in arrow. Blend the empty panel
	// around it before drawing the reminder text (no asset replacement).
	b := c.image.Bounds()
	x0, x1 := b.Min.X+b.Dx()*600/1440, b.Min.X+b.Dx()*840/1440
	y0, y1 := b.Min.Y+b.Dy()*790/1080, b.Min.Y+b.Dy()*920/1080
	for y := y0; y < y1; y++ {
		l, r := c.image.RGBAAt(x0, y), c.image.RGBAAt(x1, y)
		for x := x0 + 1; x < x1; x++ {
			k, n := x-x0, x1-x0
			blend := func(a, b uint8) uint8 { return uint8((int(a)*(n-k) + int(b)*k) / n) }
			c.image.SetRGBA(x, y, color.RGBA{R: blend(l.R, r.R), G: blend(l.G, r.G), B: blend(l.B, r.B), A: blend(l.A, r.A)})
		}
	}
	c.line(c.normal, "FINTECH RADAR", 150, 178, 52, 850, operationGold, false)
	c.line(c.italic, reminderHeading(r, now), 125, 310, 78, 1200, operationCream, false)
	x, w := 125, 850
	if loadPremiumListAssets() == nil {
		drawCategoryAvatar(c.image, categoryForStored(r.CategoryID, r.Title), 120, 350, 85)
		x, w = 222, 753
	}
	c.line(c.normal, historyLabel(r.Title, 60), x, 433, 58, w, operationCream, false)
	c.line(c.serif, historyAmount(r.Kind, r.Amount), 120, 558, 110, 850, ink, false)
	c.line(c.normal, "Плановая дата: "+r.Date.Format("02.01.2006"), 125, 625, 36, 850, operationCream, false)
	c.line(c.italic, reminderQuestion(r), 120, 805, 58, 1200, operationCream, false)
	c.line(c.normal, "Баланс изменится только после подтверждения.", 120, 902, 40, 1200, operationMuted, false)
	return c.png()
}

func pushButton(label, action string, r notification.Reminder) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(label, fmt.Sprintf("push:%s:%d:%s", action, r.ID, r.Token))
}

func sendScheduleReminder(ctx context.Context, bot *tgbotapi.BotAPI, r notification.Reminder) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	label := "✅ Оплачено"
	if r.Kind == "income" {
		label = "✅ Получил доход"
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(pushButton(label, "open", r)),
		tgbotapi.NewInlineKeyboardRow(pushButton("✏️ Другая сумма", "amount", r)),
		tgbotapi.NewInlineKeyboardRow(pushButton("🕒 Через час", "hour", r), pushButton("Завтра", "day", r)),
	)
	now := time.Now()
	text := fmt.Sprintf("%s\n%s: %s\nПлановая дата: %s\n%s", reminderHeading(r, now), historyLabel(r.Title, 60), historyAmount(r.Kind, r.Amount), r.Date.Format("02.01.2006"), reminderQuestion(r))
	picture, err := reminderPicture(r, now)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		msg := tgbotapi.NewPhoto(r.ChatID, tgbotapi.FileBytes{Name: "reminder.png", Bytes: picture})
		msg.Caption = reminderHeading(r, now) + ": " + historyAmount(r.Kind, r.Amount)
		msg.ReplyMarkup = keyboard
		// Do not fall back on ambiguous network errors: Telegram may have accepted the photo.
		_, err = bot.Send(msg)
		return err
	}
	msg := tgbotapi.NewMessage(r.ChatID, text)
	msg.ReplyMarkup = keyboard
	_, err = bot.Send(msg)
	return err
}

type notificationSession struct {
	r           notification.Reminder
	messageID   int
	expires     time.Time
	step        string
	actual      int64
	operationID pgtype.UUID
	income      storage.IncomeSource
	expense     storage.Obligation
}
type notificationFlow struct {
	store    notification.Store
	sessions map[int64]notificationSession
}

func newNotificationFlow(pool *pgxpool.Pool) *notificationFlow {
	return &notificationFlow{store: notification.Store{Pool: pool}, sessions: make(map[int64]notificationSession)}
}
func pushText(bot *tgbotapi.BotAPI, chatID int64, text string) {
	_, _ = bot.Send(tgbotapi.NewMessage(chatID, text))
}
func (f *notificationFlow) clear(bot *tgbotapi.BotAPI, id int64) {
	if s, ok := f.sessions[id]; ok {
		delete(f.sessions, id)
		if s.messageID != 0 {
			removePremiumNavButtons(bot, id, s.messageID)
		}
	}
}

func (f *notificationFlow) settings(ctx context.Context, bot *tgbotapi.BotAPI, id int64) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	enabled, err := f.store.Enabled(dbCtx, id)
	if err != nil {
		pushText(bot, id, "Не удалось открыть настройки. Попробуйте /start.")
		return
	}
	status, label, action := "Включены", "🔕 Отключить", "off"
	if !enabled {
		status, label, action = "Выключены", "🔔 Включить", "on"
	}
	name, err := f.store.Timezone(dbCtx, id)
	if err != nil {
		sendMenuRecovery(bot, id, "Не удалось получить часовой пояс.")
		return
	}
	msg := tgbotapi.NewMessage(id, "🔔 Уведомления: "+status+"\n\nНапоминания о доходах и обязательствах — в 09:00 ("+name+"), начиная за один день. Если не ответить, повторим на следующий день.")
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(label, "push:settings:"+action)),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🌍 Часовой пояс", "tz:open")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Настройки и помощь", "push:settings:back")),
	)
	_, _ = bot.Send(msg)
}

func parsePush(data string) (action string, id int64, token string, ok bool) {
	p := strings.Split(data, ":")
	if len(p) != 4 || p[0] != "push" || len(p[3]) != 16 {
		return
	}
	switch p[1] {
	case "open", "amount", "hour", "day":
	default:
		return
	}
	n, err := strconv.ParseInt(p[2], 10, 64)
	if err != nil || n <= 0 {
		return
	}
	for _, c := range p[3] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return
		}
	}
	return p[1], n, p[3], true
}

func (f *notificationFlow) startConfirmation(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, id int64, s notificationSession) {
	// Re-read the exact occurrence before building the confirmation.
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := f.store.Current(dbCtx, s.r.ID, id, s.r.Token)
	if err != nil {
		f.clear(bot, id)
		sendMenuRecovery(bot, id, "Напоминание устарело. Проверьте раздел доходов или обязательств.")
		return
	}
	if r.Kind == "income" {
		s.income, err = q.GetIncomeSourceByID(dbCtx, storage.GetIncomeSourceByIDParams{ID: r.ObjectID, UserID: r.UserID})
		if err == nil && (!s.income.IsActive || s.income.NextIncomeDate.Time.Format(time.DateOnly) != r.Date.Format(time.DateOnly) || s.income.AmountCents != r.Amount || s.income.Title != r.Title || s.income.CategoryID != r.CategoryID) {
			err = pgx.ErrNoRows
		}
	} else {
		s.expense, err = q.GetObligationByID(dbCtx, storage.GetObligationByIDParams{ID: r.ObjectID, UserID: r.UserID})
		if err == nil && (s.expense.PaidAt.Valid || s.expense.DueDate.Time.Format(time.DateOnly) != r.Date.Format(time.DateOnly) || s.expense.AmountCents != r.Amount || s.expense.Title != r.Title || s.expense.CategoryID != r.CategoryID) {
			err = pgx.ErrNoRows
		}
	}
	if err != nil {
		f.clear(bot, id)
		sendMenuRecovery(bot, id, "Операция недоступна или уже выполнена.")
		return
	}
	s.operationID, err = newMoneyUUID()
	if err != nil {
		f.clear(bot, id)
		pushText(bot, id, "Не удалось начать подтверждение.")
		return
	}
	preview := loadBalancePreview(ctx, q, r.UserID, 0, r.Kind, s.actual)
	if r.Kind != "income" && preview.Insufficient {
		f.clear(bot, id)
		showObligationShortfall(bot, id, obligationShortfallData{
			Title: r.Title, Amount: s.actual, Balance: preview.Before, Date: r.Date,
		})
		return
	}
	heading := "Записать оплату?"
	if r.Kind == "income" {
		heading = "Подтвердить доход?"
	}
	picture := operationConfirmationPicture(operationConfirmationData{
		Heading: heading, Name: r.Title, CategoryID: r.CategoryID, Kind: r.Kind, Amount: s.actual, Preview: preview,
		Details: []string{"Плановая дата: " + r.Date.Format("02.01.2006")},
	})
	keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("✅ Подтвердить", "push:confirm"),
		tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "push:cancel"),
	))
	text := fmt.Sprintf("%s\n%s\n%s%s\n\nИзменится только фактическая сумма этой операции.", heading, r.Title, historyAmount(r.Kind, s.actual), preview.text())
	f.clear(bot, id)
	var sent tgbotapi.Message
	if len(picture) > 0 {
		photo := tgbotapi.NewPhoto(id, tgbotapi.FileBytes{Name: "reminder-confirmation.png", Bytes: picture})
		photo.Caption = "Подтвердите фактическую операцию."
		photo.ReplyMarkup = keyboard
		sent, err = bot.Send(photo)
	} else {
		msg := tgbotapi.NewMessage(id, text)
		msg.ReplyMarkup = keyboard
		sent, err = bot.Send(msg)
	}
	if err != nil {
		pushText(bot, id, "Не удалось открыть подтверждение. Повторите из уведомления.")
		return
	}
	s.step = "confirm"
	s.messageID = sent.MessageID
	s.expires = time.Now().Add(15 * time.Minute)
	f.sessions[id] = s
}

func (f *notificationFlow) handleMessage(ctx context.Context, bot *tgbotapi.BotAPI, q *storage.Queries, m *tgbotapi.Message, command string) bool {
	id := m.From.ID
	s, ok := f.sessions[id]
	if !ok {
		return false
	}
	if command != "" {
		f.clear(bot, id)
		return false
	}
	if time.Now().After(s.expires) {
		f.clear(bot, id)
		return false
	}
	if s.step != "amount" {
		return false
	}
	amount, err := parseMoneyCents(strings.TrimSpace(m.Text))
	if err != nil || amount <= 0 {
		pushText(bot, id, "Введите положительную сумму в рублях. Например: 1500 или 1500,50. /cancel — отмена.")
		return true
	}
	s.actual = amount
	f.startConfirmation(ctx, bot, q, id, s)
	return true
}

func (f *notificationFlow) handleCallback(ctx context.Context, bot *tgbotapi.BotAPI, pool *pgxpool.Pool, rdb *redis.Client, q *storage.Queries, query *tgbotapi.CallbackQuery, closeDialogs func(int64), alreadyOpen func(int64, notification.Reminder) bool) {
	if query.From == nil || query.Message == nil || query.Message.Chat == nil || query.Message.Chat.Type != "private" || query.Message.Chat.ID != query.From.ID {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Недоступно."))
		return
	}
	id := query.From.ID
	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
	if strings.HasPrefix(query.Data, "push:settings:") {
		action := strings.TrimPrefix(query.Data, "push:settings:")
		if action == "back" {
			removePremiumNavButtons(bot, id, query.Message.MessageID)
			sendPremiumMenu(bot, id, "settings", true)
			return
		}
		if action != "on" && action != "off" {
			return
		}
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := f.store.SetEnabled(dbCtx, id, action == "on")
		cancel()
		if err != nil {
			pushText(bot, id, "Не удалось сохранить настройку.")
			return
		}
		removePremiumNavButtons(bot, id, query.Message.MessageID)
		f.settings(ctx, bot, id)
		return
	}
	if query.Data == "push:confirm" || query.Data == "push:cancel" {
		s, ok := f.sessions[id]
		if !ok || s.step != "confirm" || s.messageID != query.Message.MessageID || time.Now().After(s.expires) {
			sendMenuRecovery(bot, id, "Подтверждение устарело. Откройте уведомление заново или вернитесь в меню.")
			return
		}
		if query.Data == "push:cancel" {
			f.clear(bot, id)
			sendMenuRecovery(bot, id, "Операция не записана.")
			return
		}
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		r, err := f.store.Current(dbCtx, s.r.ID, id, s.r.Token)
		if err != nil {
			f.clear(bot, id)
			sendMenuRecovery(bot, id, "Операция уже выполнена, изменена или уведомление устарело. Проверьте историю.")
			return
		}
		var result service.TransactionResult
		if r.Kind == "income" {
			result, err = service.ReceiveIncomeActual(dbCtx, pool, rdb, r.UserID, r.ObjectID, r.Date, s.operationID, s.income, s.actual)
		} else {
			result, err = service.PayObligationActual(dbCtx, pool, rdb, r.UserID, r.ObjectID, s.operationID, s.expense, s.actual)
		}
		if err != nil {
			if errors.Is(err, service.ErrTransactionInsufficientFunds) {
				f.clear(bot, id)
				showObligationRefusal(ctx, bot, q, r.UserID, id, r.Title, s.actual, r.Date)
				return
			}
			log.Printf("reminder confirmation %d: service returned an error", r.ID)
			pushText(bot, id, "Не удалось подтвердить результат. Проверьте историю или повторите ту же кнопку.")
			return
		}
		cleanupCtx, stopCleanup := context.WithTimeout(ctx, 5*time.Second)
		if err := f.store.Complete(cleanupCtx, r); err != nil {
			log.Printf("reminder %d: cleanup not confirmed", r.ID)
		}
		stopCleanup()
		f.clear(bot, id)
		title := "Оплата\nзаписана"
		if r.Kind == "income" {
			title = "Доход\nполучен"
		}
		sendTransactionReceipt(bot, id, title, r.Title, result, r.Location())
		return
	}
	action, reminderID, token, ok := parsePush(query.Data)
	if !ok {
		return
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	r, err := f.store.Current(dbCtx, reminderID, id, token)
	cancel()
	if err != nil {
		sendMenuRecovery(bot, id, "Напоминание устарело или операция уже выполнена.")
		return
	}
	if action == "hour" || action == "day" {
		next := time.Now().Add(time.Hour)
		if action == "day" {
			next = userclock.Tomorrow(time.Now(), r.Location())
		}
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = f.store.Snooze(dbCtx, r, next, action == "day")
		cancel()
		if err != nil {
			pushText(bot, id, "Не удалось отложить уведомление.")
			return
		}
		if s, ok := f.sessions[id]; ok && s.r.ID == r.ID {
			f.clear(bot, id)
		}
		removePremiumNavButtons(bot, id, query.Message.MessageID)
		sendMenuRecovery(bot, id, "Напомню "+next.In(r.Location()).Format("02.01.2006 в 15:04")+" ("+r.Location().String()+").")
		return
	}
	if action == "open" && alreadyOpen != nil && alreadyOpen(id, r) {
		pushText(bot, id, "Подтверждение этой операции уже открыто выше.")
		return
	}
	if current, ok := f.sessions[id]; ok && current.r.ID == r.ID && current.r.Token == r.Token &&
		time.Now().Before(current.expires) &&
		((action == "open" && current.step == "confirm" && current.actual == r.Amount) || (action == "amount" && current.step == "amount")) {
		pushText(bot, id, "Этот диалог уже открыт выше.")
		return
	}
	closeDialogs(id)
	f.clear(bot, id)
	for k, s := range f.sessions {
		if time.Now().After(s.expires) {
			delete(f.sessions, k)
		}
	}
	s := notificationSession{r: r, actual: r.Amount, expires: time.Now().Add(15 * time.Minute)}
	if action == "amount" {
		s.step = "amount"
		f.sessions[id] = s
		sendMenuRecovery(bot, id, "Введите фактическую сумму в рублях. Следующие регулярные платежи не изменятся. Чтобы отменить ввод, откройте главное меню.")
		return
	}
	f.startConfirmation(ctx, bot, q, id, s)
}
