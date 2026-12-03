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

// GetAutoBooking is GET /api/v1/booking/auto: whether the app books by
// itself (autobook.go), for the owner alone.
func (h *Handler) GetAutoBooking(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.owner(w, r); !ok {
		return
	}
	on, err := h.Games.AutoBooking(r.Context())
	if err != nil {
		h.internal(w, r, "reading the auto-booking switch", err)
		return
	}
	writeJSON(w, http.StatusOK, gen.AutoBooking{On: on})
}

// SetAutoBooking is PUT /api/v1/booking/auto, the owner's switch for the
// app's own booking. Saying the same twice changes nothing, so the key is
// not kept.
func (h *Handler) SetAutoBooking(w http.ResponseWriter, r *http.Request, _ gen.SetAutoBookingParams) {
	email, ok := h.owner(w, r)
	if !ok {
		return
	}
	var body gen.AutoBooking
	if !decode(w, r, &body) {
		return
	}
	if err := h.Games.SetAutoBooking(r.Context(), email, body.On); err != nil {
		h.internal(w, r, "switching auto-booking", err)
		return
	}
	h.Log.InfoContext(r.Context(), "auto-booking switched", "on", body.On)
	writeJSON(w, http.StatusOK, body)
}
