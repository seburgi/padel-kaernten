package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/seburgi/burgstaller-platform/kit/go/gateway"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/groups"
	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// GetPush is the VAPID public key, or nothing when push is off.
func (h *Handler) GetPush(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.person(w, r); !ok {
		return
	}
	var info gen.PushInfo
	if h.Push != nil && h.Push.Key != nil {
		key := h.Push.Key.Public()
		info.PublicKey = &key
	}
	writeJSON(w, http.StatusOK, info)
}

// SubscribePush keeps this browser for the caller. The upsert is
// idempotent by itself, so the key is not claimed.
func (h *Handler) SubscribePush(w http.ResponseWriter, r *http.Request, id gen.SubscriptionId, _ gen.SubscribePushParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.PushSubscription
	if !decode(w, r, &body) {
		return
	}
	if notify.ID(body.Endpoint) != id {
		problem.Write(w, problem.New(http.StatusBadRequest, "invalid-subscription", "The id is not the endpoint's", ""))
		return
	}
	if h.Push == nil {
		problem.Write(w, problem.New(http.StatusConflict, "push-off", "Notifications are off", ""))
		return
	}
	_, err := h.Push.Subscribe(r.Context(), email, notify.Subscription{Endpoint: body.Endpoint, P256dh: body.Keys.P256dh, Auth: body.Keys.Auth})
	switch {
	case errors.Is(err, notify.ErrOff):
		problem.Write(w, problem.New(http.StatusConflict, "push-off", "Notifications are off", ""))
	case errors.Is(err, notify.ErrInvalid):
		problem.Write(w, problem.New(http.StatusBadRequest, "invalid-subscription", "Not a subscription the API can send to", ""))
	case err != nil:
		h.internal(w, r, "subscribing", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// UnsubscribePush forgets one of the caller's browsers.
func (h *Handler) UnsubscribePush(w http.ResponseWriter, r *http.Request, id gen.SubscriptionId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	if h.Push != nil {
		if err := h.Push.Unsubscribe(r.Context(), email, id); err != nil {
			h.internal(w, r, "unsubscribing", err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// notifyTask is POST /tasks/notify, the queue's task coming back: it sends
// the message. Only the API's own account may call it, as Cloud Tasks
// does; the gateway calls with its own and is refused.
func (h *Handler) notifyTask(w http.ResponseWriter, r *http.Request) {
	if h.Push == nil || h.NotifyCaller == "" || gateway.CallerOf(r) != h.NotifyCaller {
		problem.Write(w, problem.New(http.StatusForbidden, "not-the-queue", "Only the queue sends", ""))
		return
	}
	var m notify.Message
	if !decode(w, r, &m) {
		return
	}
	rep, err := h.Push.Deliver(r.Context(), m)
	if err != nil {
		// The queue tries again.
		h.internal(w, r, "sending pushes", err)
		return
	}
	h.Log.InfoContext(r.Context(), "pushed", "tag", m.Tag, "people", len(m.To), "sent", rep.Sent, "dropped", rep.Dropped, "failed", rep.Failed)
	writeJSON(w, http.StatusOK, rep)
}

// GameChanged tells the people a game's event concerns, through the
// queue (docs/design/notify.md). It never fails the write that caused it.
func (h *Handler) GameChanged(ctx context.Context, e games.Event) {
	auto := h.autoBook(ctx, e)
	if h.Queue == nil {
		return
	}
	grp, err := h.Groups.Get(ctx, e.Who, e.Game.GroupID)
	if err != nil {
		h.Log.ErrorContext(ctx, "notify: reading the group", "error", err, "game", e.Game.ID)
		return
	}
	m, ok := gameMessage(e, grp, auto)
	if !ok {
		return
	}
	sum := sha256.Sum256([]byte(e.Key))
	name := fmt.Sprintf("game-%d-%s-%s", e.Game.ID, e.Kind, hex.EncodeToString(sum[:8]))
	if err := h.Queue.Enqueue(ctx, name, m); err != nil {
		h.Log.ErrorContext(ctx, "notify: enqueue", "error", err, "game", e.Game.ID, "event", e.Kind)
	}
}

// gameMessage is what an event says, in German, and to whom; false when
// nobody needs to hear it. auto is the app booking the game by itself
// (autobook.go), which whoever proposed it hears instead of "book now".
func gameMessage(e games.Event, grp groups.Group, auto bool) (notify.Message, bool) {
	g := e.Game
	name := names(grp)
	who := func(email string) string {
		if n := name[email]; n != "" {
			return n
		}
		local, _, _ := strings.Cut(email, "@")
		return local
	}
	when := whenText(g.Day, g.Start)
	m := notify.Message{URL: fmt.Sprintf("/games/%d", g.ID), Tag: fmt.Sprintf("game-%d", g.ID), Kind: notify.KindGame}
	var to []string
	switch e.Kind {
	case games.EventProposed:
		for _, p := range grp.List {
			to = append(to, p.Email)
		}
		m.Title = "Neues Spiel: " + when
		m.Game = g.ID
		m.Body = fmt.Sprintf("%s schlägt %s vor, %s. Bist du dabei?", who(g.ProposedBy), g.VenueName, spanText(g.Start, g.Minutes))
	case games.EventFull:
		to = []string{g.ProposedBy}
		m.Title = "Ihr seid " + countWord(g.Players)
		m.Body = fmt.Sprintf("%s in %s: %s hat zugesagt. Jetzt buchen.", when, g.VenueName, who(e.Who))
		if auto {
			m.Body = fmt.Sprintf("%s in %s: %s hat zugesagt. Die App bucht jetzt selbst, du musst nichts tun.", when, g.VenueName, who(e.Who))
		}
	case games.EventMovedUp:
		to = []string{e.Who}
		m.Title = "Du bist nachgerückt"
		m.Body = fmt.Sprintf("%s in %s: du spielst mit.", when, g.VenueName)
	case games.EventBooked:
		to = lineup(g, games.In)
		m.Title = "Gebucht: " + when
		m.Body = fmt.Sprintf("%s, %s. %s hat gebucht.", g.VenueName, g.Court, who(g.BookedBy))
		if g.Code != "" {
			m.Body += " Den Zugangscode findest du im Spiel."
		}
	case games.EventUnbooked:
		to = lineup(g, games.In, games.Reserve)
		m.Title = "Nicht mehr gebucht: " + when
		m.Body = fmt.Sprintf("%s hat den Platz in %s storniert. Das Spiel steht wieder als Vorschlag.", who(e.Who), g.VenueName)
	case games.EventCode:
		// Never the code itself: a Mitteilung shows on a locked phone.
		to = lineup(g, games.In, games.Reserve)
		m.Title = "Zugangscode: " + when
		m.Body = fmt.Sprintf("%s hat den Zugangscode für %s eingetragen. Du findest ihn im Spiel.", who(g.ProposedBy), g.VenueName)
	case games.EventCancelled:
		to = lineup(g, games.In, games.Asked, games.Reserve)
		m.Title = "Abgesagt: " + when
		m.Body = fmt.Sprintf("%s hat das Spiel in %s abgesagt.", who(g.ProposedBy), g.VenueName)
		if g.CancelNote != "" {
			m.Body += " „" + g.CancelNote + "“"
		}
	case games.EventMoved:
		// Whoever was in says again (with Bin dabei and Kann nicht on the
		// notification); the reserves hear of it too.
		to = lineup(g, games.Asked, games.Reserve)
		m.Title = "Verschoben: " + when
		m.Game = g.ID
		m.Body = fmt.Sprintf("%s hat das Spiel verschoben: %s, %s. Passt es dir noch?",
			who(g.ProposedBy), g.VenueName, spanText(g.Start, g.Minutes))
		if c := g.Change; c != nil && c.Note != "" {
			m.Body += " „" + c.Note + "“"
		}
	case games.EventCourtChanged:
		to = lineup(g, games.In, games.Reserve)
		m.Title = "Anderer Platz: " + when
		m.Body = fmt.Sprintf("%s: jetzt %s. Sonst bleibt alles gleich.", g.VenueName, g.Court)
		if c := g.Change; c != nil && c.Note != "" {
			m.Body += " „" + c.Note + "“"
		}
	case games.EventRemoved:
		to = []string{e.Who}
		m.Title = "Nicht mehr dabei: " + when
		m.Body = fmt.Sprintf("%s hat dich aus dem Spiel in %s genommen.", who(g.ProposedBy), g.VenueName)
	case games.EventPaid:
		to = []string{g.BookedBy}
		m.Kind = notify.KindPay
		m.Title = who(e.Who) + " hat bezahlt"
		m.Body = fmt.Sprintf("Spiel %s in %s.", when, g.VenueName)
		if open := games.Owing(g); len(open) > 0 {
			ns := make([]string, 0, len(open))
			for _, o := range open {
				ns = append(ns, who(o))
			}
			m.Body += " Noch offen: " + strings.Join(ns, ", ") + "."
		} else {
			m.Body += " Damit haben alle bezahlt."
		}
	case games.EventExpense:
		for _, p := range append([]string{g.BookedBy}, lineup(g, games.In)...) {
			if games.TakesPart(g, p) && !slices.Contains(to, p) {
				to = append(to, p)
			}
		}
		m.URL = "/konto"
		m.Title = "Ausgabe: " + when
		m.Body = fmt.Sprintf("%s hat eine Ausgabe zum Spiel in %s eingetragen. Sie steht auf deinem Konto.", who(e.Who), g.VenueName)
	case games.EventDeclined:
		to = []string{g.ProposedBy}
		m.Title = "Kann nicht: " + when
		m.Body = fmt.Sprintf("%s kann zur neuen Zeit in %s nicht.", who(e.Who), g.VenueName)
	}
	// Nobody hears of what they did themselves; who moved up or was taken
	// out is the one it is about.
	for _, email := range to {
		if email != e.Who || e.Kind == games.EventMovedUp || e.Kind == games.EventRemoved {
			m.To = append(m.To, email)
		}
	}
	return m, len(m.To) > 0
}

func lineup(g games.Game, states ...string) []string {
	var out []string
	for _, p := range g.Lineup {
		for _, s := range states {
			if p.State == s {
				out = append(out, p.Email)
			}
		}
	}
	return out
}

// countWord is "vier" for 4; past twelve, the digits.
func countWord(n int) string {
	words := [...]string{"null", "eins", "zwei", "drei", "vier", "fünf", "sechs", "sieben", "acht", "neun", "zehn", "elf", "zwölf"}
	if n >= 0 && n < len(words) {
		return words[n]
	}
	return strconv.Itoa(n)
}

var weekdays = [...]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}

// whenText is "Do 30.10., 18:00".
func whenText(day string, start int) string {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return fmt.Sprintf("%s %d.%d., %s", weekdays[d.Weekday()], d.Day(), int(d.Month()), clockText(start))
}

func clockText(m int) string { return fmt.Sprintf("%d:%02d", m/60, m%60) }

// spanText is "18:00–19:30".
func spanText(start, minutes int) string {
	return clockText(start) + "–" + clockText(start+minutes)
}

// GetPushKinds is which kinds of Mitteilungen the caller hears of.
func (h *Handler) GetPushKinds(w http.ResponseWriter, r *http.Request) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	h.writeKinds(w, r, email)
}

// SetPushKind turns one kind on or off for the caller. The same answer
// twice is one, so the key is not claimed.
func (h *Handler) SetPushKind(w http.ResponseWriter, r *http.Request, kind string, _ gen.SetPushKindParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.PushKindChange
	if !decode(w, r, &body) {
		return
	}
	if h.Push == nil {
		problem.Write(w, problem.New(http.StatusConflict, "push-off", "Notifications are off", ""))
		return
	}
	switch err := h.Push.SetKind(r.Context(), email, kind, body.On); {
	case errors.Is(err, notify.ErrUnknownKind):
		problem.Write(w, problem.New(http.StatusNotFound, "unknown-kind", "No such kind of notification", ""))
		return
	case err != nil:
		h.internal(w, r, "setting a kind", err)
		return
	}
	h.writeKinds(w, r, email)
}

func (h *Handler) writeKinds(w http.ResponseWriter, r *http.Request, email string) {
	out := gen.PushKinds{Items: []gen.PushKind{}}
	if h.Push == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	on, err := h.Push.KindsOf(r.Context(), email)
	if err != nil {
		h.internal(w, r, "reading kinds", err)
		return
	}
	for _, k := range notify.Kinds {
		out.Items = append(out.Items, gen.PushKind{Kind: k, On: on[k], Daily: notify.Daily(k)})
	}
	writeJSON(w, http.StatusOK, out)
}
