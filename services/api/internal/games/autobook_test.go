package games_test

import (
	"errors"
	"testing"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
)

// What the app's own booking reads (booking-sites.md): who is in the
// group, the owner's switch, and the credit the venue showed.
func TestAutoBooking(t *testing.T) {
	s, _, group := setup(t)
	ctx := t.Context()
	if in, err := s.Member(ctx, group, anna); err != nil || !in {
		t.Errorf("anna not a member: %v %v", in, err)
	}
	if in, err := s.Member(ctx, group, "nobody@example.at"); err != nil || in {
		t.Errorf("a stranger a member: %v %v", in, err)
	}
	if on, err := s.AutoBooking(ctx); err != nil || !on {
		t.Errorf("off before anyone said so: %v %v", on, err)
	}
	for _, want := range []bool{false, false, true} {
		if err := s.SetAutoBooking(ctx, anna, want); err != nil {
			t.Fatal(err)
		}
		if on, err := s.AutoBooking(ctx); err != nil || on != want {
			t.Errorf("switched to %v, reads %v %v", want, on, err)
		}
	}

	if _, err := s.LatestCredit(ctx); !errors.Is(err, games.ErrNoCredit) {
		t.Errorf("credit before any booking: %v", err)
	}
	g := propose(t, s, group)
	if err := s.SawCredit(ctx, g, 15000); err != nil {
		t.Fatal(err)
	}
	c, err := s.LatestCredit(ctx)
	if err != nil || c.Before != 15000 || c.Game != g.ID || c.After() != 15000-*g.PriceCents {
		t.Errorf("credit: %+v %v", c, err)
	}
	if (games.Credit{Before: 500}).After() != 500 {
		t.Error("no price takes something off")
	}
}
