package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type locationRequest struct {
	mode        string
	category    string
	people      int64
	budgetCents int64
	expiresAt   time.Time
}

type locationFlow struct {
	pending map[int64]locationRequest
}

func newLocationFlow() *locationFlow {
	return &locationFlow{
		pending: make(map[int64]locationRequest),
	}
}

// locationKeyboard создаёт кнопку отправки геопозиции.
func locationKeyboard() tgbotapi.ReplyKeyboardMarkup {
	keyboard := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButtonLocation(
				"📍 Отправить геопозицию",
			),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton(buttonCancel),
		),
	)

	keyboard.ResizeKeyboard = true
	keyboard.OneTimeKeyboard = true

	return keyboard
}

// handle обрабатывает команды и сообщения с геопозицией.
func (f *locationFlow) handle(
	ctx context.Context,
	queries *storage.Queries,
	message *tgbotapi.Message,
) (string, interface{}, bool) {
	telegramID := message.From.ID
	command := menuCommand(message)
	now := time.Now()

	// Удаляем просроченные запросы.
	for id, req := range f.pending {
		if now.After(req.expiresAt) {
			delete(f.pending, id)
		}
	}

	if command == "cancel" {
		delete(f.pending, telegramID)

		return "Действие отменено.",
			mainKeyboard(), true
	}

	// Остальные команды передаём основному диспетчеру.
	if message.Location == nil &&
		command != "sethome" &&
		command != "deletehome" &&
		command != "nearby" &&
		command != "nearby_here" {
		return "", nil, false
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	userID, err := queries.GetUserIDByTelegramID(
		ctx, telegramID,
	)
	if err != nil {
		return userLookupError(err), mainKeyboard(), true
	}

	// Обрабатываем присланную геопозицию.
	if message.Location != nil {
		req, ok := f.pending[telegramID]
		if !ok {
			return "Сначала выберите необходимое действие в меню.",
				mainKeyboard(), true
		}

		location := service.Location{
			Latitude:  message.Location.Latitude,
			Longitude: message.Location.Longitude,
		}

		if err := location.Validate(); err != nil {
			return "Некорректная геопозиция.",
				locationKeyboard(), true
		}

		delete(f.pending, telegramID)

		if req.mode == "home" {
			err := service.SetHomeLocation(
				ctx,
				queries,
				userID,
				location,
			)
			if err != nil {
				log.Printf("SetHomeLocation: %v", err)

				return "Не удалось сохранить дом.",
					mainKeyboard(), true
			}

			return "✅ Домашняя геопозиция сохранена.\n\n" +
					"Выберите следующее действие в меню.",
				mainKeyboard(), true
		}

		return renderSuggestions(location, req),
			mainKeyboard(), true
	}

	switch command {

	case "sethome":
		f.pending[telegramID] = locationRequest{
			mode:      "home",
			expiresAt: now.Add(10 * time.Minute),
		}

		return "🏠 Отправьте точку, которую хотите сохранить как дом.\n\n" +
				"Можно воспользоваться кнопкой или выбрать точку на карте.",
			locationKeyboard(), true

	case "deletehome":
		delete(f.pending, telegramID)

		err := service.DeleteHomeLocation(
			ctx,
			queries,
			userID,
		)
		if err != nil {
			log.Printf("DeleteHomeLocation: %v", err)

			return "Не удалось удалить дом.",
				mainKeyboard(), true
		}

		return "✅ Домашняя геопозиция удалена.",
			mainKeyboard(), true

	case "nearby", "nearby_here":

		delete(f.pending, telegramID)

		req, err := parseLocationRequest(
			message.CommandArguments(),
		)
		if err != nil {
			return err.Error(), mainKeyboard(), true
		}

		req.mode = "search"
		req.expiresAt = now.Add(10 * time.Minute)

		// Пользователь явно запросил поиск от текущей точки.
		if command == "nearby_here" {
			f.pending[telegramID] = req

			return "📍 Отправьте геопозицию для поиска заведений.",
				locationKeyboard(), true
		}

		// Пытаемся использовать сохранённую домашнюю точку.
		location, err := service.GetHomeLocation(
			ctx,
			queries,
			userID,
		)

		if errors.Is(err, service.ErrHomeNotConfigured) {
			f.pending[telegramID] = req

			return "Домашняя точка не сохранена.\n\n" +
					"Отправьте геопозицию для текущего поиска.",
				locationKeyboard(), true
		}

		if err != nil {
			log.Printf("GetHomeLocation: %v", err)

			return "Не удалось получить геопозицию.",
				mainKeyboard(), true
		}

		return renderSuggestions(location, req),
			mainKeyboard(), true
	}

	return "", nil, false
}

// parseLocationRequest получает параметры поиска из команды.
func parseLocationRequest(args string) (locationRequest, error) {
	fields := strings.Fields(args)

	if len(fields) != 3 {
		return locationRequest{}, errors.New(
			"Укажите категорию, число людей и бюджет.\n" +
				"Пример: /nearby restaurant 2 3000",
		)
	}

	category := strings.ToLower(fields[0])

	if category != "restaurant" && category != "cafe" {
		return locationRequest{}, errors.New(
			"Выберите restaurant или cafe.",
		)
	}

	people, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || people <= 0 {
		return locationRequest{}, errors.New(
			"Некорректное количество людей.",
		)
	}

	budget, err := strconv.ParseInt(fields[2], 10, 64)

	const maxRubles = (1<<63 - 1) / 100

	if err != nil || budget <= 0 || budget > maxRubles {
		return locationRequest{}, errors.New(
			"Некорректный бюджет.",
		)
	}

	return locationRequest{
		category:    category,
		people:      people,
		budgetCents: budget * 100,
	}, nil
}

// renderSuggestions подбирает и форматирует заведения.
func renderSuggestions(
	location service.Location,
	req locationRequest,
) string {
	if err := location.Validate(); err != nil {
		return "Некорректная геопозиция."
	}

	results := service.GetSuggestions(
		req.category,
		location.Latitude,
		location.Longitude,
		req.people,
		req.budgetCents,
	)

	if len(results) == 0 {
		return "Подходящих заведений не найдено."
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].DistanceKM < results[j].DistanceKM
	})

	var text strings.Builder

	fmt.Fprintf(
		&text,
		"📍 Результаты поиска\n\n"+
			"Бюджет: %s\n"+
			"Количество людей: %d\n"+
			"Демонстрационный каталог\n\n",
		formatMoney(req.budgetCents),
		req.people,
	)

	for i, item := range results {
		if i >= 5 {
			break
		}

		fmt.Fprintf(
			&text,
			"%d. %s\n"+
				"Расстояние по прямой: %.2f км\n",
			i+1,
			item.Name,
			item.DistanceKM,
		)

		if item.EstimatedTotalCents == nil {
			text.WriteString(
				"Стоимость неизвестна.\n" +
					"Соответствие бюджету не подтверждено.\n\n",
			)
			continue
		}

		priceStatus := "Оценочная стоимость"

		if item.PriceStatus == "confirmed" {
			priceStatus = "Подтверждённая стоимость"
		}

		fmt.Fprintf(
			&text,
			"%s: %s\n\n",
			priceStatus,
			formatMoney(*item.EstimatedTotalCents),
		)
	}

	return text.String()
}
