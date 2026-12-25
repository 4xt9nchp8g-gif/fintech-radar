package handler

import (
	"encoding/json"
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

// NewFinanceHandler создаёт финансовый обработчик
// с уже инициализированными зависимостями PostgreSQL и Redis.
func NewFinanceHandler(
	rdb *redis.Client,
	queries *storage.Queries,
) *FinanceHandler {
	return &FinanceHandler{
		rdb:     rdb,
		queries: queries,
	}
}

// GetSafeToSpend обрабатывает GET /api/v1/safe-to-spend.
// Проверяет параметры запроса, получает дневной лимит
// через сервисный слой и возвращает результат в JSON.
func (h *FinanceHandler) GetSafeToSpend(
	w http.ResponseWriter,
	r *http.Request,
) {
	val := r.URL.Query().Get("user_id")
	userID, err := strconv.ParseInt(val, 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	value := r.URL.Query().Get("salary_date")
	salaryDate, err := time.Parse("2006-01-02", value)
	if err != nil {
		http.Error(w, "Invalid salary date", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if !salaryDate.After(today) {
		http.Error(w, "Salary date must be in the future", http.StatusBadRequest)
		return
	}
	limit, err := service.GetUserStatus(r.Context(), h.rdb, h.queries, userID, today, salaryDate)
	if err != nil {
		log.Printf("GetUserStatus: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	data := map[string]int64{
		"daily_limit_cents": limit,
	}
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("Encode response: %v", err)
		return
	}
}

// CreateObligation обрабатывает POST /api/v1/obligations.
// Принимает JSON, валидирует данные, вызывает сервис
// создания обязательного платежа и возвращает его ID.
func (h *FinanceHandler) CreateObligation(
	w http.ResponseWriter,
	r *http.Request,
) {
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
	dueDate, err := time.Parse("2006-01-02", req.DueDate)
	if err != nil {
		http.Error(w, "Invalid dueDate", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if dueDate.Before(today) {
		http.Error(w, "Invalid Date", http.StatusBadRequest)
		return
	}
	id, err := service.CreateObligation(
		r.Context(),
		h.rdb,
		h.queries,
		req.UserID,
		str,
		req.AmountCents,
		dueDate,
	)
	if err != nil {
		log.Printf("CreateObligation: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	data := make(map[string]int64)
	data["id"] = id
	err = json.NewEncoder(w).Encode(data)
	if err != nil {
		log.Printf("Encode response: %v", err)
		return
	}
}

// GetForecast обрабатывает запрос на получение
// финансового прогноза пользователя на 30 дней.
func (h *FinanceHandler) GetForecast(
	w http.ResponseWriter,
	r *http.Request,
) {
	val := r.URL.Query().Get("user_id")
	userID, err := strconv.ParseInt(val, 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	value := r.URL.Query().Get("salary_date")
	salaryDate, err := time.Parse("2006-01-02", value)
	if err != nil {
		http.Error(w, "Invalid salary date", http.StatusBadRequest)
		return
	}
	valik := r.URL.Query().Get("income_cents")
	incomeCents, err := strconv.ParseInt(valik, 10, 64)
	if err != nil || incomeCents <= 0 {
		http.Error(w, "Invalid Income cents", http.StatusBadRequest)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if !salaryDate.After(today) {
		http.Error(w, "Salary date must be in the future", http.StatusBadRequest)
		return
	}
	res, err := service.GetForecast(r.Context(), h.queries, userID, today, salaryDate, incomeCents)
	if err != nil {
		log.Printf("GetForecast: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(res); err != nil {
		log.Printf("Encode response: %v", err)
	}
}
