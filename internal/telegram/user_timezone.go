package telegram

import (
	"context"
	"fintech-radar/internal/notification"
	"fintech-radar/internal/userclock"
	"fmt"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"strings"
	"time"
)

type timezoneSession struct {
	messageID int
	expires   time.Time
	custom    bool
}

type timezoneFlow struct {
	store    notification.Store
	sessions map[int64]timezoneSession
}

func (f *timezoneFlow) clear(bot *tgbotapi.BotAPI, id int64) {
	if s, ok := f.sessions[id]; ok {
		delete(f.sessions, id)
		removePremiumNavButtons(bot, id, s.messageID)
	}
}

func (f *timezoneFlow) open(ctx context.Context, bot *tgbotapi.BotAPI, id int64) {
	f.clear(bot, id)
	db, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name, err := f.store.Timezone(db, id)
	if err != nil {
		sendMenuRecovery(bot, id, "Не удалось открыть часовой пояс. Проверьте /start.")
		return
	}
	loc, err := userclock.Load(name)
	if err != nil {
		sendMenuRecovery(bot, id, "Не удалось прочитать часовой пояс.")
		return
	}
	btn := func(label, zone string) tgbotapi.InlineKeyboardButton {
		return tgbotapi.NewInlineKeyboardButtonData(label, "tz:set:"+zone)
	}
	row := tgbotapi.NewInlineKeyboardRow
	msg := tgbotapi.NewMessage(id, fmt.Sprintf("🌍 Часовой пояс\n\nТекущий: %s\nМестное время: %s\n\nКалендарь и уведомления в 09:00 используют этот пояс. Выберите свой город или введите другой пояс.", name, time.Now().In(loc).Format("02.01.2006 15:04")))
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		row(btn("Москва", "Europe/Moscow"), btn("Калининград", "Europe/Kaliningrad")),
		row(btn("Самара", "Europe/Samara"), btn("Екатеринбург", "Asia/Yekaterinburg")),
		row(btn("Омск", "Asia/Omsk"), btn("Новосибирск", "Asia/Novosibirsk")),
		row(btn("Красноярск", "Asia/Krasnoyarsk"), btn("Иркутск", "Asia/Irkutsk")),
		row(btn("Якутск", "Asia/Yakutsk"), btn("Владивосток", "Asia/Vladivostok")),
		row(btn("Магадан", "Asia/Magadan"), btn("Камчатка", "Asia/Kamchatka")),
		row(btn("Хельсинки", "Europe/Helsinki"), btn("Париж", "Europe/Paris")),
		row(tgbotapi.NewInlineKeyboardButtonData("✏️ Другой часовой пояс", "tz:custom")),
		row(tgbotapi.NewInlineKeyboardButtonData("⬅️ Уведомления", "tz:back"), tgbotapi.NewInlineKeyboardButtonData("Главное меню", "tz:exit")),
	)
	sent, err := bot.Send(msg)
	if err == nil {
		f.sessions[id] = timezoneSession{messageID: sent.MessageID, expires: time.Now().Add(15 * time.Minute)}
	}
}

func (f *timezoneFlow) save(ctx context.Context, bot *tgbotapi.BotAPI, id int64, name string) bool {
	loc, err := userclock.Load(name)
	if err != nil {
		pushText(bot, id, "Неизвестный часовой пояс. Например: Europe/Moscow, Asia/Almaty, Europe/London. Попробуйте ещё раз или /menu.")
		return false
	}
	db, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = f.store.SetTimezone(db, id, name); err != nil {
		pushText(bot, id, "Не удалось сохранить часовой пояс. Попробуйте ещё раз.")
		return false
	}
	f.clear(bot, id)
	sendMenuRecovery(bot, id, fmt.Sprintf("✅ Часовой пояс сохранён: %s\nМестное время: %s\nКалендарь и ежедневные напоминания обновлены.", name, time.Now().In(loc).Format("02.01.2006 15:04")))
	return true
}

func (f *timezoneFlow) callback(ctx context.Context, bot *tgbotapi.BotAPI, q *tgbotapi.CallbackQuery, closeDialogs func(int64), notices *notificationFlow) {
	if !privateNavQuery(q) {
		_, _ = bot.Request(tgbotapi.NewCallback(q.ID, "Недоступно."))
		return
	}
	id := q.From.ID
	_, _ = bot.Request(tgbotapi.NewCallback(q.ID, ""))
	if q.Data == "tz:open" {
		closeDialogs(id)
		notices.clear(bot, id)
		removePremiumNavButtons(bot, id, q.Message.MessageID)
		f.open(ctx, bot, id)
		return
	}
	s, ok := f.sessions[id]
	if !ok || s.messageID != q.Message.MessageID || time.Now().After(s.expires) {
		sendMenuRecovery(bot, id, "Меню часового пояса устарело.")
		return
	}
	switch {
	case q.Data == "tz:back":
		f.clear(bot, id)
		notices.settings(ctx, bot, id)
	case q.Data == "tz:exit":
		f.clear(bot, id)
		sendPremiumMenu(bot, id, "main")
	case q.Data == "tz:custom":
		s.custom = true
		s.expires = time.Now().Add(15 * time.Minute)
		f.sessions[id] = s
		pushText(bot, id, "Введите название часового пояса (IANA), например Europe/London, Asia/Almaty или America/New_York. /menu — отмена.")
	case strings.HasPrefix(q.Data, "tz:set:"):
		f.save(ctx, bot, id, strings.TrimPrefix(q.Data, "tz:set:"))
	}
}

func (f *timezoneFlow) message(ctx context.Context, bot *tgbotapi.BotAPI, m *tgbotapi.Message, command string) bool {
	id := m.From.ID
	s, ok := f.sessions[id]
	if !ok {
		return false
	}
	if command != "" {
		f.clear(bot, id)
		return false
	}
	if !s.custom {
		return false
	}
	if time.Now().After(s.expires) {
		f.clear(bot, id)
		sendMenuRecovery(bot, id, "Время ввода истекло. Откройте /timezone.")
		return true
	}
	f.save(ctx, bot, id, strings.TrimSpace(m.Text))
	return true
}
