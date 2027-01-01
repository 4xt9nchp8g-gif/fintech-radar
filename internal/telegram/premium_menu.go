package telegram

import (
	"bytes"
	"embed"
	"fmt"
	"image/jpeg"
	"log"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

//go:embed assets/premium_main_menu.png assets/premium_operations_menu.png assets/premium_settings_menu.png assets/premium_guide_cover.jpg
var premiumMenuImages embed.FS

// skipRemoval is true only for navigation from an already-inline menu.
// Telegram cannot combine ReplyKeyboardRemove and InlineKeyboardMarkup in one message.
func sendPremiumMenu(bot *tgbotapi.BotAPI, chatID int64, section string, skipRemoval ...bool) {
	clearPremiumNavigation(bot, chatID)
	name := "premium_main_menu.png"
	caption := ""
	fallback := "Главное меню"
	switch section {
	case "welcome":
		caption = "Начните с текущего баланса, источников дохода и обязательств. Инструкция находится в разделе «Настройки и помощь»."
	case "operations":
		name = "premium_operations_menu.png"
		fallback = "Финансовые операции"
	case "settings":
		name = "premium_settings_menu.png"
		fallback = "Настройки и помощь"
	case "main":
	default:
		section = "main"
	}

	if len(skipRemoval) == 0 || !skipRemoval[0] {
		msg := tgbotapi.NewMessage(chatID, "Выберите раздел.")
		msg.ReplyMarkup = tgbotapi.NewRemoveKeyboard(true)
		if _, err := bot.Send(msg); err != nil {
			log.Printf("remove keyboard: %v", err)
		}
	}

	keyboard := premiumInlineKeyboard(section)
	data, err := premiumMenuImages.ReadFile("assets/" + name)
	if err == nil {
		photo := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{Name: name, Bytes: data})
		photo.Caption = caption
		photo.ReplyMarkup = keyboard
		var sent tgbotapi.Message
		sent, err = bot.Send(photo)
		if err == nil {
			now := time.Now()
			premiumNav.remember(premiumNavKey{bot, chatID}, premiumNavSession{sent.MessageID, section, now.Add(premiumNavTTL)}, now)
			return
		}
	}
	log.Printf("premium menu %s: %v", section, err)
	if caption != "" {
		fallback += "\n\n" + caption
	}
	msg := tgbotapi.NewMessage(chatID, fallback)
	msg.ReplyMarkup = keyboard
	sent, err := bot.Send(msg)
	if err != nil {
		log.Printf("premium menu fallback: %v", err)
		return
	}
	now := time.Now()
	premiumNav.remember(premiumNavKey{bot, chatID}, premiumNavSession{sent.MessageID, section, now.Add(premiumNavTTL)}, now)
}

// All guide pages share the established premium typography and avatar catalog.
func premiumGuidePage(page int) (tgbotapi.FileBytes, error) {
	if !validGuidePage(page) {
		return tgbotapi.FileBytes{}, fmt.Errorf("некорректная страница гайда: %d", page)
	}
	if page == guideCoverPage {
		name := "premium_guide_cover.jpg"
		data, err := premiumMenuImages.ReadFile("assets/" + name)
		return tgbotapi.FileBytes{Name: name, Bytes: data}, err
	}
	canvas, err := newPremiumListCanvas(960, 360)
	if err != nil {
		return tgbotapi.FileBytes{}, err
	}
	_, title, ok := strings.Cut(guidePages[page].title, " ")
	if !ok {
		title = guidePages[page].title
	}
	icons := []string{"other", "salary", "transfer", "advance", "subscriptions", "transport", "refund"}
	cat, _ := categoryByID(icons[page])
	canvas.line(canvas.normal, "FINTECH RADAR", 66, 83, 30, 690, operationGold, false)
	canvas.line(canvas.italic, title, 64, 183, 54, 680, operationCream, false)
	premiumRule(canvas.image, 64, 715, 214)
	canvas.line(canvas.normal, fmt.Sprintf("Раздел %d из %d", page+1, len(guidePages)), 64, 275, 30, 670, operationMuted, false)
	drawCategoryAvatar(canvas.image, cat, 755, 127, 137)
	if canvas.err != nil {
		return tgbotapi.FileBytes{}, canvas.err
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, canvas.image, &jpeg.Options{Quality: 93}); err != nil {
		return tgbotapi.FileBytes{}, err
	}
	return tgbotapi.FileBytes{Name: fmt.Sprintf("premium_guide_%d.jpg", page), Bytes: b.Bytes()}, nil
}
