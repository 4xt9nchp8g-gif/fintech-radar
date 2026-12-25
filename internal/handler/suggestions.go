package handler

import (
	"encoding/json"
	"fintech-radar/internal/service"
	"log"
	"net/http"
	"strings"
)

// SuggestionsRequest описывает параметры поиска заведений.
type SuggestionsRequest struct {
	Category    string   `json:"category"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	People      int64    `json:"people"`
	BudgetCents int64    `json:"budget_cents"`
}

// GetSuggestions принимает параметры поиска, проверяет их
// и возвращает список рекомендованных заведений.
func GetSuggestions(w http.ResponseWriter, r *http.Request) {
	var req SuggestionsRequest

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	category := strings.ToLower(strings.TrimSpace(req.Category))

	if category == "" {
		http.Error(w, "Invalid category", http.StatusBadRequest)
		return
	}

	if req.Latitude == nil || *req.Latitude < -90 || *req.Latitude > 90 {
		http.Error(w, "Invalid latitude", http.StatusBadRequest)
		return
	}

	if req.Longitude == nil || *req.Longitude < -180 || *req.Longitude > 180 {
		http.Error(w, "Invalid longitude", http.StatusBadRequest)
		return
	}

	if req.People <= 0 {
		http.Error(w, "Invalid people count", http.StatusBadRequest)
		return
	}

	if req.BudgetCents <= 0 {
		http.Error(w, "Invalid budget", http.StatusBadRequest)
		return
	}

	result := service.GetSuggestions(
		category,
		*req.Latitude,
		*req.Longitude,
		req.People,
		req.BudgetCents,
	)

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(result); err != nil {
		log.Printf("Encode suggestions: %v", err)
	}
}
