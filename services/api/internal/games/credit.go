package games

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The owner's Spielguthaben at a venue the app books at (Seb, 2026-12-03;
// docs/design/booking-sites.md, "Spielguthaben"): the booking form shows it
// before each booking, so the app keeps the latest it saw, with the game
// it booked then. Nothing else asks the venue for it.

// ErrNoCredit means the app has not booked at the venue yet.
var ErrNoCredit = errors.New("no credit seen yet")

// Credit is what the venue's booking form showed of the Spielguthaben
// before the app's latest booking there.
type Credit struct {
	VenueID, VenueName string
	// Before is the credit in cents the form showed.
	Before int
	// Price is what the game booked then cost in cents, nil when unknown.
	Price *int
	// Game is the game booked then, 0 when it is gone.
	Game int64
	At   time.Time
}

// After is the credit in cents once the game booked then is paid: Before
// less its price, or Before when the price is unknown.
func (c Credit) After() int {
	if c.Price == nil {
		return c.Before
	}
	return c.Before - *c.Price
}

// SawCredit keeps before, the credit in cents the booking form at the
// game's venue showed before the app booked it, with the game's price.
func (s *Service) SawCredit(ctx context.Context, game Game, before int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO venue_credit (venue_id, venue_name, before_cents, price_cents, game_id, seen_at)
		VALUES ($1, $5, $2, $3, $4, now())
		ON CONFLICT (venue_id) DO UPDATE SET venue_name = EXCLUDED.venue_name, before_cents = EXCLUDED.before_cents,
		       price_cents = EXCLUDED.price_cents, game_id = EXCLUDED.game_id, seen_at = EXCLUDED.seen_at`,
		game.VenueID, before, game.PriceCents, game.ID, game.VenueName)
	return err
}

// LatestCredit is the credit seen last, at whichever venue the app booked
// at last; ErrNoCredit before any.
func (s *Service) LatestCredit(ctx context.Context) (Credit, error) {
	var c Credit
	var game *int64
	err := s.pool.QueryRow(ctx, `SELECT venue_id, venue_name, before_cents, price_cents, game_id, seen_at
		FROM venue_credit ORDER BY seen_at DESC LIMIT 1`).Scan(&c.VenueID, &c.VenueName, &c.Before, &c.Price, &game, &c.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credit{}, ErrNoCredit
	}
	if game != nil {
		c.Game = *game
	}
	return c, err
}
