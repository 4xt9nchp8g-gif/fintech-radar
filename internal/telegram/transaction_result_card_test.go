package telegram

import (
	"bytes"
	"fintech-radar/internal/service"
	"image/png"
	"testing"
)

func TestTransactionResultCardPNG(t *testing.T) {
	tests := []struct {
		name    string
		heading string
		kind    string
		before  int64
		after   int64
		amount  int64
	}{
		{
			"Расход",
			"Расход\nзаписан",
			"expense",
			10290000,
			10210000,
			80000,
		},
		{
			"Доход",
			"Доход\nполучен",
			"income",
			10290000,
			18290000,
			8000000,
		},
		{
			"Возврат",
			"Средства\nвосстановлены",
			"income",
			10140000,
			10290000,
			150000,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := renderTransactionResultCard(
				transactionResultCardData{
					Heading:  tc.heading,
					Reversal: tc.name == "Возврат",
					Name:     tc.name,
					Result: service.TransactionResult{
						Type:             tc.kind,
						AmountCents:      tc.amount,
						BalanceBefore:    tc.before,
						BalanceAfter:     tc.after,
						HasBalanceChange: true,
					},
					Details: []resultCardDetail{
						{
							Label: "Дата операции",
							Value: "30.12.2026",
						},
					},
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			img, err := png.Decode(
				bytes.NewReader(data),
			)

			if err != nil {
				t.Fatal(err)
			}

			if img.Bounds().Dx() != 624 ||
				img.Bounds().Dy() != 836 {
				t.Fatal("неверный размер карточки")
			}
		})
	}
}

func TestTransactionResultCardAlreadyApplied(t *testing.T) {
	_, err := renderTransactionResultCard(
		transactionResultCardData{
			Result: service.TransactionResult{
				AlreadyApplied: true,
			},
		},
	)

	if err == nil {
		t.Fatal("повторная операция не должна создавать новую квитанцию")
	}
}
