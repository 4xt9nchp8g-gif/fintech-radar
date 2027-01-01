package telegram

import (
	"fintech-radar/internal/service"
	"fmt"
	"log"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func sendTransactionReceipt(
	bot *tgbotapi.BotAPI,
	chatID int64,
	heading string,
	name string,
	result service.TransactionResult,
	zones ...*time.Location,
) {
	sendOperationReceipt(bot, chatID, heading, name, result, false, zones...)
}

func sendOperationReceipt(
	bot *tgbotapi.BotAPI,
	chatID int64,
	heading string,
	name string,
	result service.TransactionResult,
	reversal bool,
	zones ...*time.Location,
) {
	if result.AlreadyApplied {
		moneyReply(
			bot, chatID,
			"Операция уже выполнена. Повторного изменения баланса нет.",
			mainKeyboard(),
		)
		return
	}

	if !result.HasBalanceChange {
		moneyReply(
			bot, chatID,
			"Операция записана. Проверьте финансовый статус.",
			mainKeyboard(),
		)
		return
	}

	if name == "" {
		name = result.Title
	}

	details := []resultCardDetail{
		{
			Label: "Дата записи",
			Value: incomeToday(zones...).Format("02.01.2006"),
		},
	}

	if !result.ScheduledDate.IsZero() {
		details = []resultCardDetail{
			{
				Label: "Плановая дата",
				Value: result.ScheduledDate.Format("02.01.2006"),
			},
		}

		if !result.NextScheduledDate.IsZero() {
			label := "Следующий платёж"

			if result.Type == "income" {
				label = "Следующее поступление"
			}

			details = append(details, resultCardDetail{
				Label: label,
				Value: result.NextScheduledDate.Format("02.01.2006"),
			})

		} else {
			value := "Платёж закрыт"

			if result.Type == "income" {
				value = "Источник выполнен"
			}

			details = append(details, resultCardDetail{
				Label: "Статус",
				Value: value,
			})
		}
	}

	data := transactionResultCardData{
		Heading:  heading,
		Name:     name,
		Result:   result,
		Details:  details,
		Reversal: reversal,
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				"📊 История операций",
				"receipt:history",
			),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				"⬅️ Главное меню",
				"receipt:menu",
			),
		),
	)

	picture, err := renderTransactionResultCard(data)

	if err == nil {
		photo := tgbotapi.NewPhoto(
			chatID,
			tgbotapi.FileBytes{
				Name:  "transaction-receipt.png",
				Bytes: picture,
			},
		)

		photo.ReplyMarkup = keyboard

		if _, err := bot.Send(photo); err == nil {
			return
		}

		log.Println("Не удалось отправить квитанцию")
	} else {
		log.Printf("renderTransactionResultCard: %v", err)
	}

	// Резервный текст, если отправка изображения не удалась.
	text := fmt.Sprintf(
		"%s\n\n%s\n%s\n\nПредыдущий баланс: %s\nТекущий баланс: %s",
		strings.ReplaceAll(heading, "\n", " "),
		name,
		historyAmount(result.Type, result.AmountCents),
		formatMoney(result.BalanceBefore),
		formatMoney(result.BalanceAfter),
	)

	for _, detail := range details {
		text += "\n" + detail.Label + ": " + detail.Value
	}

	moneyReply(bot, chatID, text, keyboard)
}
