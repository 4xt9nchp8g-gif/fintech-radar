package telegram

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestRecoveryNavigationWithoutSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":100,"is_bot":true,"first_name":"test"}}`)
		case "answerCallbackQuery", "editMessageReplyMarkup":
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		default:
			t.Errorf("unexpected Telegram request: %s", r.URL.Path)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"unexpected"}`)
		}
	}))
	defer server.Close()
	bot, err := tgbotapi.NewBotAPIWithClient("test-token", server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	keyboard := menuRecoveryKeyboard()
	if len(keyboard.InlineKeyboard) != 1 || len(keyboard.InlineKeyboard[0]) != 1 {
		t.Fatal("missing recovery button")
	}
	button := keyboard.InlineKeyboard[0][0]
	if button.CallbackData == nil || *button.CallbackData != "nav:recover" {
		t.Fatal("wrong recovery route")
	}
	query := &tgbotapi.CallbackQuery{ID: "recovery", From: &tgbotapi.User{ID: 42},
		Message: &tgbotapi.Message{MessageID: 50, Chat: &tgbotapi.Chat{ID: 42, Type: "private"}}, Data: *button.CallbackData}
	// No menu session is installed, as after restarting the bot.
	msg := acceptPremiumNavigation(bot, query)
	if msg == nil || menuCommand(msg) != "menu" {
		t.Fatal("cannot recover after restart")
	}
	query.Data = "nav:expense"
	if acceptPremiumNavigation(bot, query) != nil {
		t.Fatal("stale financial menu accepted")
	}
	query.Data = "nav:recover"
	query.From.ID = 43
	if acceptPremiumNavigation(bot, query) != nil {
		t.Fatal("foreign chat accepted")
	}
}
