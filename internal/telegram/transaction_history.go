package telegram

import (
	"context"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const historyPageSize = 5

type historySession struct {
	location       *time.Location
	preview        string
	previewPicture []byte
	photoMode      bool
	choosing       bool
	userID         int64
	chatID         int64
	messageID      int
	page           int64
	pages          int64
	token          string
	expiresAt      time.Time
	rows           []storage.ListUserTransactionsPageRow
	selectedID     int64
	operationID    pgtype.UUID
}

type historyFlow struct {
	sessions map[int64]historySession
	sequence uint64
}

func newHistoryFlow() *historyFlow {
	return &historyFlow{
		sessions: make(map[int64]historySession),
	}
}

func (f *historyFlow) nextToken() string {
	f.sequence++
	return strconv.FormatUint(f.sequence, 36)
}

func historyButton(
	s historySession,
	label, action string,
) tgbotapi.InlineKeyboardButton {
	return tgbotapi.NewInlineKeyboardButtonData(
		label,
		"hist:"+s.token+":"+action,
	)
}

func historyLabel(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)

	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}

	return value
}

func historyAmount(kind string, amount int64) string {
	sign := "+"

	if kind == "expense" {
		sign = "−"
	}

	return sign + " " + formatMoney(amount)
}

func historyCanReverse(row storage.ListUserTransactionsPageRow) bool {
	return !row.IsReversed &&
		!row.ReversesTransactionID.Valid
}

func (f *historyFlow) clear(
	bot *tgbotapi.BotAPI,
	telegramID int64,
) {
	s, ok := f.sessions[telegramID]
	if !ok {
		return
	}

	delete(f.sessions, telegramID)

	if s.messageID != 0 {
		edit := tgbotapi.NewEditMessageReplyMarkup(
			s.chatID,
			s.messageID,
			tgbotapi.InlineKeyboardMarkup{
				InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{},
			},
		)

		_, _ = bot.Request(edit)
	}
}

// publish обновляет существующее сообщение при перелистывании.
func (f *historyFlow) publish(
	bot *tgbotapi.BotAPI,
	telegramID int64,
	s historySession,
	text string,
	keyboard tgbotapi.InlineKeyboardMarkup,
) {
	var picture []byte
	var renderErr error
	customPreview := s.selectedID != 0 && len(s.previewPicture) > 0
	if customPreview {
		picture = s.previewPicture
	} else {
		picture, renderErr = renderTransactionHistoryCard(s)
	}
	photoMode := renderErr == nil

	if renderErr != nil {
		log.Printf("renderTransactionHistoryCard: %v", renderErr)
	}

	caption := ""

	if s.selectedID != 0 {
		caption = "Исходная операция останется в истории. Баланс и дневной лимит будут пересчитаны."
		if !customPreview {
			caption += s.preview
		}
	} else {
		notice, _, ok := strings.Cut(text, "📊 История операций")
		if ok {
			caption = strings.TrimSpace(notice)
		}
	}

	file := tgbotapi.FileBytes{
		Name:  "fintech-history.png",
		Bytes: picture,
	}

	if s.messageID == 0 || s.photoMode != photoMode {
		oldMessageID := s.messageID
		var sent tgbotapi.Message
		var err error

		if photoMode {
			photo := tgbotapi.NewPhoto(s.chatID, file)
			photo.Caption = caption
			photo.ReplyMarkup = keyboard
			sent, err = bot.Send(photo)
		} else {
			msg := tgbotapi.NewMessage(s.chatID, text)
			msg.ReplyMarkup = keyboard
			sent, err = bot.Send(msg)
		}

		if err != nil {
			log.Println("Не удалось отправить историю операций")
			return
		}

		if oldMessageID != 0 {
			clear := tgbotapi.NewEditMessageReplyMarkup(
				s.chatID,
				oldMessageID,
				tgbotapi.InlineKeyboardMarkup{
					InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{},
				},
			)
			_, _ = bot.Request(clear)
		}

		s.messageID = sent.MessageID
	} else if photoMode {
		media := tgbotapi.NewInputMediaPhoto(file)
		media.Caption = caption

		edit := tgbotapi.EditMessageMediaConfig{
			BaseEdit: tgbotapi.BaseEdit{
				ChatID:      s.chatID,
				MessageID:   s.messageID,
				ReplyMarkup: &keyboard,
			},
			Media: media,
		}

		if _, err := bot.Request(edit); err != nil {
			log.Println("Не удалось обновить карточку истории")
			moneyReply(
				bot, s.chatID,
				"Откройте историю заново.",
				operationsKeyboard(),
			)
			return
		}
	} else {
		edit := tgbotapi.NewEditMessageTextAndMarkup(
			s.chatID, s.messageID, text, keyboard,
		)

		if _, err := bot.Request(edit); err != nil {
			log.Println("Не удалось обновить историю")
			return
		}
	}

	s.photoMode = photoMode
	s.previewPicture = nil
	s.expiresAt = time.Now().Add(15 * time.Minute)
	f.sessions[telegramID] = s
}

