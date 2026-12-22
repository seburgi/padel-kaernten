package games

// The Konto (docs/design/konto.md, Seb 2026-12-03): instead of paying each
// game's share, everyone has a running account with whoever paid for
// them. Shares of a game go on the accounts once it is over, expenses
// after it (a round of drinks) when someone enters them, payments when
// the payer or the receiver enters them. Rows are never changed: a change
// to an amount is a row of its own, so everyone sees how a sum came about.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/seburgi/padel-kaernten/services/api/internal/platform/idempotency"
)

// Kinds of movement (Entry.Kind).
const (
	KindShare    = "share"
	KindExpense  = "expense"
	KindPayment  = "payment"
	KindRejected = "rejected"
	KindChange   = "change"
	// KindComing is a share of a booked game that is not over yet: not on
	// the account, only shown (Service.Coming).
	KindComing = "coming"
)

// MaxCents is the most one amount may be: 1000 €.
const MaxCents = 100000

// EventExpense is an expense entered on a game; Who is whoever paid it.
const EventExpense = "expense"

// EventKontoChanged is a share or a part changed on a game; Who changed it.
const EventKontoChanged = "konto-changed"

var (
	// ErrNotTakingPart means only those who took part in the game may.
	ErrNotTakingPart = errors.New("not taking part in the game")
	// ErrNotCreditor means only whoever the money went to may.
	ErrNotCreditor = errors.New("only whoever received it may")
	// ErrNoEntry means there is no such movement for the person.
	ErrNoEntry = errors.New("no such entry")
)

// Entry is one movement between two people. Cents is how much more Debtor
// owes Creditor (negative: less); Now is a share's or part's amount with
// its changes, Rejected a payment the creditor said never came.
type Entry struct {
	ID                int64
	Debtor, Creditor  string
	Cents, Now        int
	Kind              string
	GameID, ExpenseID int64
	Ref               int64
	Note              string
	By                string
	At                time.Time
	Rejected          bool
	// Game's day, start, venue and court, when it is a game's.
	Day, VenueName string
	Start          int
}

// Late is how close to its start a booked game is locked (Seb,
// 2026-12-03): whoever is in then pays, and nobody in may leave it, call
// it off or move it any more.
const Late = 24 * time.Hour

// startsAt is when g starts, in Vienna.
func startsAt(g Game) time.Time {
	d, err := time.ParseInLocation(time.DateOnly, g.Day, vienna)
	if err != nil {
		return time.Time{}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), g.Start/60, g.Start%60, 0, 0, vienna)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// locked is whether g is booked and starts within Late (ErrLocked).
func (s *Service) locked(g Game) bool {
	return g.State == Booked && startsAt(g).Sub(s.now()) < Late
}

// Locked is whether g is booked and starts within Late, so nobody in may
// leave it and it can be neither called off nor moved.
func (s *Service) Locked(g Game) bool { return s.locked(g) }

// TakesPart is whether email took part in g, so may see and change its
// amounts: in it, booked or proposed it, or out too late (before games
// were locked within Late, a no then still cost the share).
func TakesPart(g Game, email string) bool {
	if email == g.ProposedBy || email == g.BookedBy {
		return true
	}
	return slices.ContainsFunc(g.Lineup, func(p Player) bool { return p.Email == email && (p.State == In || p.LateOut) })
}

