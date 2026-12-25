package handler

import (
	"fintech-radar/internal/storage"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/redis/go-redis/v9"
)

func NewRouter(
	rdb *redis.Client,
	queries *storage.Queries,
) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestID) //Идентифицирует запросы
	r.Use(middleware.Logger)    //Логирует HTTP-запросы
	r.Use(middleware.Recoverer) //Перехватывает паники обработчиков
	r.Get("/health", HealthHandler)
	finance := NewFinanceHandler(rdb, queries)
	r.Get("/api/v1/safe-to-spend", finance.GetSafeToSpend)
	r.Post("/api/v1/obligations", finance.CreateObligation)
	r.Get("/api/v1/forecast", finance.GetForecast)
	r.Post("/api/v1/suggestions", GetSuggestions)
	return r
}

func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"ok"}`))
}
