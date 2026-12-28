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

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const (
	searchFood          = "🍽 Поесть"
	searchEntertainment = "🎮 Развлечения"

	searchRestaurant = "🍴 Ресторан"
	searchCafe       = "☕ Кафе"
	searchFastFood   = "🍔 Фастфуд"

	searchCinema = "🎬 Кинотеатр"
	searchClub   = "🖥 Компьютерный клуб"

	searchHome    = "🏠 Рядом с домом"
	searchCurrent = "📍 От выбранной точки"
	searchBack    = "⬅️ Назад"
)

type searchSession struct {
	step           int
	group          string
	perPersonCents int64
	request        locationRequest
	expiresAt      time.Time
}

type searchFlow struct {
	sessions map[int64]searchSession
}

func newSearchFlow() *searchFlow {
	return &searchFlow{
		sessions: make(map[int64]searchSession),
	}
}

// searchKeyboard создаёт клавиатуру текущего шага.
func searchKeyboard(
	rows ...[]string,
) tgbotapi.ReplyKeyboardMarkup {
	var keyboardRows [][]tgbotapi.KeyboardButton

	for _, labels := range rows {
		var buttons []tgbotapi.KeyboardButton

		for _, label := range labels {
			buttons = append(
				buttons,
				tgbotapi.NewKeyboardButton(label),
			)
		}

		keyboardRows = append(keyboardRows, buttons)
	}

	keyboardRows = append(
		keyboardRows,
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(searchBack),
			tgbotapi.NewKeyboardButton(buttonCancel),
		),
	)

	keyboard := tgbotapi.NewReplyKeyboard(keyboardRows...)
	keyboard.ResizeKeyboard = true

	return keyboard
}

// searchReply отправляет сообщение пользователю.
func searchReply(
	bot *tgbotapi.BotAPI,
	chatID int64,
	text string,
	markup interface{},
) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = markup

	if _, err := bot.Send(msg); err != nil {
		log.Println("Ошибка отправки сообщения поиска")
	}
}

// showStep отображает текущий этап поиска.
func (f *searchFlow) showStep(
	bot *tgbotapi.BotAPI,
	chatID int64,
	session searchSession,
) {
	switch session.step {

	case 1:
		searchReply(
			bot,
			chatID,
			"🦝 Чем займёмся сегодня?\n\n"+
				"Шаг 1 из 5",
			searchKeyboard(
				[]string{
					searchFood,
					searchEntertainment,
				},
			),
		)

	case 2:
		if session.group == "food" {
			searchReply(
				bot,
				chatID,
				"Шаг 2 из 5\n\n"+
					"Где хотите поесть?",
				searchKeyboard(
					[]string{
						searchRestaurant,
						searchCafe,
					},
					[]string{searchFastFood},
				),
			)
		} else {
			searchReply(
				bot,
				chatID,
				"Шаг 2 из 5\n\n"+
					"Как хотите провести время?",
				searchKeyboard(
					[]string{searchCinema},
					[]string{searchClub},
				),
			)
		}

	case 3:
		searchReply(
			bot,
			chatID,
			"Шаг 3 из 5\n\n"+
				"Какой бюджет на одного человека?\n"+
				"Можно ввести свою сумму целыми рублями.",
			searchKeyboard(
				[]string{"500", "1000"},
				[]string{"1500", "3000"},
			),
		)

	case 4:
		searchReply(
			bot,
			chatID,
			"Шаг 4 из 5\n\n"+
				"Сколько человек пойдёт?\n"+
				"Можно ввести своё число.",
			searchKeyboard(
				[]string{"1", "2", "3", "4"},
			),
		)

	case 5:
		searchReply(
			bot,
			chatID,
			fmt.Sprintf(
				"Шаг 5 из 5\n\n"+
					"Бюджет на человека: %s\n"+
					"Количество людей: %d\n"+
					"Общий бюджет: %s\n\n"+
					"Где будем искать?",
				formatMoney(session.perPersonCents),
				session.request.people,
				formatMoney(session.request.budgetCents),
			),
			searchKeyboard(
				[]string{searchHome},
				[]string{searchCurrent},
			),
		)
	}
}

// start запускает новый сценарий поиска.
func (f *searchFlow) start(
	bot *tgbotapi.BotAPI,
	message *tgbotapi.Message,
) {
	now := time.Now()

	for id, session := range f.sessions {
		if now.After(session.expiresAt) {
			delete(f.sessions, id)
		}
	}

	session := searchSession{
		step:      1,
		expiresAt: now.Add(15 * time.Minute),
		request: locationRequest{
			mode: "search",
		},
	}

	f.sessions[message.From.ID] = session

	f.showStep(
		bot,
		message.Chat.ID,
		session,
	)
}