func (f *historyFlow) start(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	telegramID, chatID int64,
) {
	f.clear(bot, telegramID)

	for id, session := range f.sessions {
		if time.Now().After(session.expiresAt) {
			f.clear(bot, id)
		}
	}

	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	userID, err := queries.GetUserIDByTelegramID(
		dbCtx, telegramID,
	)

	if err != nil {
		moneyReply(
			bot, chatID,
			userLookupError(err),
			mainKeyboard(),
		)
		return
	}

	f.show(
		ctx, bot, queries, telegramID,
		historySession{
			userID: userID,
			chatID: chatID,
		},
		"",
	)
}

func (f *historyFlow) show(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	queries *storage.Queries,
	telegramID int64,
	s historySession,
	notice string,
) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	loc, err := service.UserLocation(dbCtx, queries, s.userID)
	if err != nil {
		sendMenuRecovery(bot, s.chatID, "Не удалось получить часовой пояс.")
		return
	}
	s.location = loc
	count, err := queries.CountUserTransactions(
		dbCtx, s.userID,
	)

	if err != nil {
		log.Printf("CountUserTransactions: %v", err)
		moneyReply(
			bot, s.chatID,
			"Не удалось получить историю.",
			operationsKeyboard(),
		)
		return
	}

	pages := count / historyPageSize
	if count%historyPageSize != 0 {
		pages++
	}

	pages = max(1, pages)
	pages = min(pages, int64(2147483647/historyPageSize+1))
	s.page = max(0, min(s.page, pages-1))
	s.pages = pages

	items, err := queries.ListUserTransactionsPage(
		dbCtx,
		storage.ListUserTransactionsPageParams{
			UserID:     s.userID,
			PageSize:   historyPageSize,
			PageOffset: int32(s.page * historyPageSize),
		},
	)

	if err != nil {
		log.Printf("ListUserTransactionsPage: %v", err)
		moneyReply(
			bot, s.chatID,
			"Не удалось загрузить страницу.",
			operationsKeyboard(),
		)
		return
	}

	s.rows = items
	s.selectedID = 0
	s.previewPicture = nil
	s.preview = ""
	s.operationID = pgtype.UUID{}
	s.token = f.nextToken()

	var text strings.Builder
	var rows [][]tgbotapi.InlineKeyboardButton

	if notice != "" {
		text.WriteString(notice + "\n\n")
	}

	text.WriteString("📊 История операций\n\n")

	if len(items) == 0 {
		text.WriteString("История пока пуста.\n\n")
	}

	for i, item := range items {
		category := historyDisplayName(item)
		date := item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006")

		fmt.Fprintf(
			&text,
			"%d. %s · %s\n%s\n",
			i+1,
			date,
			historyAmount(item.Type, item.AmountCents),
			category,
		)

		text.WriteString(historyDisplayType(item) + "\n")

		if item.IsReversed {
			text.WriteString(historyReversalLabel(item) + "\n")
		}

		text.WriteString("\n")

		if s.choosing && historyCanReverse(item) {
			label := fmt.Sprintf(
				"%s %d. %s · %s",
				historyCategory(item).emoji,
				i+1,
				historyLabel(category, 24),
				historyAmount(item.Type, item.AmountCents),
			)

			rows = append(rows,
				tgbotapi.NewInlineKeyboardRow(
					historyButton(
						s,
						label,
						fmt.Sprintf("select:%d", item.ID),
					),
				),
			)
		}
	}

	fmt.Fprintf(
		&text,
		"Страница %d из %d",
		s.page+1, pages,
	)

	if s.choosing {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(historyButton(s, "⬅️ Назад к истории", "back")))
	} else {
		for _, item := range items {
			if historyCanReverse(item) {
				rows = append(rows, tgbotapi.NewInlineKeyboardRow(historyButton(s, "↩️ Отменить операцию", "choose")))
				break
			}
		}
	}

	if pages > 1 {
		var nav []tgbotapi.InlineKeyboardButton

		if s.page > 0 {
			nav = append(nav,
				historyButton(s, "‹", "prev"),
			)
		}

		nav = append(nav,
			historyButton(
				s,
				fmt.Sprintf("%d / %d", s.page+1, pages),
				"noop",
			),
		)

		if s.page+1 < pages {
			nav = append(nav,
				historyButton(s, "›", "next"),
			)
		}

		rows = append(rows, nav)
	}

	rows = append(rows,
		tgbotapi.NewInlineKeyboardRow(
			historyButton(s, "⬅️ Главное меню", "exit"),
		),
	)

	f.publish(
		bot, telegramID, s,
		text.String(),
		tgbotapi.NewInlineKeyboardMarkup(rows...),
	)
}

