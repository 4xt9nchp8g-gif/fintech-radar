package main

import (
	"context"
	"fintech-radar/internal/handler"
	"fintech-radar/internal/storage"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		fmt.Println("Задай DATABASE_URL для подключения к PostgreSQL")
		return
	}

	// Подключение PostgreSQL
	pgCtx, cancelPG := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPG()

	pool, err := pgxpool.New(pgCtx, dsn)
	if err != nil {
		fmt.Println("Ошибка создания пула PostgreSQL:", err)
		return
	}
	defer pool.Close()

	if err := pool.Ping(pgCtx); err != nil {
		fmt.Println("Ошибка подключения к PostgreSQL:", err)
		return
	}

	fmt.Println("PostgreSQL подключён")

	// Подключение Redis
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
	})
	defer rdb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := rdb.Ping(ctx).Err(); err != nil {
		fmt.Println("Ошибка подключения к Redis:", err)
		return
	}

	fmt.Println("Redis подключён")

	// Создание роутера
	queries := storage.New(pool)
	router := handler.NewRouter(rdb, queries)

	// Запуск HTTP-сервера
	fmt.Println("HTTP-сервер запущен на :8080")

	if err := http.ListenAndServe(":8080", router); err != nil {
		fmt.Println("Ошибка HTTP-сервера:", err)
	}
}
