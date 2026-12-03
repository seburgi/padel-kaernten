// Package games is playing together (docs/design/games.md): the fits, games
// of four that the free courts and the members' times allow, computed on
// request and never stored; and games proposed from them, the people who
// say yes, the reserves, and whether it is booked. Who may see a game is
// read through the view game_visibility: the members of its group.
package games

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the image has no zoneinfo
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/seburgi/padel-kaernten/services/api/internal/platform/idempotency"
)

var (
	// ErrNotFound means the game or group does not exist, or the caller is
	// not a member.
	ErrNotFound = errors.New("no such game")
	// ErrForbidden means only whoever proposed the game may do this.
	ErrForbidden = errors.New("not allowed for this game")
	// ErrInvalid means a duration, answer or state the app does not take.
	ErrInvalid = errors.New("invalid game")
	// ErrGone means the court is no longer free for the whole game.
	ErrGone = errors.New("the court is no longer free")
	// ErrClosed means the game is cancelled or over.
	ErrClosed = errors.New("the game is closed")
	// ErrPlaces means fewer places than are in, or more than MaxPlayers.
	ErrPlaces = errors.New("not that many places")
	// ErrNotReserve means whoever is to be taken in is not waiting.
	ErrNotReserve = errors.New("not a reserve")
	// ErrDayTaken means the group has another game that day already.
	ErrDayTaken = errors.New("the group has a game that day")
	// ErrNotPlaying means whoever is to be taken out is not in the game.
	ErrNotPlaying = errors.New("not in the game")
	// ErrLocked means the game is booked and starts within Late: nobody in
	// may leave it any more, and it can be neither called off nor moved.
	ErrLocked = errors.New("the game is booked and starts within 24 hours")
)

// MaxNote is how long a note to the others may be, in characters.
const MaxNote = 140

// Players is how many play a game of padel, and the places a game starts
// with; fits look for this many.
const Players = 4

// The places whoever proposed a game may give it (Seb, 2026-11-11): two or
// three when fewer want to play, more to share the court among more.
const (
	MinPlayers = 2
	MaxPlayers = 8
)

// The states of a game, and of a player in it.
const (
	Proposed  = "proposed"
	Booked    = "booked"
	Cancelled = "cancelled"

	In      = "in"
	Asked   = "asked"
	Reserve = "reserve"
	Out     = "out"
)

// Player is one answer to a game, in the order given.
type Player struct {
	Email      string
	State      string
	AnsweredAt time.Time
	// PaidAt is when they said they paid their share, or whoever booked
	// said so for them; nil while it is open.
	PaidAt *time.Time
	// LateOut is someone out who said no within 24 hours of the booked
	// game with nobody to take the place: they pay their share (konto.go).
	LateOut bool
}

// Game is a proposed game and who answered.
type Game struct {
	ID         int64
	GroupID    int64
	VenueID    string
	VenueName  string
	Court      string
	Day        string
	Start      int
	Minutes    int
	Players    int
	PriceCents *int
	State      string
	ProposedBy string
	// BookedBy is whoever booked it, or is to book it: whoever proposed
	// it, unless someone in booked it for them (Book). They paid the venue
	// and are paid the shares.
	BookedBy  string
	CreatedAt time.Time
	BookedAt  *time.Time
	// Code is what to type in at the venue's door, when it gave one;
	// empty when there is none. Only Sees may be shown it.
	Code   string
	Lineup []Player
	// Change is the last time whoever proposed it moved it, if ever.
	Change *Change
	// CancelNote is why it was cancelled, when they said.
	CancelNote string
	// Pay is whether the game asks those in to say they paid their share
	// once it is over; games before this existed do not (pay.go).
	Pay bool
	// Konto is whether the game's shares go on the accounts once it is
	// over (konto.go); games before the accounts do not.
	Konto bool
}

// Change is where and when a game was before its last move, and the note
// to the others.
type Change struct {
	At        time.Time
	Note      string
	Day       string
	Start     int
	Minutes   int
	VenueName string
	Court     string
}

