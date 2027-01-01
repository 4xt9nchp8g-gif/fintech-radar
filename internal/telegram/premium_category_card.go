package telegram

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"

	xdraw "golang.org/x/image/draw"
)

//go:embed assets/premium_list_background.png
var premiumListBackgroundPNG []byte

//go:embed assets/premium_category_icons.png
var premiumCategoryIconsPNG []byte

var premiumListAssets struct {
	once              sync.Once
	background, icons image.Image
	err               error
}

func loadPremiumListAssets() error {
	premiumListAssets.once.Do(func() {
		premiumListAssets.background, premiumListAssets.err = png.Decode(bytes.NewReader(premiumListBackgroundPNG))
		if premiumListAssets.err != nil {
			return
		}
		premiumListAssets.icons, premiumListAssets.err = png.Decode(bytes.NewReader(premiumCategoryIconsPNG))
	})
	return premiumListAssets.err
}

func newPremiumListCanvas(width, height int) (*operationCanvas, error) {
	if err := loadPremiumListAssets(); err != nil {
		return nil, err
	}
	bg := premiumListAssets.background
	b := bg.Bounds()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	// Preserve the corner decoration; stretch only the undecorated middle.
	srcTop := b.Dy() * 25 / 100
	srcBottom := b.Dy() * 12 / 100
	top := min(height/3, width*srcTop/b.Dx())
	bottom := min(height/5, width*srcBottom/b.Dx())
	xdraw.CatmullRom.Scale(canvas, image.Rect(0, 0, width, top), bg, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+srcTop), draw.Src, nil)
	xdraw.CatmullRom.Scale(canvas, image.Rect(0, top, width, height-bottom), bg, image.Rect(b.Min.X, b.Min.Y+srcTop, b.Max.X, b.Max.Y-srcBottom), draw.Src, nil)
	xdraw.CatmullRom.Scale(canvas, image.Rect(0, height-bottom, width, height), bg, image.Rect(b.Min.X, b.Max.Y-srcBottom, b.Max.X, b.Max.Y), draw.Src, nil)
	return newOperationCanvas(canvas)
}

// Atlas has four columns of square tiles. Rows may be added without changing existing IDs.
func drawCategoryAvatar(dst draw.Image, cat operationCategory, x, y, size int) {
	atlas := premiumListAssets.icons
	if atlas == nil {
		return
	}
	b := atlas.Bounds()
	w := b.Dx() / 4
	h := w
	if cat.icon < 0 || (cat.icon/4+1)*h > b.Dy() || w <= 0 {
		return
	}
	col, row := cat.icon%4, cat.icon/4
	src := image.Rect(b.Min.X+col*w, b.Min.Y+row*h, b.Min.X+(col+1)*w, b.Min.Y+(row+1)*h)
	xdraw.CatmullRom.Scale(dst, image.Rect(x, y, x+size, y+size), atlas, src, draw.Over, nil)
}

func premiumRule(dst draw.Image, x1, x2, y int) {
	draw.Draw(dst, image.Rect(x1, y, x2, y+2), image.NewUniform(color.RGBA{59, 84, 66, 255}), image.Point{}, draw.Src)
}

func renderMoneyCategoryCard(kind string, amount int64) ([]byte, error) {
	c, err := newPremiumListCanvas(900, 480)
	if err != nil {
		return nil, err
	}
	title := "Категория расхода"
	if kind == "income" {
		title = "Категория пополнения"
	}
	ink, _ := operationInks(kind)
	c.line(c.normal, "FINTECH RADAR", 66, 80, 31, 760, operationGold, false)
	c.line(c.italic, title, 64, 163, 58, 760, operationCream, false)
	c.line(c.serif, historyAmount(kind, amount), 64, 278, 76, 760, ink, false)
	premiumRule(c.image, 64, 836, 320)
	c.line(c.normal, "Выберите категорию", 64, 382, 32, 760, operationCream, false)
	c.line(c.normal, "Шаг 2 из 3", 64, 423, 25, 760, operationMuted, false)
	return c.png()
}
