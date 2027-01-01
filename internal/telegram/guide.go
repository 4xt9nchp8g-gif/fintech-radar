package telegram

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const guideCoverPage = -1
const guideSessionTTL = 30 * time.Minute

type guidePage struct {
	title   string
	caption string
}

var guidePages = []guidePage{
	{title: "🚀 Быстрый старт", caption: "Настройте бюджет\n\n1. В «Операциях» запишите первоначальный остаток через пополнение (если баланс ещё нулевой).\n2. Добавьте ожидаемые источники дохода.\n3. Добавьте обязательства и подписки.\n4. Откройте финансовый статус.\n\nЗаписывайте реальные изменения баланса; не пополняйте его повторно при каждом запуске."},
	{title: "💰 Финансовый статус", caption: "Сколько доступно сегодня?\n\nЛимит учитывает текущий баланс, обязательные платежи до ближайшего дохода и оставшиеся дни. Это ориентир по вашим записям. После операций и изменения планов лимит пересчитывается."},
	{title: "💸 Доходы и расходы", caption: "В «Операциях» выберите пополнение или расход, введите сумму, выберите категорию и подтвердите.\n\nИстория показывает записанные операции. Ошибочную запись можно отменить: исходная операция останется в истории, а баланс скорректируется.\n\nБот не выполняет реальные банковские переводы."},
	{title: "💵 Источники дохода", caption: "Добавьте категорию, название, сумму, периодичность и ближайшую дату поступления.\n\nОжидаемый доход не меняет баланс сам по себе. Когда деньги действительно поступят, нажмите «Получить доход» и подтвердите нужный источник. Регулярный доход перенесётся на следующую дату."},
	{title: "📅 Обязательства и подписки", caption: "Выберите категорию, название, сумму, периодичность и дату платежа. Бот учтёт обязательство в прогнозе.\n\nПосле фактической оплаты нажмите «Оплатить обязательство» и подтвердите запись. Для ежемесячного платежа создаётся следующее повторение. Категорию можно изменить в управлении."},
	{title: "📍 Поиск заведений", caption: "В главном меню нажмите «Найти заведения». Можно отправить текущее местоположение или использовать домашнюю точку.\n\nЧтобы сохранить или удалить домашнюю точку, откройте «Настройки и помощь» → «Моя геопозиция»."},
	{title: "❓ Частые вопросы", caption: "Бот связан с банком? Нет. Он ведёт учёт ваших записей.\n\nПлановые даты означают автоматическое списание? Нет, оплату и поступление нужно подтвердить.\n\nКак изменить аватар? Для обязательств и источников дохода выберите категорию в управлении.\n\nЧто если ошибся? Откройте историю и отмените доступную для отмены операцию."},
}

// guideSession связывает кнопки с одним действующим сообщением пользователя.
type guideSession struct {
	chatID    int64
	messageID int
	page      int
	expiresAt time.Time
}

// Run обрабатывает события последовательно, поэтому отдельный mutex не нужен.
type guideFlow struct {
	sessions map[int64]guideSession
}

func newGuideFlow() *guideFlow {
	return &guideFlow{sessions: make(map[int64]guideSession)}
}

func validGuidePage(page int) bool {
	return page == guideCoverPage || (page >= 0 && page < len(guidePages))
}

func guideCaption(page int) string {
	if page == guideCoverPage {
		return "Выберите нужный раздел."
	}
	if !validGuidePage(page) {
		return ""
	}
	return guidePages[page].caption + fmt.Sprintf("\n\nРаздел %d из %d", page+1, len(guidePages))
}

func guideImage(page int) (tgbotapi.FileBytes, error) {
	return premiumGuidePage(page)
}

func guideKeyboard(page int) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	cover := tgbotapi.NewInlineKeyboardButtonData("📖 Все разделы гайда", "guide:cover")
	back := tgbotapi.NewInlineKeyboardButtonData("⬅️ Настройки и помощь", "guide:menu")
	if page == guideCoverPage {
		for i, item := range guidePages {
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData(item.title, fmt.Sprintf("guide:p:%d", i)),
			))
		}
	} else if validGuidePage(page) {
		var nav []tgbotapi.InlineKeyboardButton
		if page > 0 {
			nav = append(nav, tgbotapi.NewInlineKeyboardButtonData("← Назад", fmt.Sprintf("guide:p:%d", page-1)))
		}
		if page+1 < len(guidePages) {
			nav = append(nav, tgbotapi.NewInlineKeyboardButtonData("Далее →", fmt.Sprintf("guide:p:%d", page+1)))
		}
		if len(nav) != 0 {
			rows = append(rows, nav)
		}
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(cover))
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(back))
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func parseGuidePage(data string) (int, bool) {
	if data == "guide:cover" {
		return guideCoverPage, true
	}
	if !strings.HasPrefix(data, "guide:p:") {
		return 0, false
	}
	page, err := strconv.Atoi(strings.TrimPrefix(data, "guide:p:"))
	return page, err == nil && page >= 0 && page < len(guidePages)
}

