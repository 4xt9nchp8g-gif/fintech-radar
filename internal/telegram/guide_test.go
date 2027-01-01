package telegram

import (
	"bytes"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestGuidePages(t *testing.T) {
	if len(guidePages) != 7 {
		t.Fatalf("ожидали 7 разделов, получили %d", len(guidePages))
	}
	for page := guideCoverPage; page < len(guidePages); page++ {
		file, err := guideImage(page)
		if err != nil {
			t.Fatalf("страница %d: %v", page, err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(file.Bytes))
		if err != nil || cfg.Width != 960 || cfg.Height != 360 {
			t.Fatalf("страница %d: неверное изображение: %v (%+v)", page, err, cfg)
		}
		if n := len(utf16.Encode([]rune(guideCaption(page)))); n == 0 || n > 1024 {
			t.Fatalf("страница %d: длина подписи %d", page, n)
		}
		for _, row := range guideKeyboard(page).InlineKeyboard {
			for _, button := range row {
				if button.CallbackData == nil || len(*button.CallbackData) > 64 {
					t.Fatalf("страница %d: некорректная callback-кнопка", page)
				}
				if *button.CallbackData != "guide:menu" {
					if _, ok := parseGuidePage(*button.CallbackData); !ok {
						t.Fatalf("неверный маршрут: %s", *button.CallbackData)
					}
				}
			}
		}
	}
}

func TestGuideInvalidPage(t *testing.T) {
	for _, value := range []string{"guide:p:-1", "guide:p:7", "guide:p:9999", "guide:p:text", "guide:other", "txn:confirm"} {
		if _, ok := parseGuidePage(value); ok {
			t.Errorf("неверный маршрут принят: %q", value)
		}
	}
	if page, ok := parseGuidePage("guide:cover"); !ok || page != guideCoverPage {
		t.Fatal("обложка не распознана")
	}
	if _, err := guideImage(99); err == nil {
		t.Fatal("ожидали ошибку несуществующей страницы")
	}
}

func TestGuideMenuCommands(t *testing.T) {
	for label, want := range map[string]string{
		buttonGuide:      "guide",
		buttonOperations: "operations",
		buttonDeposit:    "deposit",
		buttonExpense:    "expense",
		buttonHistory:    "history",
		buttonBack:       "menu",
	} {
		if got := menuCommand(&tgbotapi.Message{Text: label}); got != want {
			t.Errorf("%s: получили %s, ожидали %s", label, got, want)
		}
	}
	main := mainKeyboard()
	if len(main.Keyboard) != 3 {
		t.Fatalf("главное меню: ожидали 3 ряда, получили %d", len(main.Keyboard))
	}
	for _, row := range main.Keyboard {
		for _, button := range row {
			if button.Text == buttonDeposit || button.Text == buttonExpense || button.Text == buttonHistory {
				t.Fatalf("операция осталась в главном меню: %s", button.Text)
			}
		}
	}
	if len(operationsKeyboard().Keyboard) != 2 {
		t.Fatal("в разделе операций ожидаются два ряда")
	}
}

// TestGuideNavigationHTTP проверяет запросы к Telegram на локальном HTTP-сервере.
// Настоящий BOT_TOKEN, PostgreSQL и Redis не требуются.
func TestGuideNavigationHTTP(t *testing.T) {
	var edits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":100,"is_bot":true,"first_name":"Test"}}`)
		case "sendPhoto":
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Errorf("sendPhoto multipart: %v", err)
			} else if len(r.MultipartForm.File) == 0 {
				t.Error("sendPhoto не содержит фото")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":50,"date":1,"chat":{"id":42,"type":"private"}}}`)
		case "answerCallbackQuery", "editMessageReplyMarkup":
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		case "editMessageMedia":
			edits.Add(1)
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Errorf("editMessageMedia multipart: %v", err)
			} else if len(r.MultipartForm.File) == 0 || !strings.Contains(r.FormValue("media"), "attach://") {
				t.Error("editMessageMedia не содержит прикреплённое фото")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":50,"date":1,"chat":{"id":42,"type":"private"}}}`)
		default:
			t.Errorf("неожиданный метод Telegram: %s", r.URL.Path)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"unexpected request"}`)
		}
	}))
	defer server.Close()

	bot, err := tgbotapi.NewBotAPIWithClient("test-token", server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	user := &tgbotapi.User{ID: 42, FirstName: "Test"}
	chat := &tgbotapi.Chat{ID: 42, Type: "private"}
	f := newGuideFlow()
	f.start(bot, &tgbotapi.Message{From: user, Chat: chat})
	session, ok := f.sessions[user.ID]
	if !ok || session.page != guideCoverPage {
		t.Fatal("обложка не открылась")
	}
	query := &tgbotapi.CallbackQuery{
		ID:      "test",
		From:    user,
		Message: &tgbotapi.Message{MessageID: session.messageID, Chat: chat},
		Data:    "guide:p:1",
	}
	f.handleCallback(bot, query)
	if edits.Load() != 1 || f.sessions[user.ID].page != 1 {
		t.Fatal("страница не переключилась")
	}
	f.handleCallback(bot, query)
	if edits.Load() != 1 {
		t.Fatal("повторная кнопка не должна редактировать ту же страницу")
	}
	f.clear(bot, user.ID)
	query.Data = "guide:p:2"
	f.handleCallback(bot, query)
	if edits.Load() != 1 {
		t.Fatal("устаревшая кнопка не должна менять страницу")
	}
}
