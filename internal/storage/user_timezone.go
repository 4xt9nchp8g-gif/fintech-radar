package storage

import "context"

// GetUserTimezone is a small repository query kept separate from generated sqlc files.
func (q *Queries) GetUserTimezone(ctx context.Context, userID int64) (string, error) {
	var name string
	err := q.db.QueryRow(ctx, "SELECT timezone FROM users WHERE id=$1", userID).Scan(&name)
	return name, err
}
