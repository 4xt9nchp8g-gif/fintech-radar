package main

import (
	"context"
	"fintech-radar/internal/handler"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/telegram"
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
	// Запуск Telegram-бота в отдельной горутине.
	botToken := os.Getenv("BOT_TOKEN")

	botCtx, stopBot := context.WithCancel(context.Background())
	defer stopBot()

	if botToken != "" {
		go func() {
			if err := telegram.Run(botCtx, botToken, pool, rdb); err != nil {
				fmt.Println("Ошибка Telegram-бота:", err)
			}
		}()
	} else {
		fmt.Println("BOT_TOKEN не задан, Telegram-бот отключён")
	}
	// Запуск HTTP-сервера
	fmt.Println("HTTP-сервер запущен на 127.0.0.1:8081")

	if err := http.ListenAndServe("127.0.0.1:8081", router); err != nil {
		fmt.Println("Ошибка HTTP-сервера:", err)
	}
}