func (f *historyFlow) handleCallback(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	queries *storage.Queries,
	query *tgbotapi.CallbackQuery,
) {
	if query.From == nil ||
		query.Message == nil ||
		query.Message.Chat.Type != "private" {
		_, _ = bot.Request(
			tgbotapi.NewCallback(query.ID, "Кнопка недоступна."),
		)
		return
	}

	telegramID := query.From.ID
	s, ok := f.sessions[telegramID]

	if !ok ||
		s.chatID != query.Message.Chat.ID ||
		s.messageID != query.Message.MessageID ||
		time.Now().After(s.expiresAt) ||
		!strings.HasPrefix(query.Data, "hist:"+s.token+":") {

		_, _ = bot.Request(
			tgbotapi.NewCallback(
				query.ID,
				"Откройте историю заново.",
			),
		)
		return
	}

	action := strings.TrimPrefix(
		query.Data,
		"hist:"+s.token+":",
	)

	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))

	switch action {
	case "noop":
		return

	case "exit":
		f.clear(bot, telegramID)
		sendPremiumMenu(bot, s.chatID, "main")
		return

	case "prev", "next":
		if s.selectedID != 0 {
			return
		}

		if action == "prev" && s.page > 0 {
			s.page--
		}

		if action == "next" && s.page+1 < s.pages {
			s.page++
		}

		f.show(ctx, bot, queries, telegramID, s, "")
		return

	case "choose":
		if s.selectedID != 0 || s.choosing {
			return
		}
		s.choosing = true
		f.show(ctx, bot, queries, telegramID, s, "Выберите операцию для отмены.")
		return

	case "back":
		s.choosing = false
		f.show(ctx, bot, queries, telegramID, s, "")
		return

	case "confirm":
		if s.selectedID <= 0 || !s.operationID.Valid {
			return
		}

		s.choosing = false
		opCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		result, err := service.ReverseTransaction(
			opCtx, pool, rdb,
			s.userID,
			s.selectedID,
			s.operationID,
		)
		cancel()

		if err != nil {
			switch {
			case errors.Is(
				err, service.ErrTransactionInsufficientFunds,
			):
				f.show(
					ctx, bot, queries, telegramID, s,
					"❌ Недостаточно средств для отмены.",
				)

			case errors.Is(err, service.ErrTransactionLinked),
				errors.Is(err, service.ErrTransactionNotFound),
				errors.Is(err, service.ErrTransactionReversalNotAllowed):

				f.show(
					ctx, bot, queries, telegramID, s,
					"❌ Операцию невозможно отменить.",
				)

			default:
				log.Printf("ReverseTransaction: %v", err)
				moneyReply(
					bot, s.chatID,
					"Не удалось подтвердить результат. Повторите нажатие той же кнопки или откройте историю.",
					operationsKeyboard(),
				)
			}
			return
		}

		if result.AlreadyApplied {
			f.show(
				ctx, bot, queries, telegramID, s,
				"✅ Операция уже была отменена. Повторного изменения баланса нет.",
			)
			return
		}

		name := "Отмена операции"

		for _, item := range s.rows {
			if item.ID == s.selectedID {
				name = historyDisplayName(item)
				break
			}
		}

		// Обновляем существующую страницу истории.
		f.show(ctx, bot, queries, telegramID, s, "")

		// Отправляем квитанцию об отмене.
		sendOperationReceipt(
			bot,
			s.chatID,
			"Операция отменена",
			name,
			result,
			true, s.location,
		)
		return
	}

	if s.selectedID != 0 || !s.choosing ||
		!strings.HasPrefix(action, "select:") {
		return
	}

	transactionID, err := strconv.ParseInt(
		strings.TrimPrefix(action, "select:"),
		10, 64,
	)

	if err != nil || transactionID <= 0 {
		return
	}

	for _, item := range s.rows {
		if item.ID != transactionID ||
			!historyCanReverse(item) {
			continue
		}

		uuid, err := newMoneyUUID()
		if err != nil {
			moneyReply(
				bot, s.chatID,
				"Не удалось начать отмену.",
				operationsKeyboard(),
			)
			return
		}

		s.selectedID = item.ID
		s.operationID = uuid
		s.token = f.nextToken()

		reversalType := "income"
		if item.Type == "income" {
			reversalType = "expense"
		}

		preview := loadBalancePreview(ctx, queries,
			s.userID, item.AccountID, reversalType, item.AmountCents)
		s.preview = preview.text()
		s.previewPicture = operationConfirmationPicture(operationConfirmationData{
			Heading: "Отменить операцию?", Name: historyDisplayName(item), CategoryID: historyCategory(item).id,
			Kind: reversalType, Amount: item.AmountCents, Preview: preview,
			Details: []string{
				"Исходная операция: " + historyAmount(item.Type, item.AmountCents),
				"Дата: " + item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006"),
			},
		})

		text := fmt.Sprintf(
			"↩️ Отменить операцию?\n\n%s\n%s\nДата: %s\n\nИзменение баланса: %s\n\nИсходная операция останется в истории. Дневной лимит будет пересчитан.",
			historyDisplayName(item),
			historyAmount(item.Type, item.AmountCents),
			item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006"),
			historyAmount(reversalType, item.AmountCents),
		) + s.preview

		f.publish(
			bot, telegramID, s, text,
			tgbotapi.NewInlineKeyboardMarkup(
				tgbotapi.NewInlineKeyboardRow(
					historyButton(s, "✅ Подтвердить отмену", "confirm"),
				),
				tgbotapi.NewInlineKeyboardRow(
					historyButton(s, "⬅️ Назад", "back"),
				),
			),
		)
		return
	}
}
