package userclock

import (
	"testing"
	"time"
)

func TestLocalDateAcrossMidnight(t *testing.T) {
	now := time.Date(2026, 12, 30, 21, 30, 0, 0, time.UTC)
	helsinki, err := Load("Europe/Helsinki")
	if err != nil {
		t.Fatal(err)
	}
	if got := Date(now, Default).Format(time.DateOnly); got != "2026-12-31" {
		t.Fatal(got)
	}
	if got := Date(now, helsinki).Format(time.DateOnly); got != "2026-12-30" {
		t.Fatal(got)
	}
}

func TestTomorrowAcrossDST(t *testing.T) {
	loc, err := Load("Europe/Helsinki")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 3, 27, 9, 0, 0, 0, loc)
	next := Tomorrow(now, loc)
	if next.Hour() != 9 || next.Day() != 28 || next.Sub(now) != 23*time.Hour {
		t.Fatal(next, next.Sub(now))
	}
}

func TestInvalidTimezones(t *testing.T) {
	for _, name := range []string{"", "Local", "UTC+3", "Europe/NoSuchCity"} {
		if _, err := Load(name); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}
