package telegram

import (
	"bytes"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"strings"
	"time"
)

func historyDisplayName(item storage.ListUserTransactionsPageRow) string {
	if item.ReversesTransactionID.Valid {
		return "Отмена операции"
	}

	if item.Description.Valid &&
		(item.IsLinked || item.Category == "Обязательные платежи" ||
			item.Category == "Регулярные доходы") {

		_, name, ok := strings.Cut(item.Description.String, ": ")

		if ok && strings.TrimSpace(name) != "" {
			if i := strings.LastIndex(name, " ("); i >= 0 &&
				strings.HasSuffix(name, ")") {

				date := name[i+2 : len(name)-1]

				if _, err := time.Parse(time.DateOnly, date); err == nil {
					name = name[:i]
				}
			}

			return historyLabel(name, 70)
		}
	}

	return historyLabel(item.Category, 70)
}

func historyDisplayType(item storage.ListUserTransactionsPageRow) string {
	switch {
	case item.IsReversed:
		return "Операция отменена"
	case item.ReversesTransactionID.Valid:
		return "Компенсация"
	case item.Category == "Обязательные платежи":
		return "Обязательный платёж"
	case item.Category == "Регулярные доходы":
		return "Регулярный доход"
	case item.Type == "income":
		return "Пополнение"
	default:
		return "Расход"
	}
}

func historyReversalLabel(item storage.ListUserTransactionsPageRow) string {
	label := "Коррекция"

	if item.ReversalType == "income" {
		label = "Возврат"
	}

	return label + ": " +
		historyAmount(item.ReversalType, item.ReversalAmountCents)
}

func renderLegacyTransactionHistoryCard(s historySession) ([]byte, error) {
	assets, err := getStatusAssets()
	if err != nil {
		return nil, err
	}

	const width = 900
	const rowHeight = 126

	height := 160 + max(1, len(s.rows))*rowHeight + 70

	for _, item := range s.rows {
		if item.IsReversed {
			height += 42
		}
	}
	if s.selectedID != 0 {
		height = 490
	}

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))

	background := color.RGBA{8, 36, 31, 255}
	panel := color.RGBA{12, 49, 41, 255}
	white := color.RGBA{242, 240, 230, 255}
	muted := color.RGBA{178, 200, 187, 255}
	green := color.RGBA{168, 225, 180, 255}
	red := color.RGBA{244, 154, 150, 255}
	line := color.RGBA{47, 81, 69, 255}

	fill := func(rect image.Rectangle, ink color.Color) {
		draw.Draw(
			canvas,
			rect,
			image.NewUniform(ink),
			image.Point{},
			draw.Src,
		)
	}

	fill(canvas.Bounds(), background)
	fill(image.Rect(20, 20, width-20, height-20), panel)

	var drawErr error

	write := func(
		value string,
		x, y, size, maxWidth int,
		right, bold bool,
		ink color.Color,
	) {
		if drawErr != nil {
			return
		}

		f := assets.regular
		if bold {
			f = assets.bold
		}

		drawErr = drawStatusLine(
			canvas, f, value,
			x, y, size, maxWidth,
			right, ink,
		)
	}

	write("FINTECH RADAR", 48, 65, 24, 800, false, false, muted)

	if s.selectedID == 0 {
		write(
			"История операций",
			48, 113, 46, 800,
			false, true, white,
		)

		fill(image.Rect(48, 137, width-48, 139), line)

		if len(s.rows) == 0 {
			write(
				"История пока пуста",
				48, 215, 32, 800,
				false, false, muted,
			)
		}

		y := 195

		for i, item := range s.rows {
			currentRowHeight := rowHeight
			ink := color.Color(green)
			nameInk := color.Color(white)
			lineEnd := y + 45

			if item.Type == "expense" {
				ink = red
			}

			if item.IsReversed {
				ink = muted
				nameInk = muted
				currentRowHeight += 42
				lineEnd += 42
			}

			fill(image.Rect(48, y-28, 54, lineEnd), ink)

			name := fmt.Sprintf(
				"%d. %s",
				i+1,
				historyDisplayName(item),
			)

			write(
				name,
				72, y, 34, 455,
				false, true, nameInk,
			)

			amountText := historyAmount(
				item.Type, item.AmountCents,
			)

			write(
				amountText,
				width-48, y, 40, 310,
				true, true, ink,
			)

			write(
				item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006")+
					" · "+historyDisplayType(item),
				72, y+45, 26, 760,
				false, false, muted,
			)

			if item.IsReversed {

				// Зачёркиваем исходную сумму.
				for size := 40; size >= 12; size-- {
					face, err := opentype.NewFace(
						assets.bold,
						&opentype.FaceOptions{
							Size:    float64(size),
							DPI:     72,
							Hinting: font.HintingFull,
						},
					)

					if err != nil {
						return nil, err
					}

					textWidth := font.MeasureString(
						face, amountText,
					).Ceil()

					_ = face.Close()

					if textWidth > 310 {
						continue
					}

					strikeY := y - size/3

					fill(
						image.Rect(
							width-48-textWidth,
							strikeY,
							width-48,
							strikeY+3,
						),
						muted,
					)

					break
				}

				// Показываем компенсацию.
				reversalInk := color.Color(red)

				if item.ReversalType == "income" {
					reversalInk = green
				}

				write(
					historyReversalLabel(item),
					72, y+85, 29, 760,
					false, true, reversalInk,
				)
			}

			if i+1 < len(s.rows) {
				dividerY := y + currentRowHeight - 53

				fill(
					image.Rect(
						48, dividerY,
						width-48, dividerY+2,
					),
					line,
				)
			}

			y += currentRowHeight
		}

		write(
			fmt.Sprintf("Страница %d из %d", s.page+1, s.pages),
			48, height-48, 25, 800,
			false, false, muted,
		)
	} else {
		var selected storage.ListUserTransactionsPageRow
		found := false

		for _, item := range s.rows {
			if item.ID == s.selectedID {
				selected = item
				found = true
				break
			}
		}

		if !found {
			return nil, fmt.Errorf("операция не найдена")
		}

		write(
			"Отменить операцию?",
			48, 120, 46, 800,
			false, true, white,
		)

		write(
			historyDisplayName(selected),
			48, 195, 40, 800,
			false, true, white,
		)

		ink := color.Color(green)
		reversalInk := color.Color(red)
		reversalType := "expense"

		if selected.Type == "expense" {
			ink = red
			reversalInk = green
			reversalType = "income"
		}

		write(
			historyAmount(selected.Type, selected.AmountCents),
			48, 253, 48, 800,
			false, true, ink,
		)

		write(
			selected.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006"),
			48, 299, 27, 800,
			false, false, muted,
		)

		fill(image.Rect(48, 326, width-48, 328), line)

		write(
			"Изменение баланса",
			48, 378, 31, 800,
			false, false, muted,
		)

		write(
			historyAmount(reversalType, selected.AmountCents),
			48, 441, 49, 800,
			false, true, reversalInk,
		)
	}

	if drawErr != nil {
		return nil, drawErr
	}

	var buf bytes.Buffer

	if err := png.Encode(&buf, canvas); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func historyCategory(item storage.ListUserTransactionsPageRow) operationCategory {
	if item.ReversesTransactionID.Valid {
		cat, _ := categoryByID("refund")
		return cat
	}
	if item.CategoryID != "" {
		return categoryForStored(item.CategoryID, "")
	}
	if cat, ok := categoryForName(historyDisplayName(item)); ok {
		return cat
	}
	cat, _ := categoryForName(item.Category)
	return cat
}

