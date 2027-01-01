package telegram

import (
	"bytes"
	"context"
	_ "embed"
	"fintech-radar/internal/storage"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Assets are compiled into the Go executable; no absolute paths are needed.

//go:embed assets/status_background.png
var statusBackgroundPNG []byte

//go:embed assets/Inter-Regular.ttf
var statusRegularTTF []byte

//go:embed assets/Inter-Bold.ttf
var statusBoldTTF []byte

//go:embed assets/premium_status_background.png
var premiumStatusBackgroundPNG []byte

//go:embed assets/Merriweather-Bold.ttf
var premiumStatusSerifTTF []byte

//go:embed assets/Merriweather-BoldItalic.ttf
var premiumStatusItalicTTF []byte

type premiumStatusAssets struct {
	background image.Image
	serif      *opentype.Font
	italic     *opentype.Font
}

var (
	premiumAssets     premiumStatusAssets
	premiumAssetsErr  error
	premiumAssetsOnce sync.Once
)

func getPremiumStatusAssets() (premiumStatusAssets, error) {
	premiumAssetsOnce.Do(func() {
		premiumAssets.background, premiumAssetsErr =
			png.Decode(bytes.NewReader(premiumStatusBackgroundPNG))
		if premiumAssetsErr != nil {
			return
		}

		premiumAssets.serif, premiumAssetsErr =
			opentype.Parse(premiumStatusSerifTTF)
		if premiumAssetsErr != nil {
			return
		}

		premiumAssets.italic, premiumAssetsErr =
			opentype.Parse(premiumStatusItalicTTF)
	})

	return premiumAssets, premiumAssetsErr
}

type statusAssets struct {
	background image.Image
	regular    *opentype.Font
	bold       *opentype.Font
}

var (
	cardAssets     statusAssets
	cardAssetsErr  error
	cardAssetsOnce sync.Once
)

func getStatusAssets() (statusAssets, error) {
	cardAssetsOnce.Do(func() {
		cardAssets.background, cardAssetsErr = png.Decode(bytes.NewReader(statusBackgroundPNG))
		if cardAssetsErr != nil {
			return
		}
		cardAssets.regular, cardAssetsErr = opentype.Parse(statusRegularTTF)
		if cardAssetsErr != nil {
			return
		}
		cardAssets.bold, cardAssetsErr = opentype.Parse(statusBoldTTF)
	})
	return cardAssets, cardAssetsErr
}

// renderStatusCard uses a fresh canvas and font faces for each request.
// Each user's numbers exist only in the returned PNG bytes.
func renderStatusCard(data statusData) ([]byte, error) {
	assets, err := getStatusAssets()
	if err != nil {
		return nil, fmt.Errorf("load card assets: %w", err)
	}

	premium, err := getPremiumStatusAssets()
	if err != nil {
		return nil, fmt.Errorf("load premium assets: %w", err)
	}

	bounds := premium.background.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, premium.background, bounds.Min, draw.Src)

	cream := color.RGBA{R: 246, G: 232, B: 198, A: 255}
	gold := color.RGBA{R: 244, G: 204, B: 127, A: 255}
	mint := color.RGBA{R: 176, G: 239, B: 170, A: 255}
	muted := color.RGBA{R: 202, G: 178, B: 133, A: 255}
	coral := color.RGBA{R: 246, G: 143, B: 137, A: 255}

	limitInk := mint
	if data.LimitCents <= 0 {
		limitInk = coral
	}

	type line struct {
		text                 string
		x, y, size, maxWidth int
		face                 *opentype.Font
		ink                  color.Color
	}

	incomeDateText := data.IncomeDate.Format("02.01.2006") +
		" · через " + formatDays(data.DaysLeft)

	lines := []line{
		{"FINTECH RADAR", 130, 147, 38, 600, assets.regular, muted},
		{"Ваш бюджет", 120, 250, 84, 650, premium.italic, cream},

		{"Доступно сегодня", 82, 375, 46, 540, assets.regular, cream},
		{formatMoney(data.LimitCents), 78, 482, 108, 550, premium.serif, limitInk},

		{"Текущий баланс", 82, 595, 37, 365, assets.regular, cream},
		{formatMoney(data.BalanceCents), 78, 674, 72, 360, premium.serif, cream},

		{"Ближайший доход", 258, 905, 38, 725, assets.regular, cream},
		{formatMoney(data.IncomeCents), 255, 982, 72, 730, premium.serif, mint},
		{incomeDateText, 258, 1033, 34, 730, assets.regular, cream},

		{"Обязательные платежи до дохода", 258, 1158, 37, 730, assets.regular, cream},
		{formatMoney(data.ObligationsCents), 255, 1242, 78, 730, premium.serif, gold},
	}

	for _, l := range lines {
		if err := drawStatusLine(
			canvas,
			l.face,
			l.text,
			l.x,
			l.y,
			l.size,
			l.maxWidth,
			false,
			l.ink,
		); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer

	if err := png.Encode(&buf, canvas); err != nil {
		return nil, fmt.Errorf("encode status card: %w", err)
	}

	return buf.Bytes(), nil
}

// drawStatusLine automatically reduces font size when long values would
// otherwise overlap the mascot or the labels in the lower portion.
func drawStatusLine(
	dst draw.Image,
	f *opentype.Font,
	text string,
	x, y, size, maxWidth int,
	right bool,
	ink color.Color,
) error {
	for current := size; current >= 12; current-- {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    float64(current),
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			return err
		}
		d := font.Drawer{Dst: dst, Src: image.NewUniform(ink), Face: face}
		width := d.MeasureString(text).Ceil()
		if width > maxWidth {
			_ = face.Close()
			continue
		}
		left := x
		if right {
			left -= width
		}
		d.Dot = fixed.P(left, y)
		d.DrawString(text)
		_ = face.Close()
		return nil
	}
	return fmt.Errorf("status card text does not fit")
}

// sendStatusCard loads the financial status once and sends a PNG.
// A text response remains available if rendering/upload fails or settings
// have not yet been configured.
func sendStatusCard(
	ctx context.Context,
	bot *tgbotapi.BotAPI,
	rdb *redis.Client,
	queries *storage.Queries,
	telegramID, chatID int64,
) {
	sendAdaptiveStatus(ctx, bot, queries, telegramID, chatID)
}
