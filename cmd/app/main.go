package main

import (
	"context"
	"errors"
	"fintech-radar/internal/handler"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/telegram"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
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

	botCtx, stopBot := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopBot()

	botDone := make(chan struct{})
	if botToken != "" {
		go func() {
			defer close(botDone)
			if err := telegram.Run(botCtx, botToken, pool, rdb); err != nil {
				fmt.Println("Ошибка Telegram-бота:", err)
			}
		}()
	} else {
		fmt.Println("BOT_TOKEN не задан, Telegram-бот отключён")
		close(botDone)
	}
	// Запуск HTTP-сервера
	fmt.Println("HTTP-сервер запущен на 127.0.0.1:8081")

	server := &http.Server{Addr: "127.0.0.1:8081", Handler: router, ReadHeaderTimeout: 5 * time.Second}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.ListenAndServe() }()
	select {
	case <-botCtx.Done():
	case err := <-serverDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Println("Ошибка HTTP-сервера:", err)
		}
	}
	stopBot()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		fmt.Println("Ошибка остановки HTTP:", err)
		_ = server.Close()
	}
	<-botDone
}