// Settle puts the shares of every game on the accounts that is booked, on
// the accounts and over, once: those in and those out too late each owe
// whoever booked it the price per head (over the places). A game without a
// price puts nothing there. It is safe to run any time.
func (s *Service) Settle(ctx context.Context) error {
	w := s.Window()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM games g WHERE konto AND state = 'booked' AND settled_at IS NULL
			AND (day < $1::date OR day = $1::date AND start_min + minutes <= $2) FOR UPDATE SKIP LOCKED`, w.Today, w.NotBefore)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.Exec(ctx, `
				INSERT INTO konto_entries (debtor, creditor, cents, kind, game_id, written_by)
				SELECT p.email, coalesce(g.booked_by, g.proposed_by), (g.price_cents + g.players / 2) / g.players, 'share', g.id, 'app'
				  FROM games g JOIN game_players p ON p.game_id = g.id
				 WHERE g.id = $1 AND g.price_cents IS NOT NULL AND (p.state = 'in' OR p.late_out)
				   AND p.email <> coalesce(g.booked_by, g.proposed_by)
				ON CONFLICT DO NOTHING`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE games SET settled_at = now() WHERE id = $1`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// entryColumns reads an entry with its amount now and its game.
const entryColumns = `e.id, e.debtor, e.creditor, e.cents,
	e.cents + coalesce((SELECT sum(c.cents) FROM konto_entries c WHERE c.ref = e.id AND c.kind = 'change'), 0),
	e.kind, coalesce(e.game_id, 0), coalesce(e.expense_id, 0), coalesce(e.ref, 0), coalesce(e.note, ''),
	e.written_by, e.written_at,
	EXISTS (SELECT 1 FROM konto_entries r WHERE r.ref = e.id AND r.kind = 'rejected'),
	coalesce(to_char(g.day, 'YYYY-MM-DD'), ''), coalesce(g.venue_name, ''), coalesce(g.start_min, 0)`

func scanEntry(r pgx.CollectableRow) (Entry, error) {
	var e Entry
	err := r.Scan(&e.ID, &e.Debtor, &e.Creditor, &e.Cents, &e.Now, &e.Kind, &e.GameID, &e.ExpenseID, &e.Ref, &e.Note,
		&e.By, &e.At, &e.Rejected, &e.Day, &e.VenueName, &e.Start)
	return e, err
}

// Konto is email's account: every movement with them, newest first (at
// most limit), and what each other person and they owe each other: a
// positive balance is what the other owes email.
func (s *Service) Konto(ctx context.Context, email string, limit int) ([]Entry, map[string]int, error) {
	if err := s.Settle(ctx); err != nil {
		return nil, nil, err
	}
	balances := map[string]int{}
	rows, err := s.pool.Query(ctx, `
		SELECT CASE WHEN creditor = $1 THEN debtor ELSE creditor END,
		       sum(CASE WHEN creditor = $1 THEN cents ELSE -cents END)
		  FROM konto_entries WHERE $1 IN (debtor, creditor) GROUP BY 1`, email)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var other string
		var cents int
		if err := rows.Scan(&other, &cents); err != nil {
			rows.Close()
			return nil, nil, err
		}
		balances[other] = cents
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+entryColumns+` FROM konto_entries e LEFT JOIN games g ON g.id = e.game_id
		WHERE $1 IN (e.debtor, e.creditor) AND e.kind <> 'change' ORDER BY e.written_at DESC, e.id DESC LIMIT $2`, email, limit)
	if err != nil {
		return nil, nil, err
	}
	entries, err := pgx.CollectRows(rows, scanEntry)
	return entries, balances, err
}

// Lines are a game's shares and expense parts with their amounts now, for
// whoever took part in it; Expenses names its expenses by id.
type Lines struct {
	Entries  []Entry
	Expenses map[int64]Expense
}

// Expense is what someone paid for others after a game.
type Expense struct {
	ID    int64
	Payer string
	Note  string
	By    string
	At    time.Time
}

// GameKonto is game id's lines, for who, who must have taken part.
func (s *Service) GameKonto(ctx context.Context, who string, id int64) (Game, Lines, error) {
	if err := s.Settle(ctx); err != nil {
		return Game{}, Lines{}, err
	}
	g, err := s.Get(ctx, who, id)
	if err != nil {
		return Game{}, Lines{}, err
	}
	if !g.Konto || !TakesPart(g, who) {
		return Game{}, Lines{}, ErrNotTakingPart
	}
	l, err := gameLines(ctx, s.pool, id)
	return g, l, err
}

func gameLines(ctx context.Context, q querier, id int64) (Lines, error) {
	rows, err := q.Query(ctx, `SELECT `+entryColumns+` FROM konto_entries e LEFT JOIN games g ON g.id = e.game_id
		WHERE e.game_id = $1 AND e.kind IN ('share', 'expense') ORDER BY e.expense_id NULLS FIRST, e.id`, id)
	if err != nil {
		return Lines{}, err
	}
	entries, err := pgx.CollectRows(rows, scanEntry)
	if err != nil {
		return Lines{}, err
	}
	rows, err = q.Query(ctx, `SELECT id, payer, note, written_by, written_at FROM expenses WHERE game_id = $1 ORDER BY id`, id)
	if err != nil {
		return Lines{}, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Expense, error) {
		var x Expense
		return x, r.Scan(&x.ID, &x.Payer, &x.Note, &x.By, &x.At)
	})
	l := Lines{Entries: entries, Expenses: map[int64]Expense{}}
	for _, x := range list {
		l.Expenses[x.ID] = x
	}
	return l, err
}

