package transport

// The app booking at Padel Ten by itself (Seb, 2026-12-03; docs/design/
// booking-sites.md, "Booking by itself"): once a game in a group the owner
// is in, at a venue the app books at, has all its places taken, whether he
// plays or not, the app books it with
// the owner's login, paid from his Spielguthaben, and marks it booked by
// him. Never less than Ahead before the game, never another court or time:
// when it cannot, it tells the owner why and leaves the booking to him.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/google/uuid"
	"github.com/seburgi/burgstaller-platform/kit/go/gateway"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
)

// Tasks takes work that must run after a response is out (notify.CloudTasks).
type Tasks interface {
	Task(ctx context.Context, name, path string, v any) error
}

// BookPath is where the queue's booking tasks come back to the API.
const BookPath = "/tasks/book"

// bookJob is a booking task: the game, and the key of the write that
// filled it.
type bookJob struct {
	Game int64  `json:"game"`
	Key  string `json:"key"`
}

// autoKey is the Idempotency-Key the app marks the game booked with, the
// same for the same job.
var autoKey = uuid.MustParse("6b0f3f7e-2a59-4d0e-9a51-7f1c0c5b8a3d")

// autoMu keeps two booking tasks from booking at once: the second finds
// the game booked.
var autoMu sync.Mutex

// wantsAuto is whether the app is to book g by itself: proposed, every
// place taken by someone in, at a venue the app books at, with the login
// set up, not over, in a group the owner is in, whether he plays or not
// (Seb, 2026-12-03), and the owner has not switched it off. Whether it is
// still far enough ahead is asked apart (inTime).
func (h *Handler) wantsAuto(ctx context.Context, g games.Game) bool {
	if !h.autoKind(g) {
		return false
	}
	in := 0
	for _, p := range g.Lineup {
		if p.State == games.In {
			in++
		}
	}
	if in < g.Players {
		return false
	}
	on, err := h.Games.AutoBooking(ctx)
	if err != nil {
		h.Log.ErrorContext(ctx, "auto-book: reading the switch", "error", err)
		return false
	}
	member, err := h.Games.Member(ctx, g.GroupID, h.Owner)
	if err != nil {
		h.Log.ErrorContext(ctx, "auto-book: reading the group", "error", err, "game", g.ID)
		return false
	}
	return on && member
}

// autoKind is whether g is a game the app could book by itself at all:
// proposed, not over, at a venue it books at, with the login set up.
func (h *Handler) autoKind(g games.Game) bool {
	return h.Booking != nil && h.Owner != "" && g.State == games.Proposed &&
		sites.Bookable(g.VenueID) && g.Day >= h.Games.Window().Today
}

// autoBook starts the app's own booking when e fills a game it is to book
// (wantsAuto), and says whether it did. Too close to the game, it tells the
// owner instead. It never fails the write that caused it.
func (h *Handler) autoBook(ctx context.Context, e games.Event) bool {
	if e.Kind != games.EventFull && e.Kind != games.EventMovedUp || !h.wantsAuto(ctx, e.Game) {
		return false
	}
	g := e.Game
	sum := sha256.Sum256([]byte(e.Key))
	name := fmt.Sprintf("book-%d-%s-%s", g.ID, e.Kind, hex.EncodeToString(sum[:8]))
	if !h.inTime(g) {
		h.Log.InfoContext(ctx, "auto-book: too late", "game", g.ID)
		h.tellFailure(ctx, "late-"+name, g, "Nicht automatisch gebucht: "+whenText(g.Day, g.Start),
			fmt.Sprintf("Ihr seid %s in %s, aber weniger als 24 Stunden vorher bucht die App nicht selbst. Buch bitte direkt bei %s.",
				countWord(g.Players), g.VenueName, g.VenueName))
		return false
	}
	job := bookJob{Game: g.ID, Key: e.Key}
	if h.Tasks == nil {
		go h.runAutoBook(context.WithoutCancel(ctx), job)
		return true
	}
	if err := h.Tasks.Task(ctx, name, BookPath, job); err != nil {
		h.Log.ErrorContext(ctx, "auto-book: enqueue", "error", err, "game", g.ID)
		h.tellFailure(ctx, "failed-"+name, g, "Nicht automatisch gebucht: "+whenText(g.Day, g.Start),
			fmt.Sprintf("Ihr seid %s in %s, aber die App konnte die Buchung nicht starten. Buch bitte selbst.",
				countWord(g.Players), g.VenueName))
		return false
	}
	return true
}

// bookTask is POST /tasks/book, a booking task coming back. Only the API's
// own account may call it, as Cloud Tasks does. It always answers 200 once
// it ran, so the queue never books twice; whatever went wrong, the owner
// hears of it.
func (h *Handler) bookTask(w http.ResponseWriter, r *http.Request) {
	if h.NotifyCaller == "" || gateway.CallerOf(r) != h.NotifyCaller {
		problem.Write(w, problem.New(http.StatusForbidden, "not-the-queue", "Only the queue books", ""))
		return
	}
	var job bookJob
	if !decode(w, r, &job) {
		return
	}
	h.runAutoBook(r.Context(), job)
	w.WriteHeader(http.StatusNoContent)
}

