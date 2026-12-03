package transport

// Cancelling along at Padel Ten (Seb, 2026-12-03; docs/design/
// booking-sites.md, "Cancelling along"): a game the owner's login booked
// there that whoever proposed it calls off, or moves to another time, day,
// or venue, no longer needs that reservation. The app cancels it with the
// owner's login while that is still free (more than Ahead before the game),
// and tells the owner either way, so no reservation is left on his credit
// unnoticed. Another court at the same time keeps the game booked, so the
// app cancels nothing then and only tells the owner to change it there.

import (
	"context"
	"errors"
	"fmt"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
)

// heldAtVenue is whether before holds a reservation made with the owner's
// login: booked by him (by hand or by the app) at a venue the app books at.
func (h *Handler) heldAtVenue(before games.Game) bool {
	return h.Booking != nil && h.Owner != "" && before.State == games.Booked && before.BookedBy == h.Owner &&
		sites.Bookable(before.VenueID)
}

// release cancels before's reservation at the venue once a write made it
// after, when it held one and no longer needs it; it never fails the
// write. The owner hears what happened.
func (h *Handler) release(ctx context.Context, before, after games.Game) {
	if !h.heldAtVenue(before) {
		return
	}
	when := whenText(before.Day, before.Start)
	tag := fmt.Sprintf("release-%d-%s-%d-%s", before.ID, before.Day, before.Start, before.Court)
	if after.State == games.Booked {
		if after.Court != before.Court {
			h.tellOwner(ctx, tag, before, "Anderer Platz: "+when,
				fmt.Sprintf("Das Spiel ist jetzt auf %s, reserviert ist bei %s aber noch %s. Bitte dort umbuchen.",
					after.Court, before.VenueName, before.Court))
		}
		return
	}
	what := "abgesagt"
	if after.State != games.Cancelled {
		what = "verschoben"
	}
	if !h.inTime(before) {
		h.Log.InfoContext(ctx, "release: too late", "game", before.ID)
		h.tellOwner(ctx, tag, before, "Reservierung bleibt: "+when,
			fmt.Sprintf("Das Spiel wurde %s, aber weniger als 24 Stunden vorher storniert die App bei %s nicht mehr. %s bleibt reserviert.",
				what, before.VenueName, before.Court))
		return
	}
	done, err := h.Booking.Site.CancelETennis(ctx, before.VenueID, before.Court, before.Day, before.Start, before.Minutes, h.Booking.Login)
	switch {
	case errors.Is(err, sites.ErrNoReservation):
		h.Log.InfoContext(ctx, "release: no reservation", "game", before.ID)
	case err != nil:
		h.Log.WarnContext(ctx, "release failed", "game", before.ID, "error", err)
		h.tellOwner(ctx, tag, before, "Nicht storniert: "+when,
			fmt.Sprintf("Das Spiel wurde %s, aber die App konnte %s bei %s nicht stornieren%s. Storniere bitte selbst.",
				what, before.Court, before.VenueName, said(err)))
	default:
		h.Log.InfoContext(ctx, "released at the venue", "game", before.ID, "venue", before.VenueID, "said", done.Message)
		h.tellOwner(ctx, tag, before, "Storniert: "+when,
			fmt.Sprintf("Das Spiel wurde %s, die App hat %s bei %s storniert. Das Geld geht zurück auf dein Spielguthaben.",
				what, before.Court, before.VenueName))
	}
}

// said is the site's own words in err as " („…“)", or nothing.
func said(err error) string {
	var site *sites.SiteError
	if errors.As(err, &site) && site.Message != "" {
		return " („" + site.Message + "“)"
	}
	return ""
}
