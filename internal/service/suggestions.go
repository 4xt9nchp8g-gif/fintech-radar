package service

import "fintech-radar/internal/domain"

// pricePtr возвращает указатель на стоимость.
func pricePtr(price int64) *int64 {
	return &price
}

// demoPlaces — демонстрационный каталог вымышленных заведений.
var demoPlaces = []domain.Place{
	{
		ID:                  1,
		Name:                "Ресторан А",
		Category:            "restaurant",
		Latitude:            55.7505,
		Longitude:           37.7880,
		PricePerPersonCents: pricePtr(120000),
		PriceStatus:         "estimated",
	},
	{
		ID:                  2,
		Name:                "Ресторан Б",
		Category:            "restaurant",
		Latitude:            55.7525,
		Longitude:           37.7900,
		PricePerPersonCents: pricePtr(200000),
		PriceStatus:         "estimated",
	},
	{
		ID:                  3,
		Name:                "Ресторан В",
		Category:            "restaurant",
		Latitude:            55.7540,
		Longitude:           37.7850,
		PricePerPersonCents: nil,
		PriceStatus:         "unknown",
	},
	{
		ID:                  4,
		Name:                "Кафе А",
		Category:            "cafe",
		Latitude:            55.7515,
		Longitude:           37.7840,
		PricePerPersonCents: pricePtr(50000),
		PriceStatus:         "estimated",
	},
	{
		ID:                  5,
		Name:                "Ресторан Г",
		Category:            "restaurant",
		Latitude:            55.7560,
		Longitude:           37.7810,
		PricePerPersonCents: pricePtr(100000),
		PriceStatus:         "estimated",
	},
}

// GetSuggestions получает подходящие заведения
// из демонстрационного каталога.
func GetSuggestions(
	category string,
	latitude, longitude float64,
	people int64,
	budgetCents int64,
) []domain.Suggestion {
	return domain.FindSuggestions(
		demoPlaces,
		category,
		latitude,
		longitude,
		people,
		budgetCents,
	)
}
