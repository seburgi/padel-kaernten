package transport

// Booking at Padel Ten from the app, with Seb's own login (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Booking at Padel Ten"). This first step
// opens the venue's booking form and shows what it would book; it never
// sends it.

import (
	"context"
	"errors"
	"net/http"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// Booker opens a venue's booking form with a login (sites.Client).
type Booker interface {
	PreviewETennis(ctx context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Preview, error)
}

// Booking is the app booking at a venue itself: the site and the owner's
// login there. Nil on the Handler is no booking at all.
type Booking struct {
	Site  Booker
	Login sites.Login
}

// canBook is whether viewer may have the app book g: the owner alone, on a
// proposed game of theirs that is not over, at a venue the app books at,
// with the login set up.
func (h *Handler) canBook(g games.Game, viewer string, w games.Window) bool {
	return h.Booking != nil && h.Owner != "" && viewer == h.Owner && g.ProposedBy == viewer &&
		g.State == "proposed" && g.Day >= w.Today && sites.Bookable(g.VenueID)
}

// PreviewBooking opens the venue's booking form for the game and reads what
// it would book. Nothing is sent that books.
func (h *Handler) PreviewBooking(w http.ResponseWriter, r *http.Request, id gen.GameId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, err := h.Games.Get(r.Context(), email, id)
	if err != nil {
		h.gameError(w, r, err)
		return
	}
	if email != h.Owner || g.ProposedBy != email {
		h.gameError(w, r, games.ErrForbidden)
		return
	}
	if !h.canBook(g, email, h.Games.Window()) {
		problem.Write(w, problem.New(http.StatusConflict, "booking-off", "The app does not book this game",
			"Only proposed games at Padel Ten, with the login set up."))
		return
	}
	p, err := h.Booking.Site.PreviewETennis(r.Context(), g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	var site *sites.SiteError
	switch {
	case err == nil:
	case errors.Is(err, sites.ErrSlotGone):
		problem.Write(w, problem.New(http.StatusConflict, "court-gone", "The court is no longer free", siteWords(site, err)))
		return
	default:
		h.Log.WarnContext(r.Context(), "booking preview failed", "game", g.ID, "error", err)
		problem.Write(w, problem.New(http.StatusBadGateway, "booking-site", "The booking site did not open the form", siteWords(site, err)))
		return
	}
	// The form's shape, for the step that will send it: field names and
	// kinds only, never options (a list of players would carry names).
	shape := make([]any, 0, 2*len(p.Fields))
	for _, f := range p.Fields {
		shape = append(shape, f.Name, map[string]any{"kind": f.Kind, "required": f.Required, "options": len(f.Options)})
	}
	h.Log.InfoContext(r.Context(), "booking preview", "game", g.ID, "court", p.CourtID, "slots", p.Slots,
		"action", p.Action, "payments", p.Payments, "durations", p.Durations, "prices", p.Prices, "fields", shape)
	out := gen.BookingPreview{Prices: nonNil(p.Prices), Payments: nonNil(p.Payments), Durations: nonNil(p.Durations),
		Notes: nonNil(p.Notes), Fields: make([]gen.BookingField, len(p.Fields))}
	for i, f := range p.Fields {
		out.Fields[i] = gen.BookingField{Name: f.Name, Kind: f.Kind, Required: f.Required}
		if len(f.Options) > 0 {
			out.Fields[i].Options = &f.Options
		}
	}
	if p.Credit != "" {
		out.Credit = &p.Credit
	}
	if p.Action != "" {
		out.Action = &p.Action
	}
	writeJSON(w, http.StatusOK, out)
}

// siteWords is the booking site's own words in err, or none.
func siteWords(site *sites.SiteError, err error) string {
	if errors.As(err, &site) {
		return site.Message
	}
	return ""
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
