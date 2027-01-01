package telegram

import (
	"fintech-radar/internal/storage"
	"fmt"
	"image/color"
	"time"
)

type financeListRow struct {
	categoryID string
	title      string
	amount     string
	period     string
	date       string
	warning    bool
}

type financeListSummary struct {
	today time.Time
	label string
	value string
}

func renderFinanceListCard(
	title string,
	emptyMessage string,
	items []financeListRow,
	page, pages int,
	isIncome bool,
	summary financeListSummary,
) ([]byte, error) {

	const width = 900
	const rowHeight = 154
	height := 230 + max(1, len(items))*rowHeight + 75
	if summary.label != "" {
		height += 140
	}
	c, err := newPremiumListCanvas(width, height)
	if err != nil {
		return nil, err
	}
	assets, err := getStatusAssets()
	if err != nil {
		return nil, err
	}
	amountInk := color.Color(operationRed)
	if isIncome {
		amountInk = operationMint
	}

	c.line(c.normal, "FINTECH RADAR", 64, 82, 30, 772, operationGold, false)
	c.line(c.italic, title, 64, 162, 53, 772, operationCream, false)
	premiumRule(c.image, 64, 836, 190)
	if len(items) == 0 {
		c.line(c.normal, emptyMessage, 64, 264, 33, 772, operationMuted, false)
	}
	for i, item := range items {
		y := 218 + i*rowHeight
		cat := categoryForStored(item.categoryID, item.title)
		drawCategoryAvatar(c.image, cat, 60, y+9, 105)
		c.line(assets.bold, fmt.Sprintf("%d. %s", i+1, historyLabel(item.title, 40)), 180, y+43, 36, 340, operationCream, false)
		if c.err == nil {
			c.err = drawStatusLine(c.image, c.serif, item.amount, 836, y+43, 38, 306, true, amountInk)
		}
		c.line(c.normal, item.period, 180, y+83, 28, 650, operationMuted, false)
		dateInk := color.Color(operationMuted)
		if item.warning {
			dateInk = operationGold
		}
		c.line(c.normal, item.date, 180, y+120, 27, 650, dateInk, false)
		if i+1 < len(items) {
			premiumRule(c.image, 64, 836, y+141)
		}
	}
	if summary.label != "" {
		y := 230 + max(1, len(items))*rowHeight
		premiumRule(c.image, 64, 836, y)
		c.line(c.normal, summary.label, 64, y+43, 30, 772, operationCream, false)
		summaryInk := color.Color(operationGold)
		if isIncome {
			summaryInk = operationMint
		}
		c.line(c.serif, summary.value, 64, y+104, 54, 772, summaryInk, false)
	}
	c.line(c.normal, fmt.Sprintf("Страница %d из %d", page+1, pages), 64, height-48, 27, 772, operationMuted, false)
	return c.png()
}

// A saved schedule is not a recorded transaction. Its card deliberately does
// not show a balance delta or claim that money has already moved.
func renderSchedulePreview(heading, title, period, date, notice string, amount int64, isIncome bool, categoryIDs ...string) ([]byte, error) {
	c, err := newPremiumListCanvas(900, 650)
	if err != nil {
		return nil, err
	}
	amountInk := color.Color(operationRed)
	if isIncome {
		amountInk = operationMint
	}
	var id string
	if len(categoryIDs) > 0 {
		id = categoryIDs[0]
	}
	cat := categoryForStored(id, title)
	c.line(c.normal, "FINTECH RADAR", 64, 82, 31, 772, operationGold, false)
	c.line(c.italic, heading, 64, 158, 53, 772, operationCream, false)
	drawCategoryAvatar(c.image, cat, 60, 205, 135)
	c.line(c.normal, historyLabel(title, 46), 220, 237, 42, 610, operationCream, false)
	c.line(c.normal, scheduleCategoryLabel(cat, isIncome), 220, 275, 26, 610, operationMuted, false)
	c.line(c.serif, formatMoney(amount), 220, 326, 59, 610, amountInk, false)
	premiumRule(c.image, 64, 836, 372)
	c.line(c.normal, "Периодичность", 64, 421, 29, 770, operationMuted, false)
	if c.err == nil {
		c.err = drawStatusLine(c.image, c.normal, period, 836, 421, 30, 505, true, operationCream)
	}
	premiumRule(c.image, 64, 836, 448)
	c.line(c.normal, "Следующая дата", 64, 491, 29, 770, operationMuted, false)
	if c.err == nil {
		c.err = drawStatusLine(c.image, c.serif, date, 836, 491, 32, 390, true, operationCream)
	}
	premiumRule(c.image, 64, 836, 520)
	c.line(c.normal, notice, 64, 575, 28, 772, operationMuted, false)
	return c.png()
}

func schedulePreviewPicture(heading, title, period, date, notice string, amount int64, isIncome bool, categoryIDs ...string) []byte {
	picture, err := renderSchedulePreview(heading, title, period, date, notice, amount, isIncome, categoryIDs...)
	if err != nil {
		return nil
	}
	return picture
}

func renderObligationsCard(
	items []storage.Obligation,
	page, pages int,
	summary financeListSummary,
) ([]byte, error) {

	rows := make([]financeListRow, 0, len(items))
	today := incomeToday()
	if !summary.today.IsZero() {
		today = summary.today
	}

	for _, item := range items {
		overdue := item.DueDate.Time.Before(today)

		date := "Дата платежа: " +
			item.DueDate.Time.Format("02.01.2006")

		if overdue {
			date += " · Просрочено"
		}

		rows = append(rows, financeListRow{
			title:      oblTitle(item.Title),
			categoryID: categoryForStored(item.CategoryID, item.Title).id,
			amount:     formatMoney(item.AmountCents),
			period:     oblPeriod(item),
			date:       date,
			warning:    overdue,
		})
	}

	return renderFinanceListCard(
		"Обязательства и подписки",
		"Неоплаченных платежей пока нет",
		rows, page, pages, false, summary,
	)
}