// MaxCode is the longest access code a game takes, in characters.
const MaxCode = 40

// Sees is whether viewer may be shown the game's access code: whoever
// proposed it, and those in or waiting as reserve.
func (g Game) Sees(viewer string) bool {
	if viewer == g.ProposedBy || viewer == g.BookedBy {
		return true
	}
	for _, p := range g.Lineup {
		if p.Email == viewer {
			return p.State == In || p.State == Reserve
		}
	}
	return false
}

// cleanCode trims code and checks its length; empty clears it.
func cleanCode(code string) (string, error) {
	code = strings.TrimSpace(code)
	if utf8.RuneCountInString(code) > MaxCode || strings.ContainsAny(code, "\r\n") {
		return "", ErrInvalid
	}
	return code, nil
}

var vienna = mustZone("Europe/Vienna")

func mustZone(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

// What happened to a game, for whoever wants to tell people (Event.Kind).
const (
	EventProposed  = "proposed"
	EventFull      = "full"
	EventMovedUp   = "moved-up"
	EventBooked    = "booked"
	EventCancelled = "cancelled"
	// EventCode is a booked game's access code entered or changed.
	EventCode = "code"
	// EventMoved is a new time or venue: whoever was in says again.
	EventMoved = "moved"
	// EventCourtChanged is another court at the same venue and time.
	EventCourtChanged = "court-changed"
	// EventRemoved is someone taken out by whoever proposed the game.
	EventRemoved = "removed"
	// EventDeclined is someone who was asked again saying no.
	EventDeclined = "declined"
	// EventUnbooked is a booked game whose booking at the venue was
	// cancelled: it is proposed again.
	EventUnbooked = "unbooked"
)

// Event is something people may want to hear of: Game as it is after,
// Who whoever it is about (who moved up), Key the write's Idempotency-Key.
type Event struct {
	Kind string
	Game Game
	Who  string
	Key  string
}

// Service keeps the games.
type Service struct {
	pool *pgxpool.Pool
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Changed hears of each event once the write is in; a retried request
	// that changes nothing tells it nothing. It must not fail the write.
	Changed func(context.Context, Event)
}

func (s *Service) tell(ctx context.Context, g Game, key string, events []Event) {
	if s.Changed == nil {
		return
	}
	for _, e := range events {
		e.Game, e.Key = g, key
		s.Changed(ctx, e)
	}
}

// NewService is the games service.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Window is now in Vienna: today, and the minute a start must not be
// before today.
func (s *Service) Window() Window {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	t := now().In(vienna)
	return Window{Today: t.Format(time.DateOnly), NotBefore: t.Hour()*60 + t.Minute()}
}

const columns = `g.id, g.group_id, g.venue_id, g.venue_name, g.court, to_char(g.day, 'YYYY-MM-DD'),
	g.start_min, g.minutes, g.players, g.price_cents, g.state, g.proposed_by, g.created_at, g.booked_at,
	coalesce(g.code, ''), g.changed_at, coalesce(g.change_note, ''), coalesce(to_char(g.before_day, 'YYYY-MM-DD'), ''),
	coalesce(g.before_start, 0), coalesce(g.before_minutes, 0), coalesce(g.before_venue_name, ''),
	coalesce(g.before_court, ''), coalesce(g.cancel_note, ''), g.pay, coalesce(g.booked_by, g.proposed_by), g.konto`

func scan(row pgx.Row) (Game, error) {
	var g Game
	var c Change
	var at *time.Time
	err := row.Scan(&g.ID, &g.GroupID, &g.VenueID, &g.VenueName, &g.Court, &g.Day, &g.Start, &g.Minutes,
		&g.Players, &g.PriceCents, &g.State, &g.ProposedBy, &g.CreatedAt, &g.BookedAt, &g.Code,
		&at, &c.Note, &c.Day, &c.Start, &c.Minutes, &c.VenueName, &c.Court, &g.CancelNote, &g.Pay, &g.BookedBy, &g.Konto)
	if errors.Is(err, pgx.ErrNoRows) {
		return Game{}, ErrNotFound
	}
	if at != nil {
		c.At = *at
		g.Change = &c
	}
	return g, err
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func lineup(ctx context.Context, q querier, g *Game) error {
	rows, err := q.Query(ctx,
		`SELECT email, state, answered_at, paid_at, late_out FROM game_players WHERE game_id = $1 ORDER BY answered_at, email`, g.ID)
	if err != nil {
		return err
	}
	g.Lineup, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Player, error) {
		var p Player
		return p, r.Scan(&p.Email, &p.State, &p.AnsweredAt, &p.PaidAt, &p.LateOut)
	})
	return err
}