// Part is someone's part of an expense.
type Part struct {
	Email string
	Cents int
}

// AddExpense enters what payer paid for others after game id: each part
// goes on that person's account with payer. Only those who took part may,
// for those who took part; payer has no part of their own.
func (s *Service) AddExpense(ctx context.Context, who, key string, id int64, payer, note string, parts []Part) (Game, error) {
	note = strings.TrimSpace(note)
	if payer == "" {
		payer = who
	}
	if note == "" || utf8.RuneCountInString(note) > MaxNote || len(parts) == 0 {
		return Game{}, ErrInvalid
	}
	seen := map[string]bool{}
	for _, p := range parts {
		if p.Email == payer || seen[p.Email] || p.Cents <= 0 || p.Cents > MaxCents {
			return Game{}, ErrInvalid
		}
		seen[p.Email] = true
	}
	return s.write(ctx, who, key, "add-expense", id, []any{payer, note, parts}, func(tx pgx.Tx, g Game) ([]Event, error) {
		if err := lineup(ctx, tx, &g); err != nil {
			return nil, err
		}
		if !g.Konto || !TakesPart(g, who) || !TakesPart(g, payer) {
			return nil, ErrNotTakingPart
		}
		for _, p := range parts {
			if !TakesPart(g, p.Email) {
				return nil, ErrNotTakingPart
			}
		}
		var x int64
		if err := tx.QueryRow(ctx, `INSERT INTO expenses (game_id, payer, note, written_by) VALUES ($1, $2, $3, $4) RETURNING id`,
			id, payer, note, who).Scan(&x); err != nil {
			return nil, err
		}
		for _, p := range parts {
			if _, err := tx.Exec(ctx, `INSERT INTO konto_entries (debtor, creditor, cents, kind, game_id, expense_id, note, written_by)
				VALUES ($1, $2, $3, 'expense', $4, $5, $6, $7)`, p.Email, payer, p.Cents, id, x, note, who); err != nil {
				return nil, err
			}
		}
		return []Event{{Kind: EventExpense, Who: payer}}, nil
	})
}

// ChangeLine sets a share or part of game id to cents, as a change of its
// own; anyone who took part may (Seb, 2026-12-03: "Jeder Teilnehmer kann
// Beträge eines Spiels editieren"). Zero takes it off.
func (s *Service) ChangeLine(ctx context.Context, who, key string, id, entry int64, cents int) (Game, error) {
	if cents < 0 || cents > MaxCents {
		return Game{}, ErrInvalid
	}
	return s.write(ctx, who, key, "change-line", id, []any{entry, cents}, func(tx pgx.Tx, g Game) ([]Event, error) {
		if err := lineup(ctx, tx, &g); err != nil {
			return nil, err
		}
		if !g.Konto || !TakesPart(g, who) {
			return nil, ErrNotTakingPart
		}
		var debtor, creditor string
		var now int
		err := tx.QueryRow(ctx, `SELECT e.debtor, e.creditor,
				e.cents + coalesce((SELECT sum(c.cents) FROM konto_entries c WHERE c.ref = e.id AND c.kind = 'change'), 0)
			  FROM konto_entries e WHERE e.id = $1 AND e.game_id = $2 AND e.kind IN ('share', 'expense') FOR UPDATE`,
			entry, id).Scan(&debtor, &creditor, &now)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoEntry
		}
		if err != nil || now == cents {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO konto_entries (debtor, creditor, cents, kind, game_id, ref, written_by)
			VALUES ($1, $2, $3, 'change', $4, $5, $6)`, debtor, creditor, cents-now, id, entry, who); err != nil {
			return nil, err
		}
		return []Event{{Kind: EventKontoChanged, Who: who}}, nil
	})
}

// Pay enters money that went from one person to another: who is one of
// them (the payer saying they paid, or the receiver saying it came), other
// the other; toOther is whether it went from who to other. It counts at
// once (Seb, 2026-12-03: "sofort gutschreiben"); the receiver may reject
// it. Answers the entry.
func (s *Service) Pay(ctx context.Context, who, key, other string, toOther bool, cents int, note string) (Entry, error) {
	note = strings.TrimSpace(note)
	if other == "" || other == who || cents <= 0 || cents > MaxCents || utf8.RuneCountInString(note) > MaxNote {
		return Entry{}, ErrInvalid
	}
	debtor, creditor := other, who
	if toOther {
		debtor, creditor = who, other
	}
	hash, err := idempotency.Hash("konto-pay", []any{other, toOther, cents, note})
	if err != nil {
		return Entry{}, err
	}
	var id int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		claim, err := idempotency.Begin(ctx, tx, key, who, "konto-pay", hash)
		if err != nil {
			return err
		}
		if claim.Replay {
			id, err = strconv.ParseInt(claim.ResourceID, 10, 64)
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO konto_entries (debtor, creditor, cents, kind, note, written_by)
			VALUES ($1, $2, $3, 'payment', nullif($4, ''), $5) RETURNING id`, debtor, creditor, -cents, note, who).Scan(&id); err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, key, strconv.FormatInt(id, 10))
	})
	if err != nil {
		return Entry{}, err
	}
	return s.entry(ctx, who, id)
}

