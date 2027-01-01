package service

import (
	"context"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	"time"
)

func UserLocation(ctx context.Context, q *storage.Queries, userID int64) (*time.Location, error) {
	name, err := q.GetUserTimezone(ctx, userID)
	if err != nil {
		return nil, err
	}
	return userclock.Load(name)
}