func get(ctx context.Context, q querier, viewer string, id int64) (Game, error) {
	g, err := scan(q.QueryRow(ctx, `SELECT `+columns+` FROM games g
		JOIN game_visibility v ON v.game_id = g.id AND v.viewer = $1 WHERE g.id = $2`, viewer, id))
	if err != nil {
		return Game{}, err
	}
	return g, lineup(ctx, q, &g)
}

// Get is one game, for a member of its group.
func (s *Service) Get(ctx context.Context, viewer string, id int64) (Game, error) {
	return get(ctx, s.pool, viewer, id)
}

// Upcoming are the games of viewer's groups from today on that are not
// cancelled, and the past ones of the last PayDays days where someone has
// still to pay (pay.go), soonest first; group 0 means every group.
func (s *Service) Upcoming(ctx context.Context, viewer string, group int64) ([]Game, error) {
	today := s.Window().Today
	var out []Game
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM games g
			JOIN game_visibility v ON v.game_id = g.id AND v.viewer = $1
			WHERE (g.day >= $2::date AND g.state <> 'cancelled' OR `+owing+`) AND ($3 = 0 OR g.group_id = $3)
			ORDER BY g.day, g.start_min, g.id`, viewer, today, group, PayDays)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Game, error) { return scan(r) })
		if err != nil {
			return err
		}
		for i := range out {
			if err := lineup(ctx, tx, &out[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if out == nil {
		out = []Game{}
	}
	return out, err
}

// Ahead is every game of every group from today on that is not
// cancelled, soonest first, for the hourly run (docs/design/notify.md).
func (s *Service) Ahead(ctx context.Context) ([]Game, error) {
	today := s.Window().Today
	var out []Game
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM games g
			WHERE g.day >= $1::date AND g.state <> 'cancelled' ORDER BY g.day, g.start_min, g.id`, today)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Game, error) { return scan(r) }); err != nil {
			return err
		}
		for i := range out {
			if err := lineup(ctx, tx, &out[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Proposal is the fit someone proposes.
type Proposal struct {
	VenueID string
	Court   string
	Day     string
	Start   int
	Minutes int
}

// Propose makes a game of a fit in group, with who, a member, playing.
// The court must still be free for the whole game in venues, the latest
// snapshot; its price is taken from there.
func (s *Service) Propose(ctx context.Context, who, key string, group int64, p Proposal, venues []Venue) (Game, error) {
	if !slices.Contains(Durations, p.Minutes) {
		return Game{}, ErrInvalid
	}
	venue, cents, err := stillFree(venues, p, s.Window())
	if err != nil {
		return Game{}, err
	}
	hash, err := idempotency.Hash("propose-game", []any{group, p})
	if err != nil {
		return Game{}, err
	}
	var id int64
	var events []Event
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		claim, err := idempotency.Begin(ctx, tx, key, who, "propose-game", hash)
		if err != nil {
			return err
		}
		if claim.Replay {
			id, err = strconv.ParseInt(claim.ResourceID, 10, 64)
			return err
		}
		var member bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM memberships WHERE group_id = $1 AND email = $2)`, group, who).Scan(&member); err != nil {
			return err
		}
		if !member {
			return ErrNotFound
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO games (group_id, venue_id, venue_name, court, day, start_min, minutes, players, price_cents, proposed_by)
			VALUES ($1, $2, $3, $4, $5::date, $6, $7, $8, $9, $10) RETURNING id`,
			group, venue.ID, venue.Name, p.Court, p.Day, p.Start, p.Minutes, Players, cents, who).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO game_players (game_id, email, state) VALUES ($1, $2, 'in')`, id, who); err != nil {
			return err
		}
		events = []Event{{Kind: EventProposed, Who: who}}
		return idempotency.Complete(ctx, tx, key, strconv.FormatInt(id, 10))
	})
	if err != nil {
		return Game{}, err
	}
	g, err := s.Get(ctx, who, id)
	if err == nil {
		s.tell(ctx, g, key, events)
	}
	return g, err
}

// stillFree finds the proposal's venue and its price when the court is
// free for the whole game and the start is not past.
func stillFree(venues []Venue, p Proposal, w Window) (Venue, *int, error) {
	if p.Day < w.Today || (p.Day == w.Today && p.Start < w.NotBefore) {
		return Venue{}, nil, ErrGone
	}
	for _, v := range venues {
		if v.ID != p.VenueID || v.Failed {
			continue
		}
		for _, c := range v.Courts {
			if c.Name != p.Court {
				continue
			}
			for _, b := range blocks(c.Free) {
				if b.day == p.Day && b.from <= p.Start && p.Start+p.Minutes <= b.to {
					return v, price(b.parts, p.Start, p.Start+p.Minutes), nil
				}
			}
		}
	}
	return Venue{}, nil, ErrGone
}

// write runs fn once per Idempotency-Key, on a game who may see, and
// answers the game as it is after.
func (s *Service) write(ctx context.Context, who, key, op string, id int64, body any, fn func(pgx.Tx, Game) ([]Event, error)) (Game, error) {
	hash, err := idempotency.Hash(op, []any{id, body})
	if err != nil {
		return Game{}, err
	}
	var events []Event
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		claim, err := idempotency.Begin(ctx, tx, key, who, op, hash)
		if err != nil || claim.Replay {
			return err
		}
		g, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM games g
			JOIN game_visibility v ON v.game_id = g.id AND v.viewer = $1 WHERE g.id = $2 FOR UPDATE OF g`, who, id))
		if err != nil {
			return err
		}
		if events, err = fn(tx, g); err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, key, strconv.FormatInt(id, 10))
	})
	if err != nil {
		return Game{}, err
	}
	g, err := s.Get(ctx, who, id)
	if err == nil {
		s.tell(ctx, g, key, events)
	}
	return g, err
}