func renderTransactionHistoryCard(s historySession) ([]byte, error) {
	if s.selectedID != 0 {
		return renderLegacyTransactionHistoryCard(s)
	}
	const width = 900
	height := 220 + max(1, len(s.rows))*122 + 80
	lastDate := ""
	for _, item := range s.rows {
		date := item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006")
		if date != lastDate {
			height += 54
			lastDate = date
		}
		if item.IsReversed {
			height += 42
		}
	}
	c, err := newPremiumListCanvas(width, height)
	if err != nil {
		return nil, err
	}
	common, err := getStatusAssets()
	if err != nil {
		return nil, err
	}
	c.line(c.normal, "FINTECH RADAR", 64, 82, 30, 770, operationGold, false)
	heading := "История операций"
	if s.choosing {
		heading = "Выберите операцию"
	}
	c.line(c.italic, heading, 64, 162, 58, 770, operationCream, false)
	premiumRule(c.image, 64, 836, 190)
	if len(s.rows) == 0 {
		c.line(c.normal, "История пока пуста", 64, 265, 36, 770, operationMuted, false)
	}
	y := 218
	lastDate = ""
	for i, item := range s.rows {
		date := item.CreatedAt.Time.In(userclock.OrDefault(s.location)).Format("02.01.2006")
		if date != lastDate {
			c.line(c.normal, date, 64, y+30, 30, 770, operationGold, false)
			y += 54
			lastDate = date
		}
		cat := historyCategory(item)
		drawCategoryAvatar(c.image, cat, 60, y+5, 91)
		ink, _ := operationInks(item.Type)
		nameInk := color.Color(operationCream)
		if item.IsReversed {
			ink = operationMuted
			nameInk = operationMuted
		}
		name := fmt.Sprintf("%d. %s", i+1, historyDisplayName(item))
		c.line(common.bold, name, 165, y+43, 36, 350, nameInk, false)
		c.line(c.normal, historyDisplayType(item), 165, y+83, 26, 650, operationMuted, false)
		amount := historyAmount(item.Type, item.AmountCents)
		// Right-aligned using the same fitted width for text and strike.
		if c.err == nil {
			c.err = drawStatusLine(c.image, c.serif, amount, 836, y+43, 38, 305, true, ink)
		}
		if item.IsReversed {
			for n := 38; n >= 12; n-- {
				face, e := opentype.NewFace(c.serif, &opentype.FaceOptions{Size: float64(n), DPI: 72, Hinting: font.HintingFull})
				if e != nil {
					return nil, e
				}
				w := font.MeasureString(face, amount).Ceil()
				_ = face.Close()
				if w > 305 {
					continue
				}
				sy := y + 43 - n/3
				draw.Draw(c.image, image.Rect(836-w, sy, 836, sy+3), image.NewUniform(operationMuted), image.Point{}, draw.Src)
				break
			}
			reversalInk, _ := operationInks(item.ReversalType)
			c.line(common.bold, historyReversalLabel(item), 165, y+122, 30, 650, reversalInk, false)
			y += 42
		}
		y += 122
		if i+1 < len(s.rows) {
			premiumRule(c.image, 64, 836, y-8)
		}
	}
	c.line(c.normal, fmt.Sprintf("Страница %d из %d", s.page+1, s.pages), 64, height-48, 27, 770, operationMuted, false)
	return c.png()
}
