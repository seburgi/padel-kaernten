package games

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Member is whether email is in group: the app books a game by itself
// only in a group the owner is in (Seb, 2026-12-03: "Alle in einer Gruppe
// in der auch ich dabei bin").
func (s *Service) Member(ctx context.Context, group int64, email string) (bool, error) {
	var member bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM memberships WHERE group_id = $1 AND email = $2)`, group, email).Scan(&member)
	return member, err
}

// AutoBooking is whether the app books games by itself: on until the owner
// switches it off.
func (s *Service) AutoBooking(ctx context.Context) (bool, error) {
	var on bool
	err := s.pool.QueryRow(ctx, `SELECT active FROM auto_booking`).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return on, err
}

// SetAutoBooking switches the app's own booking on or off. Saying the same
// twice changes nothing but who said it last.
func (s *Service) SetAutoBooking(ctx context.Context, who string, on bool) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO auto_booking (active, changed_by) VALUES ($1, $2)
		ON CONFLICT (one) DO UPDATE SET active = $1, changed_by = $2, changed_at = now()`, on, who)
	return err
}
