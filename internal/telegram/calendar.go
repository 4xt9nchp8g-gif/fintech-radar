package telegram

import (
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

// incomeToday возвращает начало текущего дня в UTC.
func incomeToday() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour)
}

// incomeMonth возвращает первый день указанного месяца.
func incomeMonth(date time.Time) time.Time {
	return time.Date(
		date.Year(),
		date.Month(),
		1, 0, 0, 0, 0,
		time.UTC,
	)
}

// calendarKeyboard формирует интерактивный календарь.
func calendarKeyboard(month time.Time) tgbotapi.InlineKeyboardMarkup {
	month = incomeMonth(month)
	today := incomeToday()

	monthTitle := russianMonths[int(month.Month())-1] +
		" " + strconv.Itoa(month.Year())

	previousMonth := month.AddDate(0, -1, 0)
	nextMonth := month.AddDate(0, 1, 0)

	previousData := "income:month:" +
		previousMonth.Format("2006-01")

	// Не позволяем переключаться на прошедшие месяцы.
	if previousMonth.Before(incomeMonth(today)) {
		previousData = "income:noop"
	}

	rows := [][]tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				"‹",
				previousData,
			),
			tgbotapi.NewInlineKeyboardButtonData(
				monthTitle,
				"income:noop",
			),
			tgbotapi.NewInlineKeyboardButtonData(
				"›",
				"income:month:"+nextMonth.Format("2006-01"),
			),
		),
	}

	// Заголовки дней недели.
	weekdays := []string{
		"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс",
	}

	var weekdayRow []tgbotapi.InlineKeyboardButton

	for _, day := range weekdays {
		weekdayRow = append(
			weekdayRow,
			tgbotapi.NewInlineKeyboardButtonData(
				day, "income:noop",
			),
		)
	}

	rows = append(rows, weekdayRow)

	// Количество дней в выбранном месяце.
	daysInMonth := month.AddDate(0, 1, -1).Day()

	// Смещение для начала недели с понедельника.
	offset := (int(month.Weekday()) + 6) % 7

	var row []tgbotapi.InlineKeyboardButton

	for i := 0; i < offset; i++ {
		row = append(
			row,
			tgbotapi.NewInlineKeyboardButtonData(
				"·", "income:noop",
			),
		)
	}

	for day := 1; day <= daysInMonth; day++ {
		date := time.Date(
			month.Year(),
			month.Month(),
			day,
			0, 0, 0, 0,
			time.UTC,
		)

		label := strconv.Itoa(day)

		callback := "income:date:" +
			date.Format(time.DateOnly)

		// Прошедшие даты и сегодняшний день недоступны.
		if !date.After(today) {
			label = "·"
			callback = "income:noop"
		}

		row = append(
			row,
			tgbotapi.NewInlineKeyboardButtonData(
				label,
				callback,
			),
		)

		if len(row) == 7 {
			rows = append(rows, row)
			row = nil
		}
	}

	if len(row) > 0 {
		for len(row) < 7 {
			row = append(
				row,
				tgbotapi.NewInlineKeyboardButtonData(
					"·", "income:noop",
				),
			)
		}

		rows = append(rows, row)
	}

	rows = append(
		rows,
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				"❌ Отмена",
				"income:cancel",
			),
		),
	)

	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}
