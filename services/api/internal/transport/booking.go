package transport

// Booking at Padel Ten from the app, with Seb's own login (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Booking at Padel Ten"). This first step
// opens the venue's booking form and shows what it would book; it never
// sends it.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/groups"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// Booker opens a venue's booking form with a login, and books (sites.Client).
type Booker interface {
	PreviewETennis(ctx context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Preview, error)
	BookETennis(ctx context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Booked, error)
	PreviewCancelETennis(ctx context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.CancelPreview, error)
	CancelETennis(ctx context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Cancelled, error)
}

// Ahead is how long before a game the app still books it: Padel Ten
// cancels for free until 24 hours before (Seb, 2026-12-02).
const Ahead = 24 * time.Hour

// startsAt is when g starts.
func startsAt(g games.Game) time.Time {
	d, err := time.ParseInLocation(time.DateOnly, g.Day, sites.Vienna)
	if err != nil {
		return time.Time{}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), g.Start/60, g.Start%60, 0, 0, sites.Vienna)
}

// inTime is whether g starts more than Ahead from now.
func (h *Handler) inTime(g games.Game) bool {
	now := time.Now()
	if h.Games.Now != nil {
		now = h.Games.Now()
	}
	return startsAt(g).Sub(now) > Ahead
}

// Booking is the app booking at a venue itself: the site and the owner's
// login there. Nil on the Handler is no booking at all.
type Booking struct {
	Site  Booker
	Login sites.Login
}

// canBook is whether viewer may have the app book g: the owner alone, on a
// proposed game that is not over and that they proposed or are in (Seb,
// 2026-12-03: also the others' games he plays), at a venue the app books
// at, with the login set up.
func (h *Handler) canBook(g games.Game, viewer string, w games.Window) bool {
	return h.Booking != nil && h.Owner != "" && viewer == h.Owner && (g.ProposedBy == viewer || plays(g, viewer)) &&
		g.State == games.Proposed && g.Day >= w.Today && sites.Bookable(g.VenueID)
}

// plays is whether email is in g.
func plays(g games.Game, email string) bool {
	for _, p := range g.Lineup {
		if p.Email == email {
			return p.State == games.In
		}
	}
	return false
}

// canCancel is whether viewer may have the app cancel g at the venue: the
// owner alone, on a game they booked that is not over, at a venue the app
// books at, with the login set up.
func (h *Handler) canCancel(g games.Game, viewer string, w games.Window) bool {
	return h.Booking != nil && h.Owner != "" && viewer == h.Owner && g.BookedBy == viewer &&
		g.State == games.Booked && g.Day >= w.Today && sites.Bookable(g.VenueID)
}

// bookingCan is what the app may do at the venue for a viewer of a game,
// whether it books the game by itself once every place is taken, and
// whether the game is locked (games.ErrLocked).
type bookingCan struct{ book, cancel, auto, locked bool }

// bookingCan reads it; on is whether the owner left the app's own booking
// on (games.AutoBooking), grp the game's group with its members.
func (h *Handler) bookingCan(g games.Game, grp groups.Group, viewer string, w games.Window, on bool) bookingCan {
	auto := on && h.autoKind(g) && slices.ContainsFunc(grp.List, func(m groups.Member) bool { return m.Email == h.Owner })
	return bookingCan{book: h.canBook(g, viewer, w), cancel: h.canCancel(g, viewer, w) && !h.Games.Locked(g), auto: auto,
		locked: h.Games.Locked(g)}
}

// autoOn is whether the app books by itself, false when that cannot be read.
func (h *Handler) autoOn(ctx context.Context) bool {
	on, err := h.Games.AutoBooking(ctx)
	if err != nil {
		h.Log.ErrorContext(ctx, "reading the auto-booking switch", "error", err)
	}
	return on && err == nil
}

// bookable is the game when email may have the app book it, or a problem
// already written.
func (h *Handler) bookable(w http.ResponseWriter, r *http.Request, email string, id int64) (games.Game, bool) {
	g, err := h.Games.Get(r.Context(), email, id)
	if err != nil {
		h.gameError(w, r, err)
		return games.Game{}, false
	}
	if email != h.Owner || g.ProposedBy != email && !plays(g, email) {
		h.gameError(w, r, games.ErrForbidden)
		return games.Game{}, false
	}
	if !h.canBook(g, email, h.Games.Window()) {
		problem.Write(w, problem.New(http.StatusConflict, "booking-off", "The app does not book this game",
			"Only proposed games at Padel Ten, with the login set up."))
		return games.Game{}, false
	}
	return g, true
}

// cancellable is the game when email may have the app cancel it at the
// venue, or a problem already written.
func (h *Handler) cancellable(w http.ResponseWriter, r *http.Request, email string, id int64) (games.Game, bool) {
	g, err := h.Games.Get(r.Context(), email, id)
	if err != nil {
		h.gameError(w, r, err)
		return games.Game{}, false
	}
	if email != h.Owner || g.BookedBy != email {
		h.gameError(w, r, games.ErrForbidden)
		return games.Game{}, false
	}
	if !h.canCancel(g, email, h.Games.Window()) {
		problem.Write(w, problem.New(http.StatusConflict, "booking-off", "The app does not cancel this game",
			"Only booked games at Padel Ten, with the login set up."))
		return games.Game{}, false
	}
	return g, true
}

