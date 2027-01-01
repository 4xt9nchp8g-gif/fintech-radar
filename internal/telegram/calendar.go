package telegram

import (
	"fintech-radar/internal/userclock"
	"strconv"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

var russianMonths = []string{
	"Январь", "Февраль", "Март",
	"Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь",
	"Октябрь", "Ноябрь", "Декабрь",
}

// incomeToday returns the user's civil date, represented as a SQL DATE.
func incomeToday(zones ...*time.Location) time.Time {
	var loc *time.Location
	if len(zones) > 0 {
		loc = zones[0]
	}
	return userclock.Date(time.Now(), loc)
}

// incomeMonth возвращает первый день указанного месяца.
func incomeMonth(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// Старый календарь дохода сохраняет прежний интерфейс и правила.
func calendarKeyboard(month time.Time) tgbotapi.InlineKeyboardMarkup {
	return calendarKeyboardFor(month, "income", false)
}

// Общий календарь используется доходом и обязательствами.
// prefix определяет обработчик callback; allowToday разрешает текущий день.
func calendarKeyboardFor(
	month time.Time,
	prefix string,
	allowToday bool,
	dates ...time.Time,
) tgbotapi.InlineKeyboardMarkup {
	month = incomeMonth(month)
	today := incomeToday()
	if len(dates) > 0 {
		today = dates[0]
	}
	noop := prefix + ":noop"
	monthTitle := russianMonths[int(month.Month())-1] + " " + strconv.Itoa(month.Year())
	previousMonth := month.AddDate(0, -1, 0)
	nextMonth := month.AddDate(0, 1, 0)
	previousData := prefix + ":month:" + previousMonth.Format("2006-01")
	if previousMonth.Before(incomeMonth(today)) {
		previousData = noop
	}

	rows := [][]tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("‹", previousData),
			tgbotapi.NewInlineKeyboardButtonData(monthTitle, noop),
			tgbotapi.NewInlineKeyboardButtonData("›", prefix+":month:"+nextMonth.Format("2006-01")),
		),
	}
	var weekdayRow []tgbotapi.InlineKeyboardButton
	for _, day := range []string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"} {
		weekdayRow = append(weekdayRow, tgbotapi.NewInlineKeyboardButtonData(day, noop))
	}
	rows = append(rows, weekdayRow)

	daysInMonth := month.AddDate(0, 1, -1).Day()
	offset := (int(month.Weekday()) + 6) % 7
	var row []tgbotapi.InlineKeyboardButton
	for i := 0; i < offset; i++ {
		row = append(row, tgbotapi.NewInlineKeyboardButtonData("·", noop))
	}

	for day := 1; day <= daysInMonth; day++ {
		date := time.Date(month.Year(), month.Month(), day, 0, 0, 0, 0, time.UTC)
		label := strconv.Itoa(day)
		callback := prefix + ":date:" + date.Format(time.DateOnly)
		if date.Before(today) || (!allowToday && date.Equal(today)) {
			label = "·"
			callback = noop
		}
		row = append(row, tgbotapi.NewInlineKeyboardButtonData(label, callback))
		if len(row) == 7 {
			rows = append(rows, row)
			row = nil
		}
	}

	if len(row) > 0 {
		for len(row) < 7 {
			row = append(row, tgbotapi.NewInlineKeyboardButtonData("·", noop))
		}
		rows = append(rows, row)
	}
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", prefix+":cancel"),
	))
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}
