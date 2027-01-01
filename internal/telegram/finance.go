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

// Старый диалог отключён. Оставляем функцию для совместимости
// с income_dialog.go, но больше не записываем устаревшие поля users.
func handleIncome(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	telegramID int64,
	args string,
) string {
	return "Откройте «Мои источники дохода» в главном меню."
}

// statusData is a snapshot for the Telegram presentation layer.
// Monetary values are still stored in integer kopecks.
type statusData struct {
	ObligationsCents int64
	BalanceCents     int64
	IncomeCents      int64
	LimitCents       int64
	IncomeDate       time.Time
	DaysLeft         int64
	DueCount         int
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
	loc, err := service.UserLocation(ctx, queries, userID)
	if err != nil {
		return statusData{}, "Не удалось получить часовой пояс."
	}
	today := incomeToday(loc)
	income, err := service.GetNextIncome(ctx, queries, userID, today)
	if errors.Is(err, service.ErrIncomeNotConfigured) {
		return statusData{}, "Добавьте источник дохода в разделе «Мои источники дохода»."
	}
	if errors.Is(err, service.ErrIncomeDue) {
		return statusData{}, "Дата ожидаемого дохода наступила или прошла. Подтвердите получение или обновите дату в разделе «Мои источники дохода»."
	}
	if err != nil {
		log.Printf("GetNextIncome: %v", err)
		return statusData{}, "Не удалось получить ожидаемый доход."
	}
	incomeDate, incomeCents := income.Date, income.AmountCents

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

	items, err := queries.ListUnpaidObligations(ctx, userID)
	if err != nil {
		log.Printf("ListUnpaidObligations: %v", err)
		return statusData{}, "Не удалось получить обязательные платежи."
	}

	obligations, err := service.SumProjectedObligations(
		items, today, incomeDate,
	)
	if err != nil {
		log.Printf("SumProjectedObligations: %v", err)
		return statusData{}, "Не удалось рассчитать обязательные платежи."
	}

	return statusData{
		ObligationsCents: obligations,
		BalanceCents:     balance,
		IncomeCents:      incomeCents,
		LimitCents:       limit,
		IncomeDate:       incomeDate,
		DaysLeft:         (incomeDate.Unix() - today.Unix()) / 86400,
		DueCount:         income.DueCount,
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
	text := fmt.Sprintf(
		"FINTECH RADAR\n\nБезопасно потратить сегодня: %s\n\n"+
			"Текущий баланс: %s\nОжидаемый доход: %s\n"+
			"Дата дохода: %s\nДо дохода: %s",
		formatMoney(data.LimitCents),
		formatMoney(data.BalanceCents),
		formatMoney(data.IncomeCents),
		data.IncomeDate.Format("02.01.2006"),
		formatDays(data.DaysLeft),
	)
	text += "\nОбязательные платежи до дохода: " +
		formatMoney(data.ObligationsCents)

	if data.DueCount > 0 {
		text += "\n\n" + incomeDueWarning(data.DueCount)
	}
	return text
}

func incomeDueWarning(count int) string {
	return fmt.Sprintf("⚠️ Поступлений с наступившей датой без подтверждения: %d. Проверьте раздел доходов.", count)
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