// Answer is who saying yes (in) or no (out). A yes when the game is full
// makes a reserve; a no from someone playing lets the first reserve in.
func (s *Service) Answer(ctx context.Context, who, key string, id int64, answer string) (Game, error) {
	today := s.Window().Today
	if answer != In && answer != Out {
		return Game{}, ErrInvalid
	}
	return s.write(ctx, who, key, "answer-game", id, answer, func(tx pgx.Tx, g Game) ([]Event, error) {
		if g.State == Cancelled || g.Day < today {
			return nil, ErrClosed
		}
		var was string
		err := tx.QueryRow(ctx, `SELECT state FROM game_players WHERE game_id = $1 AND email = $2`, id, who).Scan(&was)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if answer == In && (was == In || was == Reserve) || answer == Out && was == Out {
			return nil, nil
		}
		if answer == Out && (was == In || was == Asked) && s.locked(g) {
			return nil, ErrLocked
		}
		state := Out
		var events []Event
		if answer == In {
			playing, err := countIn(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			held, err := countHeld(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			state = In
			switch {
			case was == Asked:
				// Their place was kept for them.
				if playing+1 == g.Players {
					events = append(events, Event{Kind: EventFull, Who: who})
				}
			case held >= g.Players:
				state = Reserve
			case playing+1 == g.Players:
				events = append(events, Event{Kind: EventFull, Who: who})
			}
		}
		if answer == Out && was == Asked && who != g.ProposedBy {
			events = append(events, Event{Kind: EventDeclined, Who: who})
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO game_players (game_id, email, state) VALUES ($1, $2, $3)
			ON CONFLICT (game_id, email) DO UPDATE SET state = $3, answered_at = now(), late_out = false`, id, who, state); err != nil {
			return nil, err
		}
		if answer == In || was != In && was != Asked {
			return events, nil
		}
		return moveUp(ctx, tx, id, events)
	})
}

// moveUp lets the first reserve in, when there is one.
func moveUp(ctx context.Context, tx pgx.Tx, id int64, events []Event) ([]Event, error) {
	var moved string
	err := tx.QueryRow(ctx, `
			UPDATE game_players SET state = 'in' WHERE (game_id, email) = (
				SELECT game_id, email FROM game_players WHERE game_id = $1 AND state = 'reserve'
				 ORDER BY answered_at, email LIMIT 1)
			RETURNING email`, id).Scan(&moved)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return events, nil
	case err != nil:
		return nil, err
	}
	return append(events, Event{Kind: EventMovedUp, Who: moved}), nil
}

// SetState books or cancels a game; only whoever proposed it may. note,
// for a cancel only, is why, for the others. code, when not nil, is the
// access code to keep with a booking (Booked only).
func (s *Service) SetState(ctx context.Context, who, key string, id int64, state, note string, code *string) (Game, error) {
	note = strings.TrimSpace(note)
	if state != Booked && state != Cancelled || code != nil && state != Booked ||
		state == Booked && note != "" || utf8.RuneCountInString(note) > MaxNote {
		return Game{}, ErrInvalid
	}
	var c *string
	if code != nil {
		clean, err := cleanCode(*code)
		if err != nil {
			return Game{}, err
		}
		c = &clean
	}
	return s.write(ctx, who, key, "game-state", id, []any{state, c, note}, func(tx pgx.Tx, g Game) ([]Event, error) {
		if g.ProposedBy != who {
			return nil, ErrForbidden
		}
		if g.State == Cancelled {
			return nil, ErrClosed
		}
		if state == Cancelled && s.locked(g) {
			return nil, ErrLocked
		}
		if g.State == state {
			if c == nil {
				return nil, nil
			}
			return setCode(ctx, tx, g, *c)
		}
		_, err := tx.Exec(ctx, `
			UPDATE games SET state = $2, booked_at = CASE WHEN $2 = 'booked' THEN coalesce(booked_at, now()) ELSE booked_at END,
			       code = CASE WHEN $3::boolean THEN nullif($4, '') ELSE code END,
			       cancel_note = nullif($5, ''),
			       booked_by = CASE WHEN $2 = 'booked' THEN NULL ELSE booked_by END
			 WHERE id = $1`, id, state, c != nil, deref(c), note)
		if err != nil {
			return nil, err
		}
		kind := EventBooked
		if state == Cancelled {
			kind = EventCancelled
		}
		return []Event{{Kind: kind, Who: who}}, nil
	})
}

// Book marks a proposed game booked by who, who booked it at the venue:
// whoever proposed it, or someone in it (Seb, 2026-12-03: the app books at
// Padel Ten with his login on every game he is in). Whoever booked is then
// paid the shares. A game booked already by who is left as it is;
// ErrClosed when it is cancelled or booked by someone else.
func (s *Service) Book(ctx context.Context, who, key string, id int64) (Game, error) {
	return s.book(ctx, who, key, id, false)
}

// BookWithLogin marks a proposed game booked by who after the app booked
// it at the venue with who's login: any member of its group, in the game
// or not (Seb, 2026-12-03: the app books every game of a group he is in).
func (s *Service) BookWithLogin(ctx context.Context, who, key string, id int64) (Game, error) {
	return s.book(ctx, who, key, id, true)
}

func (s *Service) book(ctx context.Context, who, key string, id int64, member bool) (Game, error) {
	return s.write(ctx, who, key, "game-book", id, nil, func(tx pgx.Tx, g Game) ([]Event, error) {
		if g.State == Booked && g.BookedBy == who {
			return nil, nil
		}
		if g.State != Proposed {
			return nil, ErrClosed
		}
		if err := lineup(ctx, tx, &g); err != nil {
			return nil, err
		}
		if !member && who != g.ProposedBy && !slices.ContainsFunc(g.Lineup, func(p Player) bool { return p.Email == who && p.State == In }) {
			return nil, ErrForbidden
		}
		if _, err := tx.Exec(ctx, `
			UPDATE games SET state = 'booked', booked_at = coalesce(booked_at, now()),
			       booked_by = CASE WHEN proposed_by = $2 THEN NULL ELSE $2 END, cancel_note = NULL
			 WHERE id = $1`, id, who); err != nil {
			return nil, err
		}
		return []Event{{Kind: EventBooked, Who: who}}, nil
	})
}

// Unbook sets a booked game back to proposed once its booking at the
// venue is cancelled: no longer booked, no access code; who is in stays
// in. Only whoever booked it may (Seb, 2026-12-02: cancelling at Padel
// Ten from the app). ErrClosed unless it is booked.
func (s *Service) Unbook(ctx context.Context, who, key string, id int64) (Game, error) {
	return s.write(ctx, who, key, "game-unbook", id, nil, func(tx pgx.Tx, g Game) ([]Event, error) {
		if g.BookedBy != who {
			return nil, ErrForbidden
		}
		if g.State != Booked {
			return nil, ErrClosed
		}
		if s.locked(g) {
			return nil, ErrLocked
		}
		if _, err := tx.Exec(ctx, `UPDATE games SET state = 'proposed', booked_at = NULL, code = NULL, booked_by = NULL WHERE id = $1`, id); err != nil {
			return nil, err
		}
		return []Event{{Kind: EventUnbooked, Who: who}}, nil
	})
}

// SetCode keeps code as the game's access code, empty to take it away;
// whoever proposed the game may, and whoever booked it (the app books with
// Seb's login and Padel Ten mails him the code), until its day is over. A code
// entered or changed on a booked game tells those playing (EventCode).
func (s *Service) SetCode(ctx context.Context, who, key string, id int64, code string) (Game, error) {
	clean, err := cleanCode(code)
	if err != nil {
		return Game{}, err
	}
	today := s.Window().Today
	return s.write(ctx, who, key, "game-code", id, clean, func(tx pgx.Tx, g Game) ([]Event, error) {
		booker := g.State == Booked && g.BookedBy == who && who != ""
		if err := mayChange(g, who, today); err != nil && (!booker || !errors.Is(err, ErrForbidden)) {
			return nil, err
		}
		return setCode(ctx, tx, g, clean)
	})
}

func setCode(ctx context.Context, tx pgx.Tx, g Game, code string) ([]Event, error) {
	if g.Code == code {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE games SET code = nullif($2, '') WHERE id = $1`, g.ID, code); err != nil {
		return nil, err
	}
	if code == "" || g.State != Booked {
		return nil, nil
	}
	return []Event{{Kind: EventCode, Who: g.ProposedBy}}, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SetPlayers gives a game n places; only whoever proposed it may, and never
// fewer than are in. More places let the reserves move up in order; as many
// places as are in make it full.
func (s *Service) SetPlayers(ctx context.Context, who, key string, id int64, n int) (Game, error) {
	if n < MinPlayers || n > MaxPlayers {
		return Game{}, ErrInvalid
	}
	today := s.Window().Today
	return s.write(ctx, who, key, "game-players", id, n, func(tx pgx.Tx, g Game) ([]Event, error) {
		if err := mayChange(g, who, today); err != nil {
			return nil, err
		}
		if g.Players == n {
			return nil, nil
		}
		playing, err := countHeld(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if n < playing {
			return nil, ErrPlaces
		}
		if _, err := tx.Exec(ctx, `UPDATE games SET players = $2 WHERE id = $1`, id, n); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `
			UPDATE game_players SET state = 'in' WHERE (game_id, email) IN (
				SELECT game_id, email FROM game_players WHERE game_id = $1 AND state = 'reserve'
				 ORDER BY answered_at, email LIMIT $2)
			RETURNING email`, id, n-playing)
		if err != nil {
			return nil, err
		}
		moved, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		var events []Event
		for _, m := range moved {
			events = append(events, Event{Kind: EventMovedUp, Who: m})
		}
		in, err := countIn(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if len(moved) == 0 && in == n && playing == in && g.Players > playing {
			events = append(events, Event{Kind: EventFull, Who: who})
		}
		return events, nil
	})
}

// Accept takes the reserve email in; only whoever proposed the game may.
// A full game gets one place more for them, so the court is shared by more.
func (s *Service) Accept(ctx context.Context, who, key string, id int64, email string) (Game, error) {
	today := s.Window().Today
	return s.write(ctx, who, key, "game-accept", id, email, func(tx pgx.Tx, g Game) ([]Event, error) {
		if err := mayChange(g, who, today); err != nil {
			return nil, err
		}
		var state string
		err := tx.QueryRow(ctx, `SELECT state FROM game_players WHERE game_id = $1 AND email = $2`, id, email).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && state == Out {
			return nil, ErrNotReserve
		}
		if err != nil || state == In {
			return nil, err
		}
		if state == Asked {
			return nil, ErrNotReserve
		}
		playing, err := countHeld(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if playing+1 > MaxPlayers {
			return nil, ErrPlaces
		}
		if _, err := tx.Exec(ctx, `UPDATE games SET players = greatest(players, $2) WHERE id = $1`, id, playing+1); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE game_players SET state = 'in' WHERE game_id = $1 AND email = $2`, id, email); err != nil {
			return nil, err
		}
		return []Event{{Kind: EventMovedUp, Who: email}}, nil
	})
}

// mayChange is whether who may change the places of g today.
func mayChange(g Game, who, today string) error {
	switch {
	case g.ProposedBy != who:
		return ErrForbidden
	case g.State == Cancelled || g.Day < today:
		return ErrClosed
	}
	return nil
}

func countIn(ctx context.Context, tx pgx.Tx, id int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM game_players WHERE game_id = $1 AND state = 'in'`, id).Scan(&n)
	return n, err
}

// countHeld is how many places are taken: those in, and those asked again
// after a move, whose places are kept for them.
func countHeld(ctx context.Context, tx pgx.Tx, id int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx,
		`SELECT count(*) FROM game_players WHERE game_id = $1 AND state IN ('in', 'asked')`, id).Scan(&n)
	return n, err
}

// Held is who holds a place in g: those in and those asked again.
func Held(g Game) []string {
	var out []string
	for _, p := range g.Lineup {
		if p.State == In || p.State == Asked {
			out = append(out, p.Email)
		}
	}
	return out
}

// Taken says whether venues, the latest snapshot, show the court of a
// proposed game no longer free for all of it (docs/design/games.md): taken
// elsewhere, or booked by whoever proposed it without saying Gebucht. It
// says nothing (false) for a booked or cancelled game, one that has
// started, a venue that failed or is not in the snapshot, and a day the
// site takes no bookings for yet. A court missing from a venue that
// answered counts as taken: the sites list only courts with a free time.
func Taken(g Game, venues []Venue, w Window) bool {
	if g.State != Proposed || g.Day < w.Today || (g.Day == w.Today && g.Start < w.NotBefore) {
		return false
	}
	for _, v := range venues {
		if v.ID != g.VenueID {
			continue
		}
		if v.Failed || slices.Contains(v.NotBookable, g.Day) {
			return false
		}
		for _, c := range v.Courts {
			if c.Name != g.Court {
				continue
			}
			for _, b := range blocks(c.Free) {
				if b.day == g.Day && b.from <= g.Start && g.Start+g.Minutes <= b.to {
					return false
				}
			}
		}
		return true
	}
	return false
}
