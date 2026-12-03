package games_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
)

func paid(g games.Game) []string {
	var out []string
	for _, p := range g.Lineup {
		if p.PaidAt != nil {
			out = append(out, p.Email)
		}
	}
	return out
}

func TestPaid(t *testing.T) {
	s, pool, group := setup(t)
	ctx := t.Context()
	var got []string
	s.Changed = func(_ context.Context, e games.Event) { got = append(got, e.Kind+" "+e.Who) }
	g := propose(t, s, group)
	oldGame(t, pool, g.ID)
	for _, who := range []string{bert, carla, emil, dora} {
		if _, err := s.Answer(ctx, who, key(), g.ID, games.In); err != nil {
			t.Fatal(err)
		}
	}
	// Not booked yet, and not over: nothing to pay.
	if _, err := s.Paid(ctx, bert, key(), g.ID, bert, true); !errors.Is(err, games.ErrNotDue) {
		t.Errorf("proposed: %v", err)
	}
	if _, err := s.SetState(ctx, anna, key(), g.ID, games.Booked, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Paid(ctx, bert, key(), g.ID, bert, true); !errors.Is(err, games.ErrNotDue) {
		t.Errorf("before it ends: %v", err)
	}
	// 18:30–20:00 in Vienna; at 20:00 it is over.
	s.Now = func() time.Time { return time.Date(2026, 10, 29, 19, 0, 0, 0, time.UTC) }
	g, err := s.Get(ctx, anna, g.ID)
	if err != nil || !g.PayDue(s.Window()) || !reflect.DeepEqual(games.Owing(g), []string{bert, carla, emil}) {
		t.Fatalf("due: %v %v %v", g.PayDue(s.Window()), games.Owing(g), err)
	}
	got = nil

	if _, err := s.Paid(ctx, carla, key(), g.ID, bert, true); !errors.Is(err, games.ErrForbidden) {
		t.Errorf("carla for bert: %v", err)
	}
	if _, err := s.Paid(ctx, anna, key(), g.ID, anna, true); !errors.Is(err, games.ErrNotPlaying) {
		t.Errorf("whoever booked: %v", err)
	}
	if _, err := s.Paid(ctx, anna, key(), g.ID, dora, true); !errors.Is(err, games.ErrNotPlaying) {
		t.Errorf("a reserve: %v", err)
	}
	k := key()
	after, err := s.Paid(ctx, bert, k, g.ID, bert, true)
	if err != nil || !reflect.DeepEqual(paid(after), []string{bert}) {
		t.Fatalf("bert pays: %v %v", paid(after), err)
	}
	if _, err := s.Paid(ctx, bert, k, g.ID, bert, true); err != nil {
		t.Errorf("replay: %v", err)
	}
	if _, err := s.Paid(ctx, bert, key(), g.ID, bert, true); err != nil {
		t.Errorf("again: %v", err)
	}
	// Whoever booked says so for Carla: no push for what they said.
	after, err = s.Paid(ctx, anna, key(), g.ID, carla, true)
	if err != nil || !reflect.DeepEqual(games.Owing(after), []string{emil}) {
		t.Fatalf("anna for carla: %v %v", games.Owing(after), err)
	}
	if !reflect.DeepEqual(got, []string{"paid " + bert}) {
		t.Errorf("events: %q", got)
	}
	// Taken back.
	after, err = s.Paid(ctx, bert, key(), g.ID, bert, false)
	if err != nil || !reflect.DeepEqual(games.Owing(after), []string{bert, emil}) {
		t.Fatalf("taken back: %v %v", games.Owing(after), err)
	}

	// Days later it is still listed while someone owes, and owed.
	s.Now = func() time.Time { return time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC) }
	if list, err := s.Upcoming(ctx, emil, 0); err != nil || len(list) != 1 {
		t.Errorf("listed: %+v %v", list, err)
	}
	if owed, err := s.Owed(ctx); err != nil || len(owed) != 1 || owed[0].ID != g.ID {
		t.Errorf("owed: %+v %v", owed, err)
	}
	for _, who := range []string{bert, emil} {
		if _, err := s.Paid(ctx, who, key(), g.ID, who, true); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := s.Upcoming(ctx, emil, 0); len(list) != 0 {
		t.Errorf("all paid: %+v", list)
	}
	if owed, _ := s.Owed(ctx); len(owed) != 0 {
		t.Errorf("owed when paid: %+v", owed)
	}

	// A game from before paying was asked asks nothing.
	if _, err := pool.Exec(ctx, `UPDATE games SET pay = false WHERE id = $1`, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Paid(ctx, bert, key(), g.ID, bert, false); !errors.Is(err, games.ErrNotDue) {
		t.Errorf("old game: %v", err)
	}
}

// Someone in booked for whoever proposed (Seb, 2026-12-03: the app books
// at Padel Ten with his login on every game he is in): they are paid, and
// whoever proposed owes like the others.
func TestBook(t *testing.T) {
	s, pool, group := setup(t)
	ctx := t.Context()
	var got []string
	s.Changed = func(_ context.Context, e games.Event) { got = append(got, e.Kind+" "+e.Who) }
	g := propose(t, s, group)
	oldGame(t, pool, g.ID)
	for _, who := range []string{bert, carla, emil} {
		if _, err := s.Answer(ctx, who, key(), g.ID, games.In); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Book(ctx, dora, key(), g.ID); !errors.Is(err, games.ErrForbidden) {
		t.Errorf("dora, not in: %v", err)
	}
	if _, err := s.Book(ctx, stranger, key(), g.ID); !errors.Is(err, games.ErrNotFound) {
		t.Errorf("stranger: %v", err)
	}
	got = nil
	k := key()
	booked, err := s.Book(ctx, bert, k, g.ID)
	if err != nil || booked.State != games.Booked || booked.BookedBy != bert || booked.BookedAt == nil || !booked.Sees(bert) {
		t.Fatalf("bert books: %+v %v", booked, err)
	}
	if _, err := s.Book(ctx, bert, k, g.ID); err != nil {
		t.Errorf("replay: %v", err)
	}
	if _, err := s.Book(ctx, bert, key(), g.ID); err != nil {
		t.Errorf("again: %v", err)
	}
	if _, err := s.Book(ctx, carla, key(), g.ID); !errors.Is(err, games.ErrClosed) {
		t.Errorf("carla books it too: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"booked " + bert}) {
		t.Errorf("events: %q", got)
	}

	// Over: everyone but bert owes him, anna who proposed it too.
	before := s.Now
	s.Now = func() time.Time { return time.Date(2026, 10, 29, 19, 0, 0, 0, time.UTC) }
	if g, _ = s.Get(ctx, anna, g.ID); !reflect.DeepEqual(games.Owing(g), []string{anna, carla, emil}) {
		t.Errorf("owing: %v", games.Owing(g))
	}
	if list, _ := s.Upcoming(ctx, anna, group); len(list) != 1 {
		t.Errorf("not listed while owed: %d", len(list))
	}
	if _, err := s.Paid(ctx, anna, key(), g.ID, carla, true); !errors.Is(err, games.ErrForbidden) {
		t.Errorf("anna for carla: %v", err)
	}
	got = nil
	if _, err := s.Paid(ctx, anna, key(), g.ID, anna, true); err != nil {
		t.Errorf("anna pays: %v", err)
	}
	after, err := s.Paid(ctx, bert, key(), g.ID, carla, true)
	if err != nil || !reflect.DeepEqual(games.Owing(after), []string{emil}) {
		t.Errorf("bert for carla: %v %v", games.Owing(after), err)
	}
	if !reflect.DeepEqual(got, []string{"paid " + anna}) {
		t.Errorf("paid events: %q", got)
	}
	s.Now = before

	// Only whoever booked sets it back, and then whoever proposed books.
	g2 := propose(t, s, group)
	_, _ = s.Answer(ctx, bert, key(), g2.ID, games.In)
	if _, err := s.Book(ctx, bert, key(), g2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unbook(ctx, anna, key(), g2.ID); !errors.Is(err, games.ErrForbidden) {
		t.Errorf("anna unbooks bert's booking: %v", err)
	}
	back, err := s.Unbook(ctx, bert, key(), g2.ID)
	if err != nil || back.State != games.Proposed || back.BookedBy != anna {
		t.Fatalf("bert unbooks: %+v %v", back, err)
	}
	mine, err := s.Book(ctx, anna, key(), g2.ID)
	if err != nil || mine.BookedBy != anna {
		t.Errorf("anna books: %+v %v", mine, err)
	}
}

// oldGame makes id a game from before the accounts, which asks who paid
// (docs/design/konto.md: new games go on the accounts instead).
func oldGame(t *testing.T, pool *pgxpool.Pool, id int64) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE games SET pay = true, konto = false WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}
