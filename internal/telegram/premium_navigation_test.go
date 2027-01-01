package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestPremiumInlineKeyboardRoutes(t *testing.T) {
	for section, want := range map[string]int{"main": 6, "welcome": 6, "operations": 4, "settings": 4} {
		count := 0
		for _, row := range premiumInlineKeyboard(section).InlineKeyboard {
			for _, button := range row {
				count++
				if button.CallbackData == nil || len(*button.CallbackData) > 64 {
					t.Fatal("invalid callback")
				}
				label, ok := premiumNavLabel(section, *button.CallbackData)
				if !ok || label != button.Text {
					t.Fatal("unmapped action")
				}
				command := menuCommand(&tgbotapi.Message{Text: label})
				if command != strings.TrimPrefix(*button.CallbackData, "nav:") {
					t.Fatalf("wrong route %s", command)
				}
			}
		}
		if count != want {
			t.Fatalf("%s: got %d buttons", section, count)
		}
	}
	if _, ok := premiumNavLabel("main", "nav:expense"); ok {
		t.Fatal("expense not in main")
	}
	if _, ok := premiumNavLabel("settings", "nav:deletehome"); ok {
		t.Fatal("destructive action not in settings")
	}
}

func TestPremiumNavigationRegistry(t *testing.T) {
	r := premiumNavRegistry{sessions: make(map[premiumNavKey]premiumNavSession)}
	key := premiumNavKey{chatID: 42}
	other := premiumNavKey{chatID: 43}
	now := time.Now()
	r.remember(key, premiumNavSession{11, "main", now.Add(time.Minute)}, now)
	r.remember(key, premiumNavSession{12, "settings", now.Add(time.Minute)}, now)
	for _, v := range []struct {
		k    premiumNavKey
		id   int
		data string
	}{{key, 11, "nav:status"}, {other, 12, "nav:guide"}, {key, 12, "nav:expense"}} {
		if _, ok := r.consume(v.k, v.id, v.data, now); ok {
			t.Fatal("unauthorized or old navigation accepted")
		}
	}
	if label, ok := r.consume(key, 12, "nav:guide", now); !ok || label != buttonGuide {
		t.Fatal("valid action rejected")
	}
	if _, ok := r.consume(key, 12, "nav:guide", now); ok {
		t.Fatal("duplicate callback accepted")
	}
	r.remember(key, premiumNavSession{13, "main", now.Add(time.Second)}, now)
	if _, ok := r.consume(key, 13, "nav:status", now.Add(time.Second)); ok {
		t.Fatal("expired callback accepted")
	}
}

func TestPremiumInlineNavigationHTTP(t *testing.T) {
	var photoCount, removeCount, editCount, answerCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":100,"is_bot":true,"first_name":"test"}}`)
		case "sendMessage":
			removeCount.Add(1)
			_ = r.ParseForm()
			var markup struct {
				RemoveKeyboard bool `json:"remove_keyboard"`
			}
			if err := json.Unmarshal([]byte(r.FormValue("reply_markup")), &markup); err != nil || !markup.RemoveKeyboard {
				t.Error("legacy keyboard was not removed")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":50,"date":1,"chat":{"id":42,"type":"private"}}}`)
		case "sendPhoto":
			photoCount.Add(1)
			_ = r.ParseMultipartForm(2 << 20)
			var markup tgbotapi.InlineKeyboardMarkup
			if err := json.Unmarshal([]byte(r.FormValue("reply_markup")), &markup); err != nil || len(markup.InlineKeyboard) != 3 {
				t.Error("photo has no inline menu")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":51,"date":1,"chat":{"id":42,"type":"private"}}}`)
		case "editMessageReplyMarkup":
			editCount.Add(1)
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		case "answerCallbackQuery":
			answerCount.Add(1)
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
	sendPremiumMenu(bot, 42, "main")
	q := &tgbotapi.CallbackQuery{ID: "test", From: &tgbotapi.User{ID: 42}, Message: &tgbotapi.Message{MessageID: 51, Chat: &tgbotapi.Chat{ID: 42, Type: "private"}}, Data: "nav:operations"}
	msg := acceptPremiumNavigation(bot, q)
	if msg == nil || msg.From.ID != 42 || menuCommand(msg) != "operations" {
		t.Fatal("wrong callback dispatch")
	}
	if acceptPremiumNavigation(bot, q) != nil {
		t.Fatal("replayed callback accepted")
	}
	if photoCount.Load() != 1 || removeCount.Load() != 1 || editCount.Load() != 1 || answerCount.Load() != 2 {
		t.Fatalf("unexpected requests: photo=%d remove=%d edit=%d answers=%d", photoCount.Load(), removeCount.Load(), editCount.Load(), answerCount.Load())
	}
}
