package telegram

import (
	"fintech-radar/internal/notification"
	"fintech-radar/internal/userclock"
	"testing"
	"time"
)

func TestCalendarAndReminderAgreeOnLocalDate(t *testing.T) {
	now := time.Date(2026, 12, 30, 21, 30, 0, 0, time.UTC)
	scheduled := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, heading string
		day30         bool
	}{
		{"Europe/Moscow", "День дохода", false},
		{"Europe/Helsinki", "Завтра ожидается доход", true},
	} {
		loc, err := userclock.Load(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		today := userclock.Date(now, loc)
		kb := calendarKeyboardFor(today, "inc", true, today)
		found := false
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				if b.CallbackData != nil && *b.CallbackData == "inc:date:2026-12-30" {
					found = true
				}
			}
		}
		if found != tc.day30 {
			t.Fatalf("%s: wrong calendar", tc.name)
		}
		r := notification.Reminder{Kind: "income", Date: scheduled, Timezone: tc.name}
		if got := reminderHeading(r, now); got != tc.heading {
			t.Fatalf("%s: %s", tc.name, got)
		}
	}
}
