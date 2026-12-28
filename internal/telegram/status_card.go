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
	"log"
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
	bounds := assets.background.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, assets.background, bounds.Min, draw.Src)

	mint := color.RGBA{R: 227, G: 237, B: 211, A: 255}
	white := color.RGBA{R: 242, G: 244, B: 235, A: 255}
	muted := color.RGBA{R: 203, G: 220, B: 205, A: 255}

	// All positions refer to the supplied 1122 x 1402 background.
	type line struct {
		text                 string
		x, y, size, maxWidth int
		right, bold          bool
		ink                  color.Color
	}
	lines := []line{
		{"FINTECH RADAR", 58, 110, 45, 535, false, true, white},
		{"Безопасно", 54, 300, 65, 570, false, true, white},
		{"потратить сегодня", 54, 373, 55, 570, false, true, white},
		{formatMoney(data.LimitCents), 52, 598, 155, 565, false, true, mint},
		{"Текущий баланс", 62, 1024, 45, 550, false, false, muted},
		{formatMoney(data.BalanceCents), 1058, 1024, 51, 425, true, true, white},
		{"Ожидаемый доход", 62, 1108, 45, 550, false, false, muted},
		{formatMoney(data.IncomeCents), 1058, 1108, 51, 425, true, true, white},
		{"Дата дохода", 62, 1192, 45, 550, false, false, muted},
		{data.IncomeDate.Format("02.01.2006"), 1058, 1192, 50, 425, true, true, white},
		{"До дохода", 62, 1276, 45, 550, false, false, muted},
		{formatDays(data.DaysLeft), 1058, 1276, 50, 425, true, true, white},
	}

	for _, l := range lines {
		f := assets.regular
		if l.bold {
			f = assets.bold
		}
		if err := drawStatusLine(canvas, f, l.text, l.x, l.y, l.size, l.maxWidth, l.right, l.ink); err != nil {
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
	data, message := loadStatus(ctx, rdb, queries, telegramID)
	if message == "" {
		pngBytes, err := renderStatusCard(data)
		if err == nil {
			photo := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{
				Name:  "fintech-status.png",
				Bytes: pngBytes,
			})
			photo.ReplyMarkup = mainKeyboard()
			if _, err := bot.Send(photo); err == nil {
				return
			} else {
				// Do not log request errors that might contain the bot token.
				log.Println("Не удалось отправить карточку статуса")
			}
		} else {
			log.Printf("renderStatusCard: %v", err)
		}
		message = statusText(data)
	}
	msg := tgbotapi.NewMessage(chatID, message)
	msg.ReplyMarkup = mainKeyboard()
	if _, err := bot.Send(msg); err != nil {
		log.Println("Не удалось отправить финансовый статус")
	}
}
