package domain

import (
	"math"
)

type Place struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Category            string  `json:"category"`
	Latitude            float64 `json:"latitude"`
	Longitude           float64 `json:"longitude"`
	PricePerPersonCents *int64  `json:"price_per_person_cents"`
	PriceStatus         string  `json:"price_status"`
}

type Suggestion struct {
	Place
	DistanceKM          float64 `json:"distance_straight_line_km"`
	EstimatedTotalCents *int64  `json:"estimated_total_cents"`
}

// DistanceKM рассчитывает расстояние между двумя
// географическими точками в километрах.
func DistanceKM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadius = 6371.0

	lat1Rad := lat1 * math.Pi / 180
	lat2Rad := lat2 * math.Pi / 180

	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180

	a := math.Pow(math.Sin(dLat/2), 2) +
		math.Cos(lat1Rad)*math.Cos(lat2Rad)*
			math.Pow(math.Sin(dLon/2), 2)

	a = math.Min(1, math.Max(0, a))

	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	return earthRadius * c
}

// FindSuggestions подбирает заведения по категории и бюджету.
func FindSuggestions(
	places []Place,
	category string,
	latitude, longitude float64,
	people int64,
	budgetCents int64,
) []Suggestion {
	suggest := []Suggestion{}

	if people <= 0 || budgetCents <= 0 {
		return suggest
	}

	for _, v := range places {
		if v.Category != category {
			continue
		}

		var totalCents *int64

		if v.PricePerPersonCents != nil {
			price := *v.PricePerPersonCents

			if price < 0 || price > budgetCents/people {
				continue
			}

			cost := people * price
			totalCents = &cost
		}

		item := Suggestion{
			Place:               v,
			DistanceKM:          DistanceKM(latitude, longitude, v.Latitude, v.Longitude),
			EstimatedTotalCents: totalCents,
		}

		suggest = append(suggest, item)
	}

	return suggest
}
