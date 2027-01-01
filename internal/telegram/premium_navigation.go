package telegram

import (
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const premiumNavTTL = 30 * time.Minute

type premiumNavAction struct {
	label   string
	command string
}

// One catalog drives both the displayed buttons and the callback allowlist.
func premiumNavRows(section string) [][]premiumNavAction {
	switch section {
	case "status_obligations":
		return [][]premiumNavAction{
			{{buttonObligations, "obligations"}},
			{{buttonBack, "menu"}},
		}
	case "status_income":
		return [][]premiumNavAction{
			{{buttonIncome, "income"}},
			{{buttonBack, "menu"}},
		}
	case "status_normal":
		return [][]premiumNavAction{
			{{buttonBack, "menu"}},
		}
	case "obligation_shortfall":
		return [][]premiumNavAction{
			{{buttonDeposit, "deposit"}},
			{{buttonCancel, "cancel"}},
		}
	case "operations":
		return [][]premiumNavAction{
			{{buttonDeposit, "deposit"}, {buttonExpense, "expense"}},
			{{buttonHistory, "history"}, {buttonBack, "menu"}},
		}
	case "settings":
		return [][]premiumNavAction{
			{{buttonHome, "homemenu"}},
			{{buttonNotifications, "notifications"}},
			{{buttonGuide, "guide"}},
			{{buttonBack, "menu"}},
		}
	case "main", "welcome":
		return [][]premiumNavAction{
			{{buttonStatus, "status"}, {buttonOperations, "operations"}},
			{{buttonIncome, "income"}, {buttonObligations, "obligations"}},
			{{buttonSuggestions, "searchmenu"}, {buttonSettings, "settings"}},
		}
	default:
		return nil
	}
}

func premiumInlineKeyboard(section string) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton
	for _, row := range premiumNavRows(section) {
		var buttons []tgbotapi.InlineKeyboardButton
		for _, item := range row {
			buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonData(item.label, "nav:"+item.command))
		}
		rows = append(rows, buttons)
	}
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func premiumNavLabel(section, data string) (string, bool) {
	for _, row := range premiumNavRows(section) {
		for _, item := range row {
			if data == "nav:"+item.command {
				return item.label, true
			}
		}
	}
	return "", false
}

type premiumNavKey struct {
	bot    *tgbotapi.BotAPI
	chatID int64
}
type premiumNavSession struct {
	messageID int
	section   string
	expiresAt time.Time
}
type premiumNavRegistry struct {
	mu       sync.Mutex
	sessions map[premiumNavKey]premiumNavSession
}

var premiumNav = premiumNavRegistry{sessions: make(map[premiumNavKey]premiumNavSession)}

func (r *premiumNavRegistry) remember(key premiumNavKey, session premiumNavSession, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, s := range r.sessions {
		if !now.Before(s.expiresAt) {
			delete(r.sessions, k)
		}
	}
	r.sessions[key] = session
}
func (r *premiumNavRegistry) remove(key premiumNavKey) (premiumNavSession, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[key]
	delete(r.sessions, key)
	return s, ok
}

// Consume only the exact current message and action. Repeated/stale callbacks
// cannot start a second dialog. Never trust a label supplied by the client.
func (r *premiumNavRegistry) consume(key premiumNavKey, msgID int, data string, now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[key]
	if !ok || s.messageID != msgID {
		return "", false
	}
	if !now.Before(s.expiresAt) {
		delete(r.sessions, key)
		return "", false
	}
	label, ok := premiumNavLabel(s.section, data)
	if !ok {
		return "", false
	}
	delete(r.sessions, key)
	return label, true
}

func removePremiumNavButtons(bot *tgbotapi.BotAPI, chatID int64, msgID int) {
	edit := tgbotapi.NewEditMessageReplyMarkup(chatID, msgID, tgbotapi.InlineKeyboardMarkup{InlineKeyboard: [][]tgbotapi.InlineKeyboardButton{}})
	_, _ = bot.Request(edit)
}
func clearPremiumNavigation(bot *tgbotapi.BotAPI, chatID int64) {
	if session, ok := premiumNav.remove(premiumNavKey{bot, chatID}); ok {
		removePremiumNavButtons(bot, chatID, session.messageID)
	}
}

// Recovery is deliberately stateless: it can only navigate, never mutate money.
func menuRecoveryKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("🏠 Открыть главное меню", "nav:recover"),
	))
}

func sendMenuRecovery(bot *tgbotapi.BotAPI, chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = menuRecoveryKeyboard()
	_, _ = bot.Send(msg)
}

func privateNavQuery(query *tgbotapi.CallbackQuery) bool {
	return query != nil && query.From != nil && query.Message != nil && query.Message.Chat != nil &&
		query.Message.Chat.Type == "private" && query.From.ID == query.Message.Chat.ID
}

func acceptPremiumNavigation(bot *tgbotapi.BotAPI, query *tgbotapi.CallbackQuery) *tgbotapi.Message {
	if query == nil {
		return nil
	}
	if query.From == nil || query.Message == nil || query.Message.Chat == nil ||
		query.Message.Chat.Type != "private" || query.Message.Chat.ID != query.From.ID ||
		!strings.HasPrefix(query.Data, "nav:") {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Недоступно."))
		return nil
	}
	chatID := query.Message.Chat.ID
	if query.Data == "nav:recover" {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
		removePremiumNavButtons(bot, chatID, query.Message.MessageID)
		return &tgbotapi.Message{From: query.From, Chat: query.Message.Chat, Text: buttonBack}
	}
	label, ok := premiumNav.consume(premiumNavKey{bot, chatID}, query.Message.MessageID, query.Data, time.Now())
	if !ok {
		_, _ = bot.Request(tgbotapi.NewCallback(query.ID, "Меню устарело. Откройте актуальное меню."))
		return nil
	}
	_, _ = bot.Request(tgbotapi.NewCallback(query.ID, ""))
	removePremiumNavButtons(bot, chatID, query.Message.MessageID)
	// An internal navigation event uses the actual clicker's identity and a
	// server-selected label, not the bot-authored message or arbitrary data.
	return &tgbotapi.Message{From: query.From, Chat: query.Message.Chat, Text: label}
}