// clear убирает кнопки старого гайда при переходе к другому разделу.
func (f *guideFlow) clear(bot *tgbotapi.BotAPI, telegramID int64) {
	session, ok := f.sessions[telegramID]
	delete(f.sessions, telegramID)
	if !ok {
		return
	}
	edit := tgbotapi.NewEditMessageReplyMarkup(
		session.chatID,
		session.messageID,
		tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}},
	)
	if _, err := bot.Request(edit); err != nil {
		log.Printf("guide clear: %v", err)
	}
}

func (f *guideFlow) start(bot *tgbotapi.BotAPI, message *tgbotapi.Message) {
	telegramID, chatID := message.From.ID, message.Chat.ID
	f.clear(bot, telegramID)
	now := time.Now()
	for id, session := range f.sessions {
		if now.After(session.expiresAt) {
			delete(f.sessions, id)
		}
	}
	file, err := guideImage(guideCoverPage)
	if err != nil {
		log.Printf("guide image: %v", err)
		moneyReply(bot, chatID, "Не удалось открыть гайд. Попробуйте позже.", mainKeyboard())
		return
	}
	photo := tgbotapi.NewPhoto(chatID, file)
	photo.Caption = guideCaption(guideCoverPage)
	photo.ReplyMarkup = guideKeyboard(guideCoverPage)
	sent, err := bot.Send(photo)
	if err != nil {
		log.Printf("guide send: %v", err)
		moneyReply(bot, chatID, "Не удалось открыть гайд. Попробуйте позже.", mainKeyboard())
		return
	}
	f.sessions[telegramID] = guideSession{
		chatID:    chatID,
		messageID: sent.MessageID,
		page:      guideCoverPage,
		expiresAt: now.Add(guideSessionTTL),
	}
}

func (f *guideFlow) handleCallback(bot *tgbotapi.BotAPI, query *tgbotapi.CallbackQuery) {
	if query.From == nil || query.Message == nil || query.Message.Chat == nil || query.Message.Chat.Type != "private" {
		return
	}
	telegramID := query.From.ID
	session, ok := f.sessions[telegramID]
	if !ok || time.Now().After(session.expiresAt) ||
		session.chatID != query.Message.Chat.ID || session.messageID != query.Message.MessageID {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Гайд устарел. Откройте его заново."))
		return
	}

	if query.Data == "guide:menu" {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
		f.clear(bot, telegramID)
		sendPremiumMenu(bot, session.chatID, "settings")
		return
	}

	page, ok := parseGuidePage(query.Data)
	if !ok {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Раздел не найден."))
		return
	}
	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
	if page == session.page {
		return
	}
	file, err := guideImage(page)
	if err != nil {
		log.Printf("guide image: %v", err)
		moneyReply(bot, session.chatID, "Не удалось загрузить раздел. Попробуйте ещё раз.", nil)
		return
	}

	// Редактируем фото, подпись и кнопки в одном сообщении.
	media := tgbotapi.NewInputMediaPhoto(file)
	media.Caption = guideCaption(page)
	keyboard := guideKeyboard(page)
	edit := tgbotapi.EditMessageMediaConfig{
		BaseEdit: tgbotapi.BaseEdit{
			ChatID:      session.chatID,
			MessageID:   session.messageID,
			ReplyMarkup: &keyboard,
		},
		Media: media,
	}
	if _, err := bot.Request(edit); err != nil {
		log.Printf("guide edit: %v", err)
		moneyReply(bot, session.chatID, "Не удалось переключить страницу. Попробуйте ещё раз.", nil)
		return
	}
	session.page = page
	session.expiresAt = time.Now().Add(guideSessionTTL)
	f.sessions[telegramID] = session
}