// runAutoBook books job's game at the venue when it is still to be booked
// by itself, marks it booked by the owner and tells him either way.
func (h *Handler) runAutoBook(ctx context.Context, job bookJob) {
	autoMu.Lock()
	defer autoMu.Unlock()
	g, err := h.Games.Get(ctx, h.Owner, job.Game)
	if err != nil {
		h.Log.ErrorContext(ctx, "auto-book: reading the game", "error", err, "game", job.Game)
		return
	}
	if !h.wantsAuto(ctx, g) || !h.inTime(g) {
		// Someone said no, it was booked or changed meanwhile.
		h.Log.InfoContext(ctx, "auto-book: no longer", "game", g.ID, "state", g.State)
		return
	}
	when := whenText(g.Day, g.Start)
	tag := "auto-" + strconv.FormatInt(g.ID, 10) + "-" + job.Key
	done, err := h.Booking.Site.BookETennis(ctx, g.VenueID, g.Court, g.Day, g.Start, g.Minutes, h.Booking.Login)
	if err != nil {
		h.Log.WarnContext(ctx, "auto-book failed", "game", g.ID, "error", err)
		h.tellFailure(ctx, "failed-"+tag, g, "Nicht automatisch gebucht: "+when, autoFailure(g, err))
		return
	}
	h.Log.InfoContext(ctx, "booked at the venue by itself", "game", g.ID, "venue", g.VenueID, "said", done.Message)
	h.sawCredit(ctx, g, done)
	key := uuid.NewSHA1(autoKey, []byte(strconv.FormatInt(g.ID, 10)+"/"+job.Key)).String()
	if _, err := h.Games.BookWithLogin(ctx, h.Owner, key, g.ID); err != nil {
		h.Log.ErrorContext(ctx, "booked at the venue by itself but not marked booked", "game", g.ID, "error", err)
		h.tellOwner(ctx, "booked-"+tag, g, "Gebucht, aber nicht eingetragen: "+when,
			fmt.Sprintf("Die App hat %s in %s gebucht, konnte das Spiel aber nicht als gebucht eintragen.", g.Court, g.VenueName))
		return
	}
	left := ""
	if done.Credit != nil && g.PriceCents != nil {
		left = " Guthaben danach: " + euroText(*done.Credit-*g.PriceCents) + "."
	}
	h.tellOwner(ctx, "booked-"+tag, g, "Automatisch gebucht: "+when,
		fmt.Sprintf("%s, %s. Bezahlt mit deinem Spielguthaben; die Anteile kommen nach dem Spiel auf die Konten.%s Trag bitte den Türcode aus der Mail von %s im Spiel ein.", g.VenueName, g.Court, left, g.VenueName))
}

// autoFailure is why the app could not book g, for the owner.
func autoFailure(g games.Game, err error) string {
	var site *sites.SiteError
	switch {
	case errors.Is(err, sites.ErrSlotGone):
		return fmt.Sprintf("%s in %s ist nicht mehr frei. Such bitte eine andere Zeit oder einen anderen Platz.", g.Court, g.VenueName)
	case errors.As(err, &site) && site.Message != "":
		return fmt.Sprintf("%s sagt: „%s“ Buch bitte selbst.", g.VenueName, site.Message)
	}
	return fmt.Sprintf("%s hat nicht geantwortet wie erwartet. Buch bitte selbst.", g.VenueName)
}

// tellFailure pushes why the app did not book g to the owner and, for a
// game he does not play in, to whoever proposed it too, who would wait for
// the booking otherwise.
func (h *Handler) tellFailure(ctx context.Context, name string, g games.Game, title, body string) {
	to := []string{h.Owner}
	if !plays(g, h.Owner) && g.ProposedBy != h.Owner {
		to = append(to, g.ProposedBy)
	}
	h.tell(ctx, name, g, to, title, body)
}

// tellOwner pushes a message about g to the owner alone, through the queue.
func (h *Handler) tellOwner(ctx context.Context, name string, g games.Game, title, body string) {
	h.tell(ctx, name, g, []string{h.Owner}, title, body)
}

func (h *Handler) tell(ctx context.Context, name string, g games.Game, to []string, title, body string) {
	if h.Queue == nil {
		return
	}
	m := notify.Message{To: to, Title: title, Body: body, Kind: notify.KindGame,
		URL: fmt.Sprintf("/games/%d", g.ID), Tag: fmt.Sprintf("game-%d", g.ID)}
	sum := sha256.Sum256([]byte(name))
	if err := h.Queue.Enqueue(ctx, "owner-"+hex.EncodeToString(sum[:12]), m); err != nil {
		h.Log.ErrorContext(ctx, "notify: enqueue", "error", err, "game", g.ID)
	}
}