// Reject says payment id never came; only whoever it went to may, and
// only one they did not enter themselves. It counts no more.
func (s *Service) Reject(ctx context.Context, who, key string, id int64) (Entry, error) {
	hash, err := idempotency.Hash("konto-reject", id)
	if err != nil {
		return Entry{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		claim, err := idempotency.Begin(ctx, tx, key, who, "konto-reject", hash)
		if err != nil || claim.Replay {
			return err
		}
		var debtor, creditor, by string
		var cents int
		err = tx.QueryRow(ctx, `SELECT debtor, creditor, cents, written_by FROM konto_entries WHERE id = $1 AND kind = 'payment' FOR UPDATE`,
			id).Scan(&debtor, &creditor, &cents, &by)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNoEntry
		case err != nil:
			return err
		case creditor != who && debtor != who:
			return ErrNoEntry
		case creditor != who || by == who:
			return ErrNotCreditor
		}
		if _, err := tx.Exec(ctx, `INSERT INTO konto_entries (debtor, creditor, cents, kind, ref, written_by)
			VALUES ($1, $2, $3, 'rejected', $4, $5) ON CONFLICT DO NOTHING`, debtor, creditor, -cents, id, who); err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, key, strconv.FormatInt(id, 10))
	})
	if err != nil {
		return Entry{}, err
	}
	return s.entry(ctx, who, id)
}

// entry is movement id, when who is in it.
func (s *Service) entry(ctx context.Context, who string, id int64) (Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+entryColumns+` FROM konto_entries e LEFT JOIN games g ON g.id = e.game_id
		WHERE e.id = $1 AND $2 IN (e.debtor, e.creditor)`, id, who)
	if err != nil {
		return Entry{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEntry)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNoEntry
	}
	return e, err
}

// Coming is what email's account will get from booked games that are not
// over yet (Seb, 2026-12-22: shown before as "kommt nach dem Spiel"): the
// share each player in owes whoever booked, as Settle will write it, by
// game and then debtor. Nothing of it is on the account yet.
func (s *Service) Coming(ctx context.Context, email string) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.email, coalesce(g.booked_by, g.proposed_by), (g.price_cents + g.players / 2) / g.players,
		       g.id, g.day::text, g.venue_name, g.start_min
		  FROM games g JOIN game_players p ON p.game_id = g.id
		 WHERE g.konto AND g.state = 'booked' AND g.settled_at IS NULL AND g.price_cents IS NOT NULL
		   AND (p.state = 'in' OR p.late_out) AND p.email <> coalesce(g.booked_by, g.proposed_by)
		   AND $1 IN (p.email, coalesce(g.booked_by, g.proposed_by))
		 ORDER BY g.day, g.start_min, g.id, p.email`, email)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		e := Entry{Kind: KindComing, By: "app"}
		err := r.Scan(&e.Debtor, &e.Creditor, &e.Cents, &e.GameID, &e.Day, &e.VenueName, &e.Start)
		e.Now = e.Cents
		return e, err
	})
}