// handleMessage обрабатывает текущий шаг поиска.
func (f *searchFlow) handleMessage(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	geo *locationFlow,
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
		delete(f.sessions, telegramID)

		if command != "" {
			return false
		}

		searchReply(
			bot,
			chatID,
			"Время настройки поиска истекло.",
			mainKeyboard(),
		)

		return true
	}

	if command == "cancel" {
		delete(f.sessions, telegramID)

		searchReply(
			bot,
			chatID,
			"Поиск отменён.",
			mainKeyboard(),
		)

		return true
	}

	// Завершаем диалог при переходе в другой раздел.
	if command != "" {
		delete(f.sessions, telegramID)
		return false
	}

	text := strings.TrimSpace(message.Text)

	// Возвращаемся на предыдущий шаг.
	if text == searchBack {
		session.step--

		if session.step < 1 {
			delete(f.sessions, telegramID)

			searchReply(
				bot,
				chatID,
				"🏠 Главное меню",
				mainKeyboard(),
			)

			return true
		}

		session.expiresAt = time.Now().Add(15 * time.Minute)
		f.sessions[telegramID] = session

		f.showStep(bot, chatID, session)

		return true
	}

	switch session.step {

	// Выбор направления.
	case 1:
		switch text {
		case searchFood:
			session.group = "food"

		case searchEntertainment:
			session.group = "entertainment"

		default:
			f.showStep(bot, chatID, session)
			return true
		}

	// Выбор категории.
	case 2:
		if session.group == "food" {
			switch text {
			case searchRestaurant:
				session.request.category = "restaurant"

			case searchCafe:
				session.request.category = "cafe"

			case searchFastFood:
				session.request.category = "fast_food"

			default:
				f.showStep(bot, chatID, session)
				return true
			}
		} else {
			switch text {
			case searchCinema:
				session.request.category = "cinema"

			case searchClub:
				session.request.category = "computer_club"

			default:
				f.showStep(bot, chatID, session)
				return true
			}
		}

	// Бюджет на одного человека.
	case 3:
		budget, err := strconv.ParseInt(text, 10, 64)

		const maxRubles = (1<<63 - 1) / 100

		if err != nil || budget <= 0 || budget > maxRubles {
			searchReply(
				bot,
				chatID,
				"Введите положительный бюджет целыми рублями.",
				searchKeyboard(
					[]string{"500", "1000"},
					[]string{"1500", "3000"},
				),
			)

			return true
		}

		session.perPersonCents = budget * 100

	// Количество людей.
	case 4:
		people, err := strconv.ParseInt(text, 10, 64)

		if err != nil || people <= 0 {
			searchReply(
				bot,
				chatID,
				"Введите положительное количество людей.",
				searchKeyboard(
					[]string{"1", "2", "3", "4"},
				),
			)

			return true
		}

		const maxInt64 = 1<<63 - 1

		// Защита от переполнения при умножении.
		if people > maxInt64/session.perPersonCents {
			searchReply(
				bot,
				chatID,
				"Слишком большое количество людей.",
				searchKeyboard(
					[]string{"1", "2", "3", "4"},
				),
			)

			return true
		}

		session.request.people = people

		session.request.budgetCents =
			session.perPersonCents * people

	// Выбор источника геопозиции.
	case 5:
		if text != searchHome && text != searchCurrent {
			f.showStep(bot, chatID, session)
			return true
		}

		ctx, cancel := context.WithTimeout(
			ctx,
			5*time.Second,
		)
		defer cancel()

		userID, err := queries.GetUserIDByTelegramID(
			ctx,
			telegramID,
		)
		if err != nil {
			delete(f.sessions, telegramID)

			searchReply(
				bot,
				chatID,
				userLookupError(err),
				mainKeyboard(),
			)

			return true
		}

		req := session.request
		req.expiresAt = time.Now().Add(10 * time.Minute)

		delete(f.sessions, telegramID)

		// Используем точку, которую пользователь отправит.
		if text == searchCurrent {
			geo.pending[telegramID] = req

			searchReply(
				bot,
				chatID,
				"📍 Отправьте геопозицию для поиска.",
				locationKeyboard(),
			)

			return true
		}

		// Получаем сохранённый дом.
		location, err := service.GetHomeLocation(
			ctx,
			queries,
			userID,
		)

		if errors.Is(err, service.ErrHomeNotConfigured) {
			geo.pending[telegramID] = req

			searchReply(
				bot,
				chatID,
				"Домашняя точка не сохранена.\n"+
					"Отправьте геопозицию для текущего поиска.",
				locationKeyboard(),
			)

			return true
		}

		if err != nil {
			log.Printf("GetHomeLocation: %v", err)

			searchReply(
				bot,
				chatID,
				"Не удалось получить геопозицию.",
				mainKeyboard(),
			)

			return true
		}

		result := renderSuggestions(location, req)

		searchReply(
			bot,
			chatID,
			result,
			mainKeyboard(),
		)

		return true
	}

	session.step++
	session.expiresAt = time.Now().Add(15 * time.Minute)

	f.sessions[telegramID] = session

	f.showStep(bot, chatID, session)

	return true
}
