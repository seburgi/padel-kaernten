package games

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Paying one's share (docs/design/games.md, Seb 2026-12-01): whoever
// booked a game (BookedBy: whoever proposed it, unless someone in booked
// it for them) paid the venue, so once a booked game is
// over everyone else who was in says they paid them their share ("Ich habe
// bezahlt"), or whoever booked says so for them when the money came. The
// app never says it by itself.

// ErrNotDue means the game asks nobody to pay now: it is not booked, not
// over, or from before paying was asked.
var ErrNotDue = errors.New("nothing to pay for this game")

// EventPaid is someone saying they paid their share; Who is whom it is about.
const EventPaid = "paid"

// PayDays is how many days back a game where someone has still to pay is
// listed with the coming ones; older ones drop out of the lists.
const PayDays = 60

// owing is the SQL for a past game where someone has still to pay, with
// $2 today and $4 PayDays; a game today is listed anyway.
const owing = `(g.pay AND g.state = 'booked' AND g.day < $2::date AND g.day >= $2::date - $4::int
	AND EXISTS (SELECT 1 FROM game_players p WHERE p.game_id = g.id AND p.state = 'in'
		AND p.paid_at IS NULL AND p.email <> coalesce(g.booked_by, g.proposed_by)))`

// Over is whether g has ended, in Vienna.
func (g Game) Over(w Window) bool {
	return g.Day < w.Today || g.Day == w.Today && g.Start+g.Minutes <= w.NotBefore
}

// PayDue is whether g asks those in to say they paid: booked, over, and not
// from before paying was asked.
func (g Game) PayDue(w Window) bool {
	return g.Pay && g.State == Booked && g.Over(w)
}

// Owing is who of those in has still to say they paid: never whoever
// booked, who paid the venue.
func Owing(g Game) []string {
	var out []string
	for _, p := range g.Lineup {
		if p.State == In && p.PaidAt == nil && p.Email != g.BookedBy {
			out = append(out, p.Email)
		}
	}
	return out
}

// Paid says that email paid their share of game id (paid), or takes it back.
// Only they and whoever booked the game may; only for someone in, never
// whoever booked it, and only once the game asks for it (ErrNotDue).
func (s *Service) Paid(ctx context.Context, who, key string, id int64, email string, paid bool) (Game, error) {
	w := s.Window()
	return s.write(ctx, who, key, "game-paid", id, []any{email, paid}, func(tx pgx.Tx, g Game) ([]Event, error) {
		if who != email && who != g.BookedBy {
			return nil, ErrForbidden
		}
		if !g.PayDue(w) {
			return nil, ErrNotDue
		}
		var state string
		var was bool
		err := tx.QueryRow(ctx, `SELECT state, paid_at IS NOT NULL FROM game_players WHERE game_id = $1 AND email = $2`,
			id, email).Scan(&state, &was)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (state != In || email == g.BookedBy) {
			return nil, ErrNotPlaying
		}
		if err != nil || was == paid {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE game_players SET paid_at = CASE WHEN $3 THEN now() END, paid_by = CASE WHEN $3 THEN $4 END
			 WHERE game_id = $1 AND email = $2`, id, email, paid, who); err != nil {
			return nil, err
		}
		// Whoever booked hears when someone says they paid; not of what
		// they said themselves, nor of a payment taken back.
		if !paid || who == g.BookedBy {
			return nil, nil
		}
		return []Event{{Kind: EventPaid, Who: email}}, nil
	})
}

// Owed is every game of the last PayDays days, today included, that asks
// for paying and where someone has still to, for the hourly run.
func (s *Service) Owed(ctx context.Context) ([]Game, error) {
	w := s.Window()
	var out []Game
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM games g
			WHERE g.pay AND g.state = 'booked' AND g.day <= $1::date AND g.day >= $1::date - $2::int
			ORDER BY g.day, g.start_min, g.id`, w.Today, PayDays)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Game, error) { return scan(r) })
		if err != nil {
			return err
		}
		for i := range all {
			if err := lineup(ctx, tx, &all[i]); err != nil {
				return err
			}
			if all[i].PayDue(w) && len(Owing(all[i])) > 0 {
				out = append(out, all[i])
			}
		}
		return nil
	})
	return out, err
}
