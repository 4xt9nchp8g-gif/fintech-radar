package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/notification"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"log"
	"net/http"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// Run запускает получение и обработку событий Telegram.
func Run(
	ctx context.Context,
	token string,
	pool *pgxpool.Pool,
	rdb *redis.Client,
) error {
	if token == "" {
		return errors.New("BOT_TOKEN не задан")
	}

	client := &http.Client{
		Timeout: 40 * time.Second,
	}

	bot, err := tgbotapi.NewBotAPIWithClient(
		token,
		tgbotapi.APIEndpoint,
		client,
	)
	if err != nil {
		return errors.New("не удалось подключиться к Telegram")
	}

	log.Printf(
		"Telegram-бот @%s подключён",
		bot.Self.UserName,
	)

	config := tgbotapi.NewUpdate(0)
	config.Timeout = 30

	queries := storage.New(pool)

	geo := newLocationFlow()
	income := newIncomeSourcesFlow()
	search := newSearchFlow()
	money := newMoneyFlow()
	obligations := newObligationFlow()
	guide := newGuideFlow()
	history := newHistoryFlow()
	notices := newNotificationFlow(pool)
	zones := &timezoneFlow{store: notices.store, sessions: make(map[int64]timezoneSession)}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		notification.Run(workerCtx, notices.store, func(ctx context.Context, r notification.Reminder) error {
			return sendScheduleReminder(ctx, bot, r)
		})
	}()
	defer func() { stopWorker(); <-workerDone }()
	alreadyOpen := func(id int64, r notification.Reminder) bool {
		now := time.Now()
		if r.Kind == "income" {
			s, ok := income.sessions[id]
			return ok && s.step == "confirmReceive" && s.messageID != 0 && now.Before(s.expiresAt) &&
				s.selectedID == r.ObjectID && s.userID == r.UserID &&
				s.snapshot.NextIncomeDate.Time.Format(time.DateOnly) == r.Date.Format(time.DateOnly) &&
				s.snapshot.AmountCents == r.Amount && s.snapshot.Title == r.Title && s.snapshot.CategoryID == r.CategoryID
		}
		// Each obligation ID represents a specific occurrence.
		s, ok := obligations.sessions[id]
		return ok && s.step == "pay" && s.messageID != 0 && now.Before(s.expiresAt) &&
			s.selectedID == r.ObjectID && s.userID == r.UserID &&
			s.amount == r.Amount && s.dueDate.Format(time.DateOnly) == r.Date.Format(time.DateOnly) &&
			s.title == r.Title && s.categoryID == r.CategoryID
	}
	closeDialogs := func(id int64) {
		zones.clear(bot, id)
		clearPremiumNavigation(bot, id)
		money.clear(bot, id)
		income.clear(bot, id)
		obligations.clear(bot, id)
		history.clear(bot, id)
		guide.clear(bot, id)
		delete(search.sessions, id)
		delete(geo.pending, id)
	}

	for {
		if ctx.Err() != nil {
			return nil
		}

		updates, err := bot.GetUpdates(config)
		if err != nil {
			log.Println("Ошибка получения событий Telegram")

			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
				continue
			}
		}

		for _, update := range updates {
			if ctx.Err() != nil {
				return nil
			}
			config.Offset = update.UpdateID + 1

			// All inline menu selections pass through the same command dispatcher.
			var message *tgbotapi.Message
			inlineNavigation := false
			if update.CallbackQuery != nil {
				query := update.CallbackQuery
				if strings.HasPrefix(query.Data, "tz:") {
					zones.callback(ctx, bot, query, closeDialogs, notices)
					continue
				}
				if strings.HasPrefix(query.Data, "push:") {
					notices.handleCallback(ctx, bot, pool, rdb, queries, query, closeDialogs, alreadyOpen)
					continue
				}
				if strings.HasPrefix(query.Data, "nav:") {
					message = acceptPremiumNavigation(bot, query)
					if message == nil {
						if privateNavQuery(query) {
							sendMenuRecovery(bot, query.From.ID, "Это меню уже неактуально. Откройте главное меню.")
						}
						continue
					}
					notices.clear(bot, message.From.ID)
					inlineNavigation = true
				} else {

					if strings.HasPrefix(query.Data, "receipt:") {

						if query.From == nil ||
							query.Message == nil ||
							query.Message.Chat == nil ||
							query.Message.Chat.Type != "private" {

							_, _ = bot.Request(
								tgbotapi.NewCallback(query.ID, "Недоступно."),
							)
							continue
						}

						id := query.From.ID
						chatID := query.Message.Chat.ID

						if query.Data != "receipt:history" &&
							query.Data != "receipt:menu" {

							_, _ = bot.Request(
								tgbotapi.NewCallback(query.ID, ""),
							)
							continue
						}

						_, _ = bot.Request(
							tgbotapi.NewCallback(query.ID, ""),
						)

						notices.clear(bot, id)
						clearPremiumNavigation(bot, chatID)
						money.clear(bot, id)
						income.clear(bot, id)
						obligations.clear(bot, id)
						history.clear(bot, id)
						guide.clear(bot, id)

						delete(search.sessions, id)
						delete(geo.pending, id)

						if query.Data == "receipt:history" {
							history.start(
								ctx, bot, queries, id, chatID,
							)
						} else {
							sendPremiumMenu(bot, chatID, "main")
						}

					} else if strings.HasPrefix(query.Data, "guide:") {
						guide.handleCallback(bot, query)
					} else if strings.HasPrefix(query.Data, "inc:") {
						income.handleCallback(ctx, bot, pool, rdb, queries, query)
					} else if strings.HasPrefix(query.Data, "income:") {
						bot.Request(tgbotapi.NewCallback(query.ID, "Откройте «Мои источники дохода» заново."))
					} else if strings.HasPrefix(query.Data, "hist:") {
						history.handleCallback(ctx, bot, pool, rdb, queries, query)
					} else if strings.HasPrefix(query.Data, "txn:") {
						money.handleCallback(ctx, bot, pool, rdb, queries, query)
					} else if strings.HasPrefix(query.Data, "obl:") {
						obligations.handleCallback(ctx, bot, pool, rdb, queries, query)
					} else {
						bot.Request(
							tgbotapi.NewCallback(query.ID, ""),
						)
					}

					continue
				}
			} else {
				message = update.Message
			}
			if message == nil || message.Chat == nil || message.Chat.Type != "private" {
				continue
			}

			if message.From == nil {
				continue
			}

			telegramID := message.From.ID
			chatID := message.Chat.ID
			command := menuCommand(message)
			// Telegram doesn't send a zero-length text message, but it does
			// deliver whitespace and unsupported media as empty Text.
			// Locations remain available to the existing geolocation flow.
			if command == "menu" || command == "cancel" || (strings.TrimSpace(message.Text) == "" && message.Location == nil) {
				notices.clear(bot, telegramID)
				closeDialogs(telegramID)
				sendPremiumMenu(bot, chatID, "main", inlineNavigation)
				continue
			}
			if command == "timezone" {
				notices.clear(bot, telegramID)
				closeDialogs(telegramID)
				zones.open(ctx, bot, chatID)
				continue
			}
			if command == "notifications" {
				notices.clear(bot, telegramID)
				closeDialogs(telegramID)
				notices.settings(ctx, bot, chatID)
				continue
			}
			if zones.message(ctx, bot, message, command) {
				continue
			}
			if notices.handleMessage(ctx, bot, queries, message, command) {
				continue
			}

			// Навигация по справочнику и операциям не меняет финансовые данные.
			if command != "" {
				clearPremiumNavigation(bot, chatID)
				guide.clear(bot, telegramID)
				history.clear(bot, telegramID)
			}
			if command == "start" || command == "menu" || inlineNavigation {
				money.clear(bot, telegramID)
				income.clear(bot, telegramID)
				obligations.clear(bot, telegramID)
				delete(search.sessions, telegramID)
				delete(geo.pending, telegramID)
			}
			if command == "guide" || command == "operations" || command == "settings" {
				money.clear(bot, telegramID)
				income.clear(bot, telegramID)
				obligations.clear(bot, telegramID)
				delete(search.sessions, telegramID)
				delete(geo.pending, telegramID)

				switch command {
				case "guide":
					guide.start(bot, message)
				case "operations":
					sendPremiumMenu(bot, chatID, "operations", inlineNavigation)
				case "settings":
					sendPremiumMenu(bot, chatID, "settings", inlineNavigation)
				}
				continue
			}

			// Новый раздел доходов закрывает остальные диалоги.
			if command == "income" || command == "incomes" {
				money.clear(bot, telegramID)
				obligations.clear(bot, telegramID)
				delete(search.sessions, telegramID)
				delete(geo.pending, telegramID)
				income.start(ctx, bot, queries, message)
				continue
			}

			if income.handleMessage(bot, message, command) {
				continue
			}

			// Раздел обязательств закрывает предыдущие диалоги.
			if command == "obligations" {
				money.clear(bot, telegramID)
				income.clear(bot, telegramID)
				delete(search.sessions, telegramID)
				delete(geo.pending, telegramID)
				obligations.start(ctx, bot, queries, message)
				continue
			}

			if obligations.handleMessage(bot, message, command) {
				continue
			}

			// Новый финансовый диалог закрывает прежние сценарии.
			switch command {
			case "deposit", "expense", "history":
				money.clear(bot, telegramID)
				income.clear(bot, telegramID)
				delete(search.sessions, telegramID)
				delete(geo.pending, telegramID)

				if command == "history" {
					history.start(ctx, bot, queries, telegramID, chatID)
				} else {
					kind := "income"
					if command == "expense" {
						kind = "expense"
					}
					money.start(ctx, bot, queries, message, kind)
				}
				continue
			}

			if money.handleMessage(ctx, bot, queries, message, command) {
				continue
			}

			// Запускаем интерактивный поиск заведений.
			if command == "searchmenu" {
				income.clear(bot, telegramID)
				delete(geo.pending, telegramID)

				search.start(bot, message)

				continue
			}

			// Продолжаем пошаговый поиск заведений.
			if search.handleMessage(
				ctx,
				bot,
				queries,
				geo,
				message,
				command,
			) {
				continue
			}

			// Обрабатываем географические сценарии.
			geoText, markup, handled := geo.handle(
				ctx,
				queries,
				message,
			)

			if handled {
				msg := tgbotapi.NewMessage(chatID, geoText)

				if markup == nil {
					msg.ReplyMarkup = mainKeyboard()
				} else {
					msg.ReplyMarkup = markup
				}

				if _, err := bot.Send(msg); err != nil {
					log.Println("Ошибка отправки сообщения")
				}

				continue
			}

			// Отменяем ожидание геопозиции
			// при переходе в другой раздел.
			switch command {
			case "start", "menu", "income", "status",
				"homemenu":
				delete(geo.pending, telegramID)
			}

			var text string
			keyboard := mainKeyboard()

			switch command {

			case "start":
				regCtx, cancel := context.WithTimeout(
					ctx, 5*time.Second,
				)

				_, lookupErr := queries.GetUserIDByTelegramID(regCtx, telegramID)
				_, err := service.RegisterUser(
					regCtx,
					pool,
					telegramID,
				)

				cancel()

				if err != nil {
					log.Printf("RegisterUser: %v", err)

					text = "Ошибка регистрации. Попробуйте позже."
				} else {
					section := "main"
					if errors.Is(lookupErr, pgx.ErrNoRows) {
						section = "welcome"
					}
					sendPremiumMenu(bot, chatID, section)
					if section == "welcome" {
						msg := tgbotapi.NewMessage(chatID, "🌍 По умолчанию используется Москва. Выберите свой часовой пояс для календаря и уведомлений.")
						msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Выбрать часовой пояс", "tz:open")))
						_, _ = bot.Send(msg)
					}
					continue
				}

			case "menu":
				sendPremiumMenu(bot, chatID, "main", inlineNavigation)
				continue

			case "status":
				sendStatusCard(
					ctx,
					bot,
					rdb,
					queries,
					telegramID,
					chatID,
				)

				continue

			case "homemenu":
				text = "🏠 Управление геопозицией\n\n" +
					"Вы можете сохранить или удалить домашнюю точку."

				keyboard = homeKeyboard()

			default:
				sendPremiumMenu(bot, chatID, "main")
				continue
			}

			msg := tgbotapi.NewMessage(chatID, text)
			msg.ReplyMarkup = keyboard

			if _, err := bot.Send(msg); err != nil {
				log.Println("Ошибка отправки сообщения")
			}
		}
	}
}
