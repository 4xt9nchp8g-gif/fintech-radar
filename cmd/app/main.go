package main

import (
	"context"
	"fintech-radar/internal/service"
	"fintech-radar/internal/storage"
	"fmt"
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
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
	})
	defer rdb.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	pong, err := rdb.Ping(ctx).Result()
	fmt.Println("ВРемя вызова пинг:", time.Since(start))
	if err != nil {
		fmt.Println("Ошибка при подключении к Redis:", err)
		return
	}
	fmt.Println(pong)
	queries := storage.New(pool)

	today := time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC)
	salaryDate := today.AddDate(0, 0, 15)

	// Удаляем старый кэш, чтобы первый вызов точно рассчитывал лимит.
	if err := service.InvalidateUserStatus(context.Background(), rdb, 1); err != nil {
		fmt.Println("Ошибка удаления кэша:", err)
		return
	}

	for i := 1; i <= 2; i++ {
		checkCtx, checkCancel := context.WithTimeout(context.Background(), 5*time.Second)
		start := time.Now()

		limit, err := service.GetUserStatus(
			checkCtx, rdb, queries, 1, today, salaryDate,
		)

		elapsed := time.Since(start)
		checkCancel()

		if err != nil {
			fmt.Println("Ошибка получения лимита:", err)
			return
		}
		fmt.Printf("Вызов %d: лимит %d коп./день, время %s\n", i, limit, elapsed)
	}
}
