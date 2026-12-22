package games_test

import (
	"errors"
	"testing"
	"time"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
)

// The Konto (konto.md): shares go on the accounts once a booked game is
// over, a game within 24 hours is locked, those who took part change
// amounts and enter expenses, payments count at once and the receiver may
// reject one the payer entered.
func TestKonto(t *testing.T) {
	s, _, group := setup(t)
	ctx := t.Context()
	g := propose(t, s, group)
	if !g.Konto || g.Pay {
		t.Fatalf("a new game is on the accounts, not paid by hand: %+v", g)
	}
	for _, who := range []string{bert, carla, emil, dora} {
		if _, err := s.Answer(ctx, who, key(), g.ID, games.In); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetState(ctx, anna, key(), g.ID, games.Booked, "", nil); err != nil {
		t.Fatal(err)
	}
	// The day before, carla says no: dora takes her place.
	g, err := s.Answer(ctx, carla, key(), g.ID, games.Out)
	if err != nil || states(g)[dora] != games.In {
		t.Fatalf("carla out: %v %v", states(g), err)
	}
	// 16:00, the game at 18:30: locked. Emil may not leave, nor may anna
	// take him out, call it off, move it or unbook it (Seb, 2026-12-03).
	s.Now = func() time.Time { return time.Date(2026, 10, 29, 15, 0, 0, 0, time.UTC) }
	if !s.Locked(g) {
		t.Error("not locked within 24 hours")
	}
	if _, err := s.Answer(ctx, emil, key(), g.ID, games.Out); !errors.Is(err, games.ErrLocked) {
		t.Errorf("emil leaves: %v", err)
	}
	if _, err := s.Remove(ctx, anna, key(), g.ID, emil); !errors.Is(err, games.ErrLocked) {
		t.Errorf("anna takes emil out: %v", err)
	}
	if _, err := s.SetState(ctx, anna, key(), g.ID, games.Cancelled, "", nil); !errors.Is(err, games.ErrLocked) {
		t.Errorf("anna calls it off: %v", err)
	}
	if _, err := s.Move(ctx, anna, key(), g.ID, games.Proposal{VenueID: "villach", Court: "Court 1", Day: "2026-10-29", Start: 1110, Minutes: 60},
		"", []games.Venue{villach()}); !errors.Is(err, games.ErrLocked) {
		t.Errorf("anna moves it: %v", err)
	}
	if _, err := s.Unbook(ctx, anna, key(), g.ID); !errors.Is(err, games.ErrLocked) && !errors.Is(err, games.ErrForbidden) {
		t.Errorf("anna unbooks: %v", err)
	}
	if !games.TakesPart(g, emil) || games.TakesPart(g, carla) {
		t.Fatal("who takes part")
	}
	each := (*g.PriceCents + 2) / 4
	// Before the end anna sees what will come: bert, dora and emil, each
	// a share; bert sees his to anna; carla nothing.
	if c, err := s.Coming(ctx, anna); err != nil || len(c) != 3 || c[0].Debtor != bert || c[0].Creditor != anna ||
		c[0].Cents != each || c[0].Kind != games.KindComing || c[0].Day != "2026-10-29" || c[0].GameID != g.ID {
		t.Errorf("anna's coming: %+v %v", c, err)
	}
	if c, _ := s.Coming(ctx, bert); len(c) != 1 || c[0].Creditor != anna {
		t.Errorf("bert's coming: %+v", c)
	}
	if c, _ := s.Coming(ctx, carla); len(c) != 0 {
		t.Errorf("carla's coming: %+v", c)
	}

	// Not over yet: nothing on the accounts.
	if _, bal, err := s.Konto(ctx, bert, 50); err != nil || len(bal) != 0 {
		t.Fatalf("before the end: %v %v", bal, err)
	}
	if _, _, err := s.GameKonto(ctx, carla, g.ID); !errors.Is(err, games.ErrNotTakingPart) {
		t.Errorf("carla sees the game's lines: %v", err)
	}
	// 20:00 in Vienna: over.
	s.Now = func() time.Time { return time.Date(2026, 10, 29, 19, 0, 0, 0, time.UTC) }
	entries, bal, err := s.Konto(ctx, anna, 50)
	if err != nil || len(bal) != 3 || bal[bert] != each || bal[dora] != each || bal[emil] != each || len(entries) != 3 {
		t.Fatalf("anna's account: %v %d %v", bal, len(entries), err)
	}
	if _, bal, _ := s.Konto(ctx, bert, 50); bal[anna] != -each {
		t.Errorf("bert's account: %v", bal)
	}
	// Settling again changes nothing.
	if err := s.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	_, lines, err := s.GameKonto(ctx, dora, g.ID)
	if err != nil || len(lines.Entries) != 3 {
		t.Fatalf("lines: %+v %v", lines, err)
	}
	var emils int64
	for _, e := range lines.Entries {
		if e.Debtor == emil {
			emils = e.ID
		}
	}

	// Dora lets emil off; carla, who did not play, may not.
	if _, err := s.ChangeLine(ctx, carla, key(), g.ID, emils, 0); !errors.Is(err, games.ErrNotTakingPart) {
		t.Errorf("carla changes: %v", err)
	}
	if _, err := s.ChangeLine(ctx, dora, key(), g.ID, emils, 0); err != nil {
		t.Fatal(err)
	}
	if _, bal, _ := s.Konto(ctx, anna, 50); bal[emil] != 0 {
		t.Errorf("emil still owes: %v", bal)
	}
	if _, err := s.ChangeLine(ctx, dora, key(), g.ID, 999999, 0); !errors.Is(err, games.ErrNoEntry) {
		t.Errorf("no such line: %v", err)
	}

	// Bert paid a round for anna and dora.
	if _, err := s.AddExpense(ctx, bert, key(), g.ID, "", "Getränke", []games.Part{{Email: anna, Cents: 400}, {Email: carla, Cents: 400}}); !errors.Is(err, games.ErrNotTakingPart) {
		t.Errorf("carla in an expense: %v", err)
	}
	if _, err := s.AddExpense(ctx, bert, key(), g.ID, "", "Getränke", []games.Part{{Email: bert, Cents: 400}}); !errors.Is(err, games.ErrInvalid) {
		t.Errorf("the payer's own part: %v", err)
	}
	if _, err := s.AddExpense(ctx, bert, key(), g.ID, "", "Getränke", []games.Part{{Email: anna, Cents: 400}, {Email: dora, Cents: 400}}); err != nil {
		t.Fatal(err)
	}
	if _, bal, _ := s.Konto(ctx, anna, 50); bal[bert] != each-400 {
		t.Errorf("anna and bert: %v", bal)
	}

	// Bert transfers 50 €; it counts at once, and a retry counts once.
	k := key()
	p, err := s.Pay(ctx, bert, k, anna, true, 5000, "Überweisung")
	if err != nil || p.Debtor != bert || p.Creditor != anna || p.Cents != -5000 {
		t.Fatalf("pay: %+v %v", p, err)
	}
	if again, err := s.Pay(ctx, bert, k, anna, true, 5000, "Überweisung"); err != nil || again.ID != p.ID {
		t.Errorf("replay: %+v %v", again, err)
	}
	if _, bal, _ := s.Konto(ctx, anna, 50); bal[bert] != each-400-5000 {
		t.Errorf("after paying: %v", bal)
	}
	if _, err := s.Pay(ctx, bert, key(), bert, true, 100, ""); !errors.Is(err, games.ErrInvalid) {
		t.Errorf("paying oneself: %v", err)
	}
	// Only anna may say it never came.
	if _, err := s.Reject(ctx, bert, key(), p.ID); !errors.Is(err, games.ErrNotCreditor) {
		t.Errorf("bert rejects: %v", err)
	}
	if _, err := s.Reject(ctx, dora, key(), p.ID); !errors.Is(err, games.ErrNoEntry) {
		t.Errorf("dora rejects: %v", err)
	}
	if r, err := s.Reject(ctx, anna, key(), p.ID); err != nil || !r.Rejected {
		t.Fatalf("anna rejects: %+v %v", r, err)
	}
	if _, err := s.Reject(ctx, anna, key(), p.ID); err != nil {
		t.Errorf("again: %v", err)
	}
	if _, bal, _ := s.Konto(ctx, anna, 50); bal[bert] != each-400 {
		t.Errorf("after rejecting: %v", bal)
	}
	// Anna got 10 € cash from dora; she cannot reject what she entered.
	cash, err := s.Pay(ctx, anna, key(), dora, false, 1000, "bar")
	if err != nil || cash.Debtor != dora {
		t.Fatalf("received: %+v %v", cash, err)
	}
	if _, err := s.Reject(ctx, anna, key(), cash.ID); !errors.Is(err, games.ErrNotCreditor) {
		t.Errorf("rejecting one's own: %v", err)
	}
	if _, bal, _ := s.Konto(ctx, dora, 50); bal[anna] != -(each-1000) || bal[bert] != -400 {
		t.Errorf("dora: %v", bal)
	}
}
