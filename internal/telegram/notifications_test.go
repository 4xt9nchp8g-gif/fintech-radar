package telegram

import (
	"bytes"
	"fintech-radar/internal/notification"
	"image/png"
	"testing"
	"time"
)

func TestNotificationCallback(t *testing.T) {
	r := notification.Reminder{ID: 9223372036854775807, Token: "0123456789abcdef"}
	button := pushButton("ok", "amount", r)
	if button.CallbackData == nil || len(*button.CallbackData) > 64 {
		t.Fatal("invalid callback size")
	}
	a, id, token, ok := parsePush(*button.CallbackData)
	if !ok || a != "amount" || id != r.ID || token != r.Token {
		t.Fatal("callback mismatch")
	}
	for _, data := range []string{"push:delete:1:0123456789abcdef", "push:open:0:0123456789abcdef", "push:open:1:wrong", "push:open:1:abcdefghijklmnop"} {
		if _, _, _, ok := parsePush(data); ok {
			t.Fatalf("accepted %q", data)
		}
	}
}

func TestNotificationCard(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, notification.Moscow)
	for _, kind := range []string{"income", "expense"} {
		r := notification.Reminder{Kind: kind, Title: "Основной доход", Amount: 150000, CategoryID: "salary", Date: now.AddDate(0, 0, 1)}
		pic, err := reminderPicture(r, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := png.Decode(bytes.NewReader(pic)); err != nil {
			t.Fatal(err)
		}
	}
}
