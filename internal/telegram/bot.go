package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"log"
	"net/http"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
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
	income := newIncomeFlow()
	search := newSearchFlow()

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
			config.Offset = update.UpdateID + 1

			// Обрабатываем кнопки внутри сообщений.
			if update.CallbackQuery != nil {
				query := update.CallbackQuery

				if strings.HasPrefix(query.Data, "income:") {
					income.handleCallback(bot, query)
				} else {
					bot.Request(
						tgbotapi.NewCallback(query.ID, ""),
					)
				}

				continue
			}

			if update.Message == nil {
				continue
			}

			message := update.Message

			if message.Chat.Type != "private" {
				continue
			}

			if message.From == nil {
				continue
			}

			telegramID := message.From.ID
			chatID := message.Chat.ID
			command := menuCommand(message)

			// Запускаем интерактивный поиск заведений.
			if command == "searchmenu" {
				income.clear(bot, telegramID)
				delete(geo.pending, telegramID)

				search.start(bot, message)

				continue
			}

			// Запускаем настройку дохода.
			if command == "income" &&
				message.CommandArguments() == "" {

				delete(geo.pending, telegramID)
				delete(search.sessions, telegramID)

				income.start(bot, message)

				continue
			}

			// Продолжаем диалог настройки дохода.
			if income.handleMessage(
				ctx,
				bot,
				rdb,
				queries,
				message,
				command,
			) {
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
					text = "🦝 Добро пожаловать в Fintech Radar!\n\n" +
						"Ваш персональный финансовый помощник.\n\n" +
						"Выберите нужный раздел в меню."
				}

			case "menu":
				text = "🏠 Главное меню\n\n" +
					"Выберите нужное действие."

			case "income":
				text = handleIncome(
					ctx,
					rdb,
					queries,
					telegramID,
					message.CommandArguments(),
				)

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
				text = "Выберите действие в главном меню."
			}

			msg := tgbotapi.NewMessage(chatID, text)
			msg.ReplyMarkup = keyboard

			if _, err := bot.Send(msg); err != nil {
				log.Println("Ошибка отправки сообщения")
			}
		}
	}
}
