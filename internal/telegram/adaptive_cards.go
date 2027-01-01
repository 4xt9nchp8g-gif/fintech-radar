package telegram

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"

	"golang.org/x/image/font/opentype"
)

//go:embed assets/adaptive_gap.png
var adaptiveGapPNG []byte

//go:embed assets/adaptive_zero.png
var adaptiveZeroPNG []byte

//go:embed assets/adaptive_no_income.png
var adaptiveNoIncomePNG []byte

//go:embed assets/adaptive_obligation.png
var adaptiveObligationPNG []byte

type adaptiveBackground struct {
	once sync.Once
	img  image.Image
	err  error
}

var adaptiveBackgrounds = map[string]*adaptiveBackground{
	"gap": {}, "zero": {}, "no_income": {}, "obligation": {},
}

func adaptiveCanvas(key string, raw []byte) (*operationCanvas, error) {
	b := adaptiveBackgrounds[key]
	b.once.Do(func() { b.img, b.err = png.Decode(bytes.NewReader(raw)) })
	if b.err != nil {
		return nil, b.err
	}
	return newOperationCanvas(b.img)
}

type adaptiveLine struct {
	Face, Text        string
	X, Y, Size, Width int
	Ink               string
}

func (l adaptiveLine) draw(c *operationCanvas) {
	face := map[string]*opentype.Font{"normal": c.normal, "serif": c.serif, "italic": c.italic}[l.Face]
	ink := map[string]color.Color{"gold": operationGold, "cream": operationCream, "red": operationRed, "mint": operationMint, "muted": operationMuted}[l.Ink]
	c.line(face, l.Text, l.X, l.Y, l.Size, l.Width, ink, false)
}

func adaptiveStatusLines(d adaptiveStatusData) []adaptiveLine {
	title := "Ваш бюджет"
	if d.kind() == adaptiveGap {
		title = "Риск кассового разрыва"
	}
	limit, limitInk, limitSize := "Не рассчитано", "cream", 56
	if d.IncomeKnown {
		limit, limitInk, limitSize = formatMoney(d.LimitCents), "mint", 108
		if d.LimitCents <= 0 {
			limitInk = "red"
		}
	}
	titleWidth := 875
	if d.kind() == adaptiveZero {
		titleWidth = 610
	}
	lines := []adaptiveLine{
		{"normal", "FINTECH RADAR", 125, 130, 38, 580, "gold"},
		{"italic", title, 112, 224, 72, titleWidth, "cream"},
		{"normal", "Доступно сегодня", 85, 322, 42, 480, "cream"},
		{"serif", limit, 82, 421, limitSize, 480, limitInk},
		{"normal", "Текущий баланс", 85, 515, 39, 440, "cream"},
		{"serif", formatMoney(d.BalanceCents), 82, 600, 76, 410, "cream"},
	}
	if d.kind() == adaptiveNoIncome {
		state, instruction := "Не указан", "Добавьте источник дохода"
		if d.DueCount > 0 {
			state, instruction = "Ожидает подтверждения", "Проверьте источники дохода"
		}
		return append(lines,
			adaptiveLine{"normal", "Ближайший доход", 126, 847, 42, 865, "cream"},
			adaptiveLine{"serif", state, 124, 928, 67, 865, "gold"},
			adaptiveLine{"normal", "Дневной лимит", 126, 1086, 42, 865, "cream"},
			adaptiveLine{"italic", instruction, 124, 1150, 40, 865, "cream"},
		)
	}
	income, date, label := "Не указан", "Добавьте будущий доход", "Обязательства за 30 дней"
	incomeInk := "gold"
	if d.IncomeKnown {
		income, date, label = formatMoney(d.IncomeCents), d.IncomeDate.Format("02.01.2006")+" · через "+formatDays(d.DaysLeft), "Обязательства до дохода"
		incomeInk = "mint"
	}
	if d.kind() == adaptiveGap {
		return append(lines,
			adaptiveLine{"normal", "Ближайший доход", 260, 725, 38, 745, "cream"},
			adaptiveLine{"serif", income, 258, 797, 70, 745, incomeInk},
			adaptiveLine{"normal", date, 260, 846, 34, 745, "cream"},
			adaptiveLine{"normal", label, 265, 960, 39, 735, "cream"},
			adaptiveLine{"serif", formatMoney(d.ObligationsCents), 263, 1040, 72, 735, "gold"},
			adaptiveLine{"normal", "Первый дефицит · " + d.GapDate.Format("02.01.2006"), 265, 1170, 38, 735, "cream"},
			adaptiveLine{"serif", formatMoney(d.ShortfallCents), 263, 1254, 76, 735, "red"},
		)
	}
	reason := "Дневной лимит исчерпан."
	if d.BalanceCents <= d.ObligationsCents && d.ObligationsCents > 0 {
		reason = "Баланс нужен для обязательных платежей."
	}
	if d.BalanceCents == 0 {
		reason = "На счетах нет доступных средств."
	}
	return append(lines,
		adaptiveLine{"normal", "Ближайший доход", 260, 832, 38, 745, "cream"},
		adaptiveLine{"serif", income, 258, 908, 70, 745, incomeInk},
		adaptiveLine{"normal", date, 260, 957, 34, 745, "cream"},
		adaptiveLine{"normal", label, 265, 1082, 39, 735, "cream"},
		adaptiveLine{"serif", formatMoney(d.ObligationsCents), 263, 1160, 72, 735, "gold"},
		adaptiveLine{"italic", reason, 100, 1290, 40, 920, "cream"},
	)
}

func renderAdaptiveStatusCard(d adaptiveStatusData) ([]byte, error) {
	var raw []byte
	switch d.kind() {
	case adaptiveGap:
		raw = adaptiveGapPNG
	case adaptiveZero:
		raw = adaptiveZeroPNG
	case adaptiveNoIncome:
		raw = adaptiveNoIncomePNG
	default:
		return nil, fmt.Errorf("normal status uses existing renderer")
	}
	c, err := adaptiveCanvas(string(d.kind()), raw)
	if err != nil {
		return nil, err
	}
	for _, l := range adaptiveStatusLines(d) {
		l.draw(c)
	}
	return c.png()
}

func obligationShortfallLines(d obligationShortfallData) []adaptiveLine {
	return []adaptiveLine{
		{"normal", "FINTECH RADAR", 125, 145, 48, 740, "gold"},
		{"italic", "Недостаточно средств", 100, 254, 78, 810, "cream"},
		{"normal", oblTitle(strings.TrimSpace(d.Title)), 218, 355, 49, 620, "cream"},
		{"serif", historyAmount("expense", d.Amount), 105, 512, 125, 735, "red"},
		{"normal", "Дата платежа: " + d.Date.Format("02.01.2006"), 105, 575, 42, 735, "cream"},
		{"normal", "Текущий баланс", 122, 705, 48, 535, "cream"},
		{"serif", formatMoney(d.Balance), 122, 824, 110, 535, "cream"},
		{"normal", "Не хватает", 795, 705, 48, 535, "cream"},
		{"serif", formatMoney(d.Amount - d.Balance), 795, 824, 110, 535, "red"},
		{"normal", "Обязательство не оплачено.", 122, 924, 43, 1170, "muted"},
	}
}

func renderObligationShortfallCard(d obligationShortfallData) ([]byte, error) {
	if !d.valid() {
		return nil, fmt.Errorf("invalid shortfall")
	}
	c, err := adaptiveCanvas("obligation", adaptiveObligationPNG)
	if err != nil {
		return nil, err
	}
	for _, l := range obligationShortfallLines(d) {
		l.draw(c)
	}
	return c.png()
}