// PreviewCancel looks up the game's reservation in the venue's booking
// page. Nothing is sent that cancels.
func (h *Handler) PreviewCancel(w http.ResponseWriter, r *http.Request, id gen.GameId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, ok := h.cancellable(w, r, email, id)
	if !ok {
		return
	}
	p, err := h.Booking.Site.PreviewCancelETennis(r.Context(), g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	if err != nil {
		h.siteProblem(w, r, g, "cancel preview failed", err)
		return
	}
	h.Log.InfoContext(r.Context(), "cancel preview", "game", g.ID, "found", p.Found, "id", p.ID, "cancellable", p.Cancellable, "clues", p.Clues)
	writeJSON(w, http.StatusOK, gen.CancelPreview{Found: p.Found, Cancellable: p.Found && p.Cancellable && h.inTime(g)})
}

// CancelBooking cancels the game's reservation at the venue with the
// owner's login and sets the game back to proposed.
func (h *Handler) CancelBooking(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.CancelBookingParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, ok := h.cancellable(w, r, email, id)
	if !ok {
		return
	}
	if !h.inTime(g) {
		problem.Write(w, problem.New(http.StatusConflict, "too-late", "Less than 24 hours before the game",
			"Padel Ten refunds in full only until 24 hours before; cancel on its own page."))
		return
	}
	done, err := h.Booking.Site.CancelETennis(r.Context(), g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	if err != nil {
		h.siteProblem(w, r, g, "cancel failed", err)
		return
	}
	h.Log.InfoContext(r.Context(), "cancelled at the venue", "game", g.ID, "venue", g.VenueID, "said", done.Message)
	back, err := h.Games.Unbook(r.Context(), email, params.IdempotencyKey.String(), id)
	if err != nil {
		h.Log.ErrorContext(r.Context(), "cancelled at the venue but not set back", "game", g.ID, "error", err)
	}
	h.answerGame(w, r, http.StatusOK, email, back, err)
}

// siteProblem answers a booking site's failure.
func (h *Handler) siteProblem(w http.ResponseWriter, r *http.Request, g games.Game, what string, err error) {
	var site *sites.SiteError
	if errors.Is(err, sites.ErrNoReservation) {
		problem.Write(w, problem.New(http.StatusConflict, "no-reservation", "The venue has no reservation there", ""))
		return
	}
	if errors.Is(err, sites.ErrSlotGone) {
		problem.Write(w, problem.New(http.StatusConflict, "court-gone", "The court is no longer free", siteWords(site, err)))
		return
	}
	h.Log.WarnContext(r.Context(), what, "game", g.ID, "error", err)
	problem.Write(w, problem.New(http.StatusBadGateway, "booking-site", "The booking site refused", siteWords(site, err)))
}

// PreviewBooking opens the venue's booking form for the game and reads what
// it would book. Nothing is sent that books.
func (h *Handler) PreviewBooking(w http.ResponseWriter, r *http.Request, id gen.GameId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, ok := h.bookable(w, r, email, id)
	if !ok {
		return
	}
	p, err := h.Booking.Site.PreviewETennis(r.Context(), g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	if err != nil {
		h.siteProblem(w, r, g, "booking preview failed", err)
		return
	}
	// The form's shape: field names and kinds only, never options (a list
	// of players would carry names).
	shape := make([]any, 0, 2*len(p.Fields))
	for _, f := range p.Fields {
		shape = append(shape, f.Name, map[string]any{"kind": f.Kind, "required": f.Required, "options": len(f.Options)})
	}
	h.Log.InfoContext(r.Context(), "booking preview", "game", g.ID, "court", p.CourtID, "slots", p.Slots,
		"action", p.Action, "ends", p.Ends, "pays", p.Pays != "", "fields", shape, "clues", p.Clues)
	bookable := p.Ends != "" && p.Pays != "" && h.inTime(g)
	out := gen.BookingPreview{Prices: nonNil(p.Prices), Payments: nonNil(p.Payments), Durations: nonNil(p.Durations),
		Notes: nonNil(p.Notes), Fields: make([]gen.BookingField, len(p.Fields)), Bookable: &bookable}
	for i, f := range p.Fields {
		out.Fields[i] = gen.BookingField{Name: f.Name, Kind: f.Kind, Required: f.Required}
		if len(f.Options) > 0 {
			out.Fields[i].Options = &f.Options
		}
	}
	out.Credit, out.Action, out.Ends, out.Pays = some(p.Credit), some(p.Action), some(p.Ends), some(p.Pays)
	writeJSON(w, http.StatusOK, out)
}

// BookGame books the game at the venue with the owner's login, paid from
// their Spielguthaben, and marks it booked.
func (h *Handler) BookGame(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.BookGameParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, ok := h.bookable(w, r, email, id)
	if !ok {
		return
	}
	if !h.inTime(g) {
		problem.Write(w, problem.New(http.StatusConflict, "too-late", "Less than 24 hours before the game",
			"Padel Ten cancels for free only until 24 hours before; book on its own page."))
		return
	}
	done, err := h.Booking.Site.BookETennis(r.Context(), g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	if err != nil {
		h.siteProblem(w, r, g, "booking failed", err)
		return
	}
	h.Log.InfoContext(r.Context(), "booked at the venue", "game", g.ID, "venue", g.VenueID, "said", done.Message)
	h.sawCredit(r.Context(), g, done)
	booked, err := h.Games.Book(r.Context(), email, params.IdempotencyKey.String(), id)
	if err != nil {
		h.Log.ErrorContext(r.Context(), "booked at the venue but not marked booked", "game", g.ID, "error", err)
	}
	h.answerGame(w, r, http.StatusOK, email, booked, err)
}

// siteWords is the booking site's own words in err, or none.
func siteWords(site *sites.SiteError, err error) string {
	if errors.As(err, &site) {
		return site.Message
	}
	return ""
}

// some is s, or nil when empty.
func some(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
