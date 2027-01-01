package telegram

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"
)

//go:embed assets/premium_insufficient_funds.png
var premiumInsufficientFundsPNG []byte

type insufficientFundsData struct {
	CategoryID string
	Name       string
	Amount     int64
	Balance    int64
}

func (d insufficientFundsData) shortfall() (int64, bool) {
	if d.Balance < 0 || d.Amount <= d.Balance {
		return 0, false
	}
	return d.Amount - d.Balance, true
}

var insufficientFundsBackground struct {
	once sync.Once
	img  image.Image
	err  error
}

func renderInsufficientFundsCard(data insufficientFundsData) ([]byte, error) {
	missing, ok := data.shortfall()
	if !ok {
		return nil, fmt.Errorf("некорректные данные о нехватке средств")
	}

	insufficientFundsBackground.once.Do(func() {
		insufficientFundsBackground.img, insufficientFundsBackground.err =
			png.Decode(bytes.NewReader(premiumInsufficientFundsPNG))
	})
	if insufficientFundsBackground.err != nil {
		return nil, insufficientFundsBackground.err
	}
	c, err := newOperationCanvas(insufficientFundsBackground.img)
	if err != nil {
		return nil, err
	}

	c.line(c.normal, "FINTECH RADAR", 135, 155, 48, 810, operationGold, false)
	c.line(c.italic, "Недостаточно средств", 100, 272, 86, 875, operationCream, false)

	name := strings.TrimSpace(data.Name)
	nameX, nameWidth := 100, 800
	if name == "" {
		if cat, found := categoryByID(data.CategoryID); found {
			name = cat.name
		} else {
			name = "Расход"
		}
	}
	if data.CategoryID != "" || name != "Расход" {
		if loadPremiumListAssets() == nil {
			cat := categoryForStored(data.CategoryID, name)
			drawCategoryAvatar(c.image, cat, 100, 325, 90)
			nameX, nameWidth = 218, 665
		}
	}
	c.line(c.normal, historyLabel(name, 60), nameX, 395, 57, nameWidth, operationCream, false)
	c.line(c.serif, historyAmount("expense", data.Amount), 100, 545, 136, 760, operationRed, false)

	c.line(c.normal, "Текущий баланс", 116, 752, 49, 545, operationCream, false)
	c.line(c.normal, "Не хватает", 790, 752, 49, 517, operationCream, false)
	c.line(c.serif, formatMoney(data.Balance), 116, 872, 111, 545, operationCream, false)
	c.line(c.serif, formatMoney(missing), 790, 872, 111, 517, operationRed, false)
	c.line(c.normal, "Баланс не изменился.", 116, 957, 43, 1160, operationMuted, false)

	return c.png()
}
