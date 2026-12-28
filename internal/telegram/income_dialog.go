package telegram

import (
	"context"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/redis/go-redis/v9"
)

// incomeSession хранит состояние настройки дохода.
type incomeSession struct {
	date       time.Time
	calendarID int
	chatID     int64
	expiresAt  time.Time
}

type incomeFlow struct {
	sessions map[int64]incomeSession
}

func newIncomeFlow() *incomeFlow {
	return &incomeFlow{
		sessions: make(map[int64]incomeSession),
	}
}

// sendIncomeText отправляет сообщение пользователю.
func sendIncomeText(
	bot *tgbotapi.BotAPI,
	chatID int64,
	text string,
	markup interface{},
) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = markup

	if _, err := bot.Send(msg); err != nil {
		log.Println("Ошибка отправки сообщения о доходе")
	}
}

// incomeCancelKeyboard создаёт кнопку отмены ввода суммы.
func incomeCancelKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonCancel),
		),
	)

	keyboard.ResizeKeyboard = true

	return keyboard
}

// removeIncomeCalendar удаляет кнопки старого календаря.
func removeIncomeCalendar(
	bot *tgbotapi.BotAPI,
	session incomeSession,
) {
	if session.calendarID == 0 {
		return
	}

	emptyKeyboard := tgbotapi.InlineKeyboardMarkup{
		InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{},
	}

	edit := tgbotapi.NewEditMessageReplyMarkup(
		session.chatID,
		session.calendarID,
		emptyKeyboard,
	)

	if _, err := bot.Request(edit); err != nil {
		log.Println("Не удалось скрыть старый календарь")
	}
}

// clear завершает текущий диалог.
func (f *incomeFlow) clear(
	bot *tgbotapi.BotAPI,
	telegramID int64,
) {
	session, ok := f.sessions[telegramID]
	if !ok {
		return
	}

	removeIncomeCalendar(bot, session)
	delete(f.sessions, telegramID)
}

// start начинает новый сценарий настройки дохода.
func (f *incomeFlow) start(
	bot *tgbotapi.BotAPI,
	message *tgbotapi.Message,
) {
	telegramID := message.From.ID
	chatID := message.Chat.ID
	now := time.Now()

	// Удаляем просроченные состояния.
	for id, session := range f.sessions {
		if now.After(session.expiresAt) {
			delete(f.sessions, id)
		}
	}

	f.clear(bot, telegramID)

	month := incomeMonth(incomeToday().AddDate(0, 0, 1))

	msg := tgbotapi.NewMessage(
		chatID,
		"🦝 Настроим ваш ожидаемый доход!\n\n"+
			"Шаг 1 из 2\n"+
			"Выберите дату следующей зарплаты.",
	)

	msg.ReplyMarkup = calendarKeyboard(month)

	sent, err := bot.Send(msg)
	if err != nil {
		log.Println("Ошибка отправки календаря")
		return
	}

	f.sessions[telegramID] = incomeSession{
		calendarID: sent.MessageID,
		chatID:     chatID,
		expiresAt:  now.Add(15 * time.Minute),
	}
}

// handleCallback обрабатывает нажатия кнопок календаря.
func (f *incomeFlow) handleCallback(
	bot *tgbotapi.BotAPI,
	query *tgbotapi.CallbackQuery,
) {
	if query.From == nil ||
		query.Message == nil ||
		query.Message.Chat.Type != "private" {
		return
	}

	telegramID := query.From.ID
	session, ok := f.sessions[telegramID]

	// Проверяем, относится ли нажатие к активному календарю.
	if !ok ||
		time.Now().After(session.expiresAt) ||
		session.calendarID != query.Message.MessageID ||
		session.chatID != query.Message.Chat.ID {

		ack := tgbotapi.NewCallback(
			query.ID,
			"Календарь устарел. Откройте настройки дохода заново.",
		)

		bot.Request(ack)
		return
	}

	// Подтверждаем получение события Telegram.
	bot.Request(tgbotapi.NewCallback(query.ID, ""))

	data := query.Data

	switch {

	case data == "income:noop":
		return

	case data == "income:cancel":
		f.clear(bot, telegramID)

		sendIncomeText(
			bot,
			session.chatID,
			"Действие отменено.",
			mainKeyboard(),
		)

	case strings.HasPrefix(data, "income:month:"):
		value := strings.TrimPrefix(
			data,
			"income:month:",
		)

		month, err := time.Parse("2006-01", value)
		if err != nil {
			return
		}

		if month.Before(incomeMonth(incomeToday())) {
			return
		}

		edit := tgbotapi.NewEditMessageReplyMarkup(
			session.chatID,
			session.calendarID,
			calendarKeyboard(month),
		)

		if _, err := bot.Request(edit); err != nil {
			log.Println("Ошибка обновления календаря")
		}

		session.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[telegramID] = session

	case strings.HasPrefix(data, "income:date:"):
		value := strings.TrimPrefix(
			data,
			"income:date:",
		)

		date, err := time.Parse(time.DateOnly, value)
		if err != nil || !date.After(incomeToday()) {
			return
		}

		removeIncomeCalendar(bot, session)

		session.date = date
		session.calendarID = 0
		session.expiresAt = time.Now().Add(15 * time.Minute)

		f.sessions[telegramID] = session

		sendIncomeText(
			bot,
			session.chatID,
			fmt.Sprintf(
				"✅ Дата выбрана: %s\n\n"+
					"Шаг 2 из 2\n"+
					"Введите сумму зарплаты в рублях.\n\n"+
					"Например: 50000",
				date.Format("02.01.2006"),
			),
			incomeCancelKeyboard(),
		)
	}
}

// handleMessage обрабатывает ввод суммы зарплаты.
func (f *incomeFlow) handleMessage(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	rdb *redis.Client,
	queries *storage.Queries,
	message *tgbotapi.Message,
	command string,
) bool {
	telegramID := message.From.ID
	chatID := message.Chat.ID

	session, ok := f.sessions[telegramID]
	if !ok {
		return false
	}

	if time.Now().After(session.expiresAt) {
		f.clear(bot, telegramID)

		if command != "" {
			return false
		}

		sendIncomeText(
			bot,
			chatID,
			"Время настройки истекло. Начните заново.",
			mainKeyboard(),
		)

		return true
	}

	if command == "cancel" {
		f.clear(bot, telegramID)

		sendIncomeText(
			bot,
			chatID,
			"Настройка дохода отменена.",
			mainKeyboard(),
		)

		return true
	}

	// При переходе в другой раздел завершаем диалог.
	if command != "" {
		f.clear(bot, telegramID)
		return false
	}

	if session.date.IsZero() {
		sendIncomeText(
			bot,
			chatID,
			"Сначала выберите дату в календаре.",
			nil,
		)

		return true
	}

	amount, err := strconv.ParseInt(
		strings.TrimSpace(message.Text),
		10,
		64,
	)

	const maxIncomeRubles = (1<<63 - 1) / 100

	if err != nil ||
		amount <= 0 ||
		amount > maxIncomeRubles {
		sendIncomeText(
			bot,
			chatID,
			"Введите положительную сумму целыми рублями.",
			incomeCancelKeyboard(),
		)

		return true
	}

	// Переиспользуем существующий финансовый обработчик.
	args := fmt.Sprintf(
		"%s %d",
		session.date.Format(time.DateOnly),
		amount,
	)

	result := handleIncome(
		ctx,
		rdb,
		queries,
		telegramID,
		args,
	)

	f.clear(bot, telegramID)

	sendIncomeText(
		bot,
		chatID,
		result,
		mainKeyboard(),
	)

	return true
}
