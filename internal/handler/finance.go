package handler

import (
	"encoding/json"
	"errors"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type FinanceHandler struct {
	rdb     *redis.Client
	queries *storage.Queries
}

type CreateObligationRequest struct {
	UserID      int64  `json:"user_id"`
	Title       string `json:"title"`
	AmountCents int64  `json:"amount_cents"`
	DueDate     string `json:"due_date"`
}

func NewFinanceHandler(rdb *redis.Client, queries *storage.Queries) *FinanceHandler {
	return &FinanceHandler{rdb: rdb, queries: queries}
}

// GetSafeToSpend defaults to the saved next income. A supplied salary_date
// remains a supported hypothetical calculation for existing API clients.
func (h *FinanceHandler) GetSafeToSpend(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(r.URL.Query().Get("user_id"), 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	var salaryDate time.Time
	if value := r.URL.Query().Get("salary_date"); value != "" {
		salaryDate, err = time.Parse(time.DateOnly, value)
		if err != nil || !salaryDate.After(today) {
			http.Error(w, "Salary date must be in the future", http.StatusBadRequest)
			return
		}
	} else {
		income, err := service.GetNextIncome(r.Context(), h.queries, userID, today)
		if errors.Is(err, service.ErrIncomeNotConfigured) || errors.Is(err, service.ErrIncomeDue) {
			http.Error(w, "Configure or confirm expected income", http.StatusConflict)
			return
		}
		if err != nil {
			log.Printf("GetNextIncome: %v", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		salaryDate = income.Date
	}
	limit, err := service.GetUserStatus(r.Context(), h.rdb, h.queries, userID, today, salaryDate)
	if err != nil {
		log.Printf("GetUserStatus: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]int64{"daily_limit_cents": limit}); err != nil {
		log.Printf("Encode response: %v", err)
	}
}

func (h *FinanceHandler) CreateObligation(w http.ResponseWriter, r *http.Request) {
	var req CreateObligationRequest
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if req.UserID <= 0 {
		http.Error(w, "Invalid UserID", http.StatusBadRequest)
		return
	}
	str := strings.TrimSpace(req.Title)
	if str == "" {
		http.Error(w, "Invalid title", http.StatusBadRequest)
		return
	}
	if req.AmountCents <= 0 {
		http.Error(w, "Invalid AmountCents", http.StatusBadRequest)
		return
	}
	dueDate, err := time.Parse(time.DateOnly, req.DueDate)
	if err != nil {
		http.Error(w, "Invalid dueDate", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if dueDate.Before(today) {
		http.Error(w, "Invalid Date", http.StatusBadRequest)
		return
	}
	id, err := service.CreateObligation(r.Context(), h.rdb, h.queries, req.UserID, str, req.AmountCents, dueDate)
	if err != nil {
		log.Printf("CreateObligation: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(map[string]int64{"id": id}); err != nil {
		log.Printf("Encode response: %v", err)
	}
}

// GetForecast defaults to saved sources. The old explicit salary parameters
// still work together for hypothetical forecasts.
func (h *FinanceHandler) GetForecast(w http.ResponseWriter, r *http.Request) {
	val := r.URL.Query()
	userID, err := strconv.ParseInt(val.Get("user_id"), 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	dateText, amountText := val.Get("salary_date"), val.Get("income_cents")
	w.Header().Set("Content-Type", "application/json")
	if dateText == "" && amountText == "" {
		res, err := service.GetForecastFromSources(r.Context(), h.queries, userID, today)
		if err != nil {
			log.Printf("GetForecastFromSources: %v", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if err := json.NewEncoder(w).Encode(res); err != nil {
			log.Printf("Encode response: %v", err)
		}
		return
	}
	salaryDate, err := time.Parse(time.DateOnly, dateText)
	if err != nil || !salaryDate.After(today) {
		http.Error(w, "Invalid salary date", http.StatusBadRequest)
		return
	}
	incomeCents, err := strconv.ParseInt(amountText, 10, 64)
	if err != nil || incomeCents <= 0 {
		http.Error(w, "Invalid Income cents", http.StatusBadRequest)
		return
	}
	res, err := service.GetForecast(r.Context(), h.queries, userID, today, salaryDate, incomeCents)
	if err != nil {
		log.Printf("GetForecast: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if err := json.NewEncoder(w).Encode(res); err != nil {
		log.Printf("Encode response: %v", err)
	}
}
