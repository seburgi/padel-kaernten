package transport

// The owner's Spielguthaben at Padel Ten (Seb, 2026-12-03; docs/design/
// booking-sites.md, "Spielguthaben"): the booking form names it before
// each booking, so the app keeps what it saw with every booking it makes
// and shows the owner the credit after it.

import (
	"context"
	"errors"
	"net/http"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// sawCredit keeps the credit the booking form showed before the app booked
// g; a form that named none, or a failed write, only logs.
func (h *Handler) sawCredit(ctx context.Context, g games.Game, done sites.Booked) {
	if done.Credit == nil {
		h.Log.WarnContext(ctx, "booked without seeing the credit", "game", g.ID)
		return
	}
	if err := h.Games.SawCredit(ctx, g, *done.Credit); err != nil {
		h.Log.ErrorContext(ctx, "keeping the credit", "error", err, "game", g.ID)
	}
}

// GetBookingCredit is the owner's credit at the venue as the app last saw it.
func (h *Handler) GetBookingCredit(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.owner(w, r); !ok {
		return
	}
	c, err := h.Games.LatestCredit(r.Context())
	if errors.Is(err, games.ErrNoCredit) || err == nil && h.Booking == nil {
		problem.Write(w, problem.New(http.StatusNotFound, "no-credit", "The app has not booked anywhere yet", ""))
		return
	}
	if err != nil {
		h.internal(w, r, "reading the credit", err)
		return
	}
	out := gen.BookingCredit{VenueName: c.VenueName, SeenAt: c.At,
		Credit: gen.Money{Amount: c.After(), Currency: "EUR"}, Before: gen.Money{Amount: c.Before, Currency: "EUR"}}
	if c.Game != 0 {
		out.GameId = &c.Game
	}
	writeJSON(w, http.StatusOK, out)
}
