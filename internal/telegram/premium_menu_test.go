package telegram

import (
	"bytes"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"image/png"
	"testing"
)

func TestPremiumNavigationAssets(t *testing.T) {
	for _, name := range []string{"premium_main_menu.png", "premium_operations_menu.png", "premium_settings_menu.png"} {
		b, err := premiumMenuImages.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width < 600 || cfg.Height < 300 {
			t.Fatalf("%s: invalid image %v", name, err)
		}
	}
}

func TestPremiumNavigationCommands(t *testing.T) {
	for text, want := range map[string]string{
		buttonSettings: "settings", buttonGuide: "guide", buttonHome: "homemenu",
		"📖 Гайд по боту": "guide", "💵 Мои источники дохода": "income",
		"📅 Обязательства и подписки": "obligations", buttonBack: "menu",
	} {
		if actual := menuCommand(&tgbotapi.Message{Text: text}); actual != want {
			t.Fatalf("%s: got %q want %q", text, actual, want)
		}
	}
	main := mainKeyboard()
	if len(main.Keyboard) != 3 {
		t.Fatal("expected 3 main rows")
	}
	for _, row := range main.Keyboard {
		for _, button := range row {
			if button.Text == buttonHome || button.Text == buttonGuide {
				t.Fatal("settings item in main menu")
			}
		}
	}
	if len(settingsKeyboard().Keyboard) != 3 {
		t.Fatal("expected 3 settings rows")
	}
}
