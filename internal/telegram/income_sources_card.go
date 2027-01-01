package telegram

import (
	"fintech-radar/internal/storage"
	"fmt"
)

func renderIncomeSourcesCard(
	items []storage.IncomeSource,
	page, pages int,
	summaries ...financeListSummary,
) ([]byte, error) {

	if len(items) > incomeSourcesPageSize {
		return nil, fmt.Errorf("too many sources on page")
	}

	rows := make([]financeListRow, 0, len(items))
	today := incomeToday()
	if len(summaries) > 0 && !summaries[0].today.IsZero() {
		today = summaries[0].today
	}

	for _, item := range items {
		due := !item.NextIncomeDate.Time.After(today)

		date := "Следующая дата: " +
			item.NextIncomeDate.Time.Format("02.01.2006")

		if due {
			date += " · Требует подтверждения"
		}

		rows = append(rows, financeListRow{
			title:      incLabel(item.Title),
			categoryID: categoryForStored(item.CategoryID, item.Title).id,
			amount:     formatMoney(item.AmountCents),
			period:     incomeSourcePeriod(item),
			date:       date,
			warning:    due,
		})
	}

	var summary financeListSummary

	if len(summaries) > 0 {
		summary = summaries[0]
	}

	return renderFinanceListCard(
		"Мои источники дохода",
		"Нет активных источников дохода",
		rows, page, pages, true, summary,
	)
}
