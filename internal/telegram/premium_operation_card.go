package telegram

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

//go:embed assets/premium_confirmation.png
var premiumConfirmationPNG []byte

//go:embed assets/premium_receipt_income.png
var premiumReceiptIncomePNG []byte

//go:embed assets/premium_receipt_expense.png
var premiumReceiptExpensePNG []byte

//go:embed assets/premium_receipt_reversal.png
var premiumReceiptReversalPNG []byte

var operationBackgrounds struct {
	once                                    sync.Once
	err                                     error
	confirmation, income, expense, reversal image.Image
}

func loadOperationBackgrounds() error {
	operationBackgrounds.once.Do(func() {
		for _, item := range []struct {
			raw []byte
			dst *image.Image
		}{
			{premiumConfirmationPNG, &operationBackgrounds.confirmation},
			{premiumReceiptIncomePNG, &operationBackgrounds.income},
			{premiumReceiptExpensePNG, &operationBackgrounds.expense},
			{premiumReceiptReversalPNG, &operationBackgrounds.reversal},
		} {
			*item.dst, operationBackgrounds.err = png.Decode(bytes.NewReader(item.raw))
			if operationBackgrounds.err != nil {
				return
			}
		}
	})
	return operationBackgrounds.err
}

var (
	operationCream = color.RGBA{246, 232, 198, 255}
	operationGold  = color.RGBA{244, 204, 127, 255}
	operationMint  = color.RGBA{176, 239, 170, 255}
	operationRed   = color.RGBA{246, 143, 137, 255}
	operationMuted = color.RGBA{173, 181, 154, 255}
)

func operationInks(kind string) (amount, balance color.Color) {
	if kind == "income" {
		return operationMint, operationMint
	}
	return operationRed, operationCream
}

type operationCanvas struct {
	image                 *image.RGBA
	normal, serif, italic *opentype.Font
	err                   error
}

func newOperationCanvas(background image.Image) (*operationCanvas, error) {
	common, err := getStatusAssets()
	if err != nil {
		return nil, err
	}
	premium, err := getPremiumStatusAssets()
	if err != nil {
		return nil, err
	}
	canvas := image.NewRGBA(background.Bounds())
	draw.Draw(canvas, canvas.Bounds(), background, background.Bounds().Min, draw.Src)
	return &operationCanvas{image: canvas, normal: common.regular, serif: premium.serif, italic: premium.italic}, nil
}

// Draw a line with a fitted face. The same measured width is used for
// the optional strike-through, so even long balances are struck accurately.
func (c *operationCanvas) line(f *opentype.Font, text string, x, y, size, width int, ink color.Color, strike bool) {
	if c.err != nil {
		return
	}
	for n := size; n >= 12; n-- {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size: float64(n), DPI: 72, Hinting: font.HintingFull,
		})
		if err != nil {
			c.err = err
			return
		}
		d := font.Drawer{Dst: c.image, Src: image.NewUniform(ink), Face: face}
		w := d.MeasureString(text).Ceil()
		if w > width {
			_ = face.Close()
			continue
		}
		d.Dot = fixed.P(x, y)
		d.DrawString(text)
		_ = face.Close()
		if strike {
			sy := y - n/3
			draw.Draw(c.image, image.Rect(x, sy, x+w, sy+max(2, n/15)), image.NewUniform(ink), image.Point{}, draw.Src)
		}
		return
	}
	c.err = fmt.Errorf("operation card text does not fit")
}

func (c *operationCanvas) png() ([]byte, error) {
	if c.err != nil {
		return nil, c.err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, c.image); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type operationConfirmationData struct {
	CategoryID          string
	Heading, Name, Kind string
	Amount              int64
	Preview             balancePreviewData
	Details             []string
}

func renderOperationConfirmationCard(data operationConfirmationData) ([]byte, error) {
	if !data.Preview.Valid || data.Amount <= 0 ||
		(data.Kind != "income" && data.Kind != "expense") {
		return nil, fmt.Errorf("предварительный баланс недоступен")
	}
	if len(data.Details) > 2 {
		return nil, fmt.Errorf("слишком много строк подтверждения")
	}
	if err := loadOperationBackgrounds(); err != nil {
		return nil, err
	}
	c, err := newOperationCanvas(operationBackgrounds.confirmation)
	if err != nil {
		return nil, err
	}
	amountInk, balanceInk := operationInks(data.Kind)
	c.line(c.normal, "FINTECH RADAR", 150, 178, 52, 850, operationGold, false)
	c.line(c.italic, data.Heading, 125, 310, 93, 1200, operationCream, false)
	nameX, nameWidth := 125, 850
	if loadPremiumListAssets() == nil {
		cat := categoryForStored(data.CategoryID, data.Name)
		drawCategoryAvatar(c.image, cat, 120, 350, 85)
		nameX, nameWidth = 222, 753
	}
	c.line(c.normal, historyLabel(data.Name, 60), nameX, 433, 58, nameWidth, operationCream, false)
	c.line(c.serif, historyAmount(data.Kind, data.Amount), 120, 558, 110, 850, amountInk, false)
	for i, detail := range data.Details {
		c.line(c.normal, detail, 125, 615+i*43, 36, 850, operationCream, false)
	}
	c.line(c.normal, "Текущий баланс", 120, 798, 46, 535, operationCream, false)
	c.line(c.normal, "После подтверждения", 795, 798, 46, 540, operationCream, false)
	c.line(c.serif, formatMoney(data.Preview.Before), 120, 902, 86, 535, operationCream, false)
	c.line(c.serif, formatMoney(data.Preview.After), 795, 902, 86, 540, balanceInk, false)
	return c.png()
}

func operationConfirmationPicture(data operationConfirmationData) []byte {
	if !data.Preview.Valid {
		return nil
	}
	picture, err := renderOperationConfirmationCard(data)
	if err != nil {
		log.Printf("renderOperationConfirmationCard: %v", err)
		return nil
	}
	return picture
}
