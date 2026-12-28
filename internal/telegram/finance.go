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

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

// handleIncome handles the command and is also used by the income dialog.
func handleIncome(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	telegramID int64,
	args string,
) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	fields := strings.Fields(args)
	if len(fields) != 2 {
		return "Выберите «Настроить доход» в главном меню."
	}

	incomeDate, err := time.Parse(time.DateOnly, fields[0])
	if err != nil {
		return "Некорректная дата. Используйте формат ГГГГ-ММ-ДД."
	}

	today := time.Now().UTC().Truncate(24 * time.Hour)
	if !incomeDate.After(today) {
		return "Дата дохода должна быть в будущем."
	}

	incomeRubles, err := strconv.ParseInt(fields[1], 10, 64)
	const maxIncomeRubles = (1<<63 - 1) / 100
	if err != nil || incomeRubles <= 0 || incomeRubles > maxIncomeRubles {
		return "Укажите корректную положительную сумму в рублях."
	}

	incomeCents := incomeRubles * 100
	userID, err := queries.GetUserIDByTelegramID(ctx, telegramID)
	if err != nil {
		return userLookupError(err)
	}

	if err := service.SetIncomeSettings(ctx, rdb, queries, userID, incomeDate, incomeCents); err != nil {
		log.Printf("SetIncomeSettings: %v", err)
		return "Не удалось сохранить настройки дохода."
	}

	return fmt.Sprintf(
		"🦝 Доход настроен!\n\nДата: %s\nСумма: %s\n\nВаш дневной лимит будет пересчитан.",
		incomeDate.Format("02.01.2006"),
		formatMoney(incomeCents),
	)
}

// statusData is a snapshot for the Telegram presentation layer.
// Monetary values are still stored in integer kopecks.
type statusData struct {
	BalanceCents int64
	IncomeCents  int64
	LimitCents   int64
	IncomeDate   time.Time
	DaysLeft     int64
}

// loadStatus reuses the existing financial services. The returned string is
// empty on success, otherwise it is a safe user-facing message.
func loadStatus(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	telegramID int64,
) (statusData, string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	userID, err := queries.GetUserIDByTelegramID(ctx, telegramID)
	if err != nil {
		return statusData{}, userLookupError(err)
	}
	incomeDate, incomeCents, err := service.GetIncomeSettings(ctx, queries, userID)
	if errors.Is(err, service.ErrIncomeNotConfigured) {
		return statusData{}, "Сначала настройте доход.\n\nНажмите «Настроить доход» в главном меню."
	}
	if err != nil {
		log.Printf("GetIncomeSettings: %v", err)
		return statusData{}, "Не удалось получить настройки дохода."
	}

	today := time.Now().UTC().Truncate(24 * time.Hour)
	// PostgreSQL DATE represents a calendar date, not a local clock time.
	incomeDate = time.Date(incomeDate.Year(), incomeDate.Month(), incomeDate.Day(), 0, 0, 0, 0, time.UTC)
	if !incomeDate.After(today) {
		return statusData{}, "Дата ожидаемого дохода наступила или уже прошла.\nОбновите настройки дохода."
	}

	limit, err := service.GetUserStatus(ctx, rdb, queries, userID, today, incomeDate)
	if err != nil {
		log.Printf("GetUserStatus: %v", err)
		return statusData{}, "Не удалось рассчитать дневной лимит."
	}
	balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		log.Printf("GetUserTotalBalance: %v", err)
		return statusData{}, "Не удалось получить баланс."
	}

	return statusData{
		BalanceCents: balance,
		IncomeCents:  incomeCents,
		LimitCents:   limit,
		IncomeDate:   incomeDate,
		DaysLeft:     (incomeDate.Unix() - today.Unix()) / 86400,
	}, ""
}

// handleStatus preserves the previous string-returning API.
func handleStatus(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	telegramID int64,
) string {
	data, message := loadStatus(ctx, rdb, queries, telegramID)
	if message != "" {
		return message
	}
	return statusText(data)
}

// statusText is also used when the image cannot be sent.
func statusText(data statusData) string {
	return fmt.Sprintf(
		"FINTECH RADAR\n\nБезопасно потратить сегодня: %s\n\n"+
			"Текущий баланс: %s\nОжидаемый доход: %s\n"+
			"Дата дохода: %s\nДо дохода: %s",
		formatMoney(data.LimitCents),
		formatMoney(data.BalanceCents),
		formatMoney(data.IncomeCents),
		data.IncomeDate.Format("02.01.2006"),
		formatDays(data.DaysLeft),
	)
}

func userLookupError(err error) string {
	if errors.Is(err, pgx.ErrNoRows) {
		return "Сначала зарегистрируйтесь через /start."
	}
	log.Printf("GetUserIDByTelegramID: %v", err)
	return "Не удалось получить данные пользователя."
}

// formatMoney never uses floating point and also supports MinInt64.
func formatMoney(cents int64) string {
	rubles, kopecks := cents/100, cents%100
	sign := ""
	if cents < 0 {
		sign, rubles, kopecks = "-", -rubles, -kopecks
	}
	digits := strconv.FormatInt(rubles, 10)
	var result strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			result.WriteByte(' ')
		}
		result.WriteRune(digit)
	}
	if kopecks == 0 {
		return sign + result.String() + " ₽"
	}
	return fmt.Sprintf("%s%s,%02d ₽", sign, result.String(), kopecks)
}

func formatDays(days int64) string {
	word := "дней"
	if days%100 < 11 || days%100 > 14 {
		switch days % 10 {
		case 1:
			word = "день"
		case 2, 3, 4:
			word = "дня"
		}
	}
	return fmt.Sprintf("%d %s", days, word)
}
