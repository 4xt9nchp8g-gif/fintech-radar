package telegram

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"sync"

	"fintech-radar/internal/service"
)

//go:embed assets/premium_expense_limit.png
var premiumExpenseLimitPNG []byte

var expenseLimitBackground struct {
	once sync.Once
	img  image.Image
	err  error
}

func renderExpenseLimitCard(name string, amount int64, preview balancePreviewData, risk service.ExpenseRisk) ([]byte, error) {
	if !preview.Valid || !risk.Known || !risk.Exceeded || amount <= 0 || preview.Before < amount || preview.After != preview.Before-amount {
		return nil, fmt.Errorf("invalid expense warning")
	}
	expenseLimitBackground.once.Do(func() {
		expenseLimitBackground.img, expenseLimitBackground.err = png.Decode(bytes.NewReader(premiumExpenseLimitPNG))
	})
	if expenseLimitBackground.err != nil {
		return nil, expenseLimitBackground.err
	}
	c, err := newOperationCanvas(expenseLimitBackground.img)
	if err != nil {
		return nil, err
	}
	c.line(c.normal, "FINTECH RADAR", 130, 145, 48, 810, operationGold, false)
	c.line(c.italic, "Превышен дневной лимит", 100, 256, 80, 890, operationCream, false)
	nameX := 100
	if loadPremiumListAssets() == nil {
		drawCategoryAvatar(c.image, categoryForStored("", name), 100, 300, 90)
		nameX = 217
	}
	c.line(c.normal, historyLabel(name, 60), nameX, 365, 55, 820-(nameX-100), operationCream, false)
	c.line(c.serif, historyAmount("expense", amount), 100, 515, 132, 780, operationRed, false)
	c.line(c.normal, "Текущий баланс", 120, 700, 48, 550, operationCream, false)
	c.line(c.normal, "После расхода", 805, 700, 48, 520, operationCream, false)
	c.line(c.serif, formatMoney(preview.Before), 120, 820, 112, 550, operationCream, false)
	c.line(c.serif, formatMoney(preview.After), 805, 820, 112, 520, operationCream, false)
	if risk.DeficitAfter > 0 {
		c.line(c.normal, "Не хватит до дохода:", 120, 925, 45, 505, operationGold, false)
		c.line(c.serif, formatMoney(risk.DeficitAfter), 650, 930, 63, 650, operationRed, false)
	} else {
		c.line(c.normal, "Дневной лимит:", 120, 925, 45, 505, operationGold, false)
		c.line(c.serif, formatMoney(risk.DailyLimit), 650, 930, 63, 650, operationRed, false)
	}
	return c.png()
}
