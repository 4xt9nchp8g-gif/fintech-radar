package telegram

import (
	"fintech-radar/internal/service"
	"fmt"
	"strings"
)

type resultCardDetail struct {
	Label string
	Value string
}

type transactionResultCardData struct {
	Heading  string
	Name     string
	Result   service.TransactionResult
	Details  []resultCardDetail
	Reversal bool
}

func renderTransactionResultCard(data transactionResultCardData) ([]byte, error) {
	result := data.Result
	if result.AlreadyApplied || !result.HasBalanceChange {
		return nil, fmt.Errorf("операция не изменила баланс")
	}
	if result.AmountCents <= 0 || (result.Type != "income" && result.Type != "expense") {
		return nil, fmt.Errorf("некорректная операция")
	}
	if len(data.Details) > 3 {
		return nil, fmt.Errorf("слишком много строк квитанции")
	}
	if err := loadOperationBackgrounds(); err != nil {
		return nil, err
	}

	background := operationBackgrounds.expense
	if result.Type == "income" {
		background = operationBackgrounds.income
	}
	if data.Reversal {
		background = operationBackgrounds.reversal
	}
	c, err := newOperationCanvas(background)
	if err != nil {
		return nil, err
	}
	amountInk, balanceInk := operationInks(result.Type)

	name := data.Name
	if name == "" {
		name = result.Title
	}
	c.line(c.normal, "FINTECH RADAR", 85, 123, 27, 475, operationGold, false)
	c.line(c.italic, strings.Join(strings.Fields(data.Heading), " "), 53, 191, 48, 520, operationCream, false)
	c.line(c.normal, historyLabel(name, 60), 55, 282, 34, 275, operationCream, false)
	c.line(c.serif, historyAmount(result.Type, result.AmountCents), 52, 354, 53, 272, amountInk, false)

	c.line(c.normal, "Предыдущий баланс", 57, 618, 23, 230, operationCream, false)
	c.line(c.normal, "Текущий баланс", 348, 618, 23, 225, operationCream, false)
	c.line(c.serif, formatMoney(result.BalanceBefore), 57, 670, 41, 224, operationMuted, true)
	c.line(c.serif, formatMoney(result.BalanceAfter), 348, 670, 45, 225, balanceInk, false)

	// The panel has room for recording date or two scheduled-date lines.
	for i, detail := range data.Details {
		y := 735 + i*18
		if len(data.Details) == 1 {
			y = 754
		}
		c.line(c.normal, detail.Label, 60, y, 18, 220, operationCream, false)
		c.line(c.normal, detail.Value, 320, y, 18, 245, operationCream, false)
	}
	return c.png()
}
