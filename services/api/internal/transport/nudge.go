package transport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/seburgi/burgstaller-platform/kit/go/gateway"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/groups"
	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots"
)

// The hours (Vienna) of the hourly run's messages that wait for a time of
// day (docs/design/notify.md): fits from the morning to the evening, the
// reminder before a game from the evening before.
const (
	FitsFrom   = 8
	FitsUntil  = 20
	BeforeFrom = 18
	// TakenFrom and TakenUntil are the hours a taken court is told of;
	// one found at night waits for the morning.
	TakenFrom  = 7
	TakenUntil = 22
	// FitsDays is how far ahead a new fit is told of: today and two more.
	FitsDays = 3
	// PayFrom and PayUntil are the hours the reminder to pay one's share
	// goes out, from the day after the game.
	PayFrom  = 9
	PayUntil = 21
)

// nudgeTask is POST /nudge, Cloud Scheduler every hour (Seb, 2026-11-04,
// usability plan 3, 4, 5 and 11): it tells of what nobody asked for yet,
// each thing once (notify.Once):
//   - stale: whoever proposed a game that still lacks people, a day before;
//   - missing: when a game lacks one, the members who have not answered,
//     drive there and might have time;
//   - taken: from 7:00 to 22:00, whoever proposed a game whose court the
//     latest snapshot shows taken (games.Taken);
//   - before: from 18:00, whoever plays a booked game tomorrow;
//   - fits: from 8:00 to 20:00, a new 90-minute time in the next three days
//     when four of a group can and a court is free, to those who can;
//   - pay: from 9:00 to 21:00 on a day after a booked game, those in who
//     have not said they paid their share, once a game.
//
// Only the scheduler's account may call it.
func (h *Handler) nudgeTask(w http.ResponseWriter, r *http.Request) {
	if h.NudgeCaller == "" || gateway.CallerOf(r) != h.NudgeCaller {
		problem.Write(w, problem.New(http.StatusForbidden, "not-the-scheduler", "Only the scheduler nudges", ""))
		return
	}
	if h.Push == nil || h.Queue == nil {
		writeJSON(w, http.StatusOK, map[string]int{})
		return
	}
	ctx := r.Context()
	n := nudger{h: h, ctx: ctx, w: h.Games.Window(), sent: map[string]int{}}
	ahead, err := h.Games.Ahead(ctx)
	if err == nil {
		err = n.games(ahead)
	}
	if err == nil {
		err = n.fits(ahead)
	}
	if err == nil {
		var owed []games.Game
		if owed, err = h.Games.Owed(ctx); err == nil {
			err = n.pay(owed)
		}
	}
	if err != nil {
		h.internal(w, r, "nudging", err)
		return
	}
	h.Log.InfoContext(ctx, "nudged", "stale", n.sent["stale"], "taken", n.sent["taken"], "missing", n.sent["missing"],
		"before", n.sent["before"], "fits", n.sent["fits"], "pay", n.sent["pay"])
	writeJSON(w, http.StatusOK, n.sent)
}

type nudger struct {
	h    *Handler
	ctx  context.Context
	w    games.Window
	sent map[string]int
	// groups by id, read once.
	all map[int64]groups.Group
	// snap is the latest snapshot, every court, read once (empty without one).
	snap []games.Venue
}

// minutesUntil is how long from now in Vienna until day at start.
func (n *nudger) minutesUntil(day string, start int) int {
	today, _ := time.Parse(time.DateOnly, n.w.Today)
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return -1
	}
	return int(d.Sub(today).Hours()/24)*24*60 + start - n.w.NotBefore
}

func (n *nudger) group(id int64) (groups.Group, error) {
	if n.all == nil {
		all, err := n.h.Groups.All(n.ctx)
		if err != nil {
			return groups.Group{}, err
		}
		n.all = map[int64]groups.Group{}
		for _, g := range all {
			n.all[g.ID] = g
		}
	}
	return n.all[id], nil
}

// send claims key and queues m; nothing when key was told of already or
// m is to nobody.
func (n *nudger) send(kind, key string, m notify.Message) error {
	if len(m.To) == 0 {
		return nil
	}
	first, err := n.h.Push.Once(n.ctx, key)
	if err != nil || !first {
		return err
	}
	m.Kind = kind
	if err := n.h.Queue.Enqueue(n.ctx, key, m); err != nil {
		return err
	}
	n.sent[kind]++
	return nil
}

func (n *nudger) games(ahead []games.Game) error {
	hour := n.w.NotBefore / 60
	tomorrow := ""
	if t, err := time.Parse(time.DateOnly, n.w.Today); err == nil {
		tomorrow = t.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	for _, g := range ahead {
		until := n.minutesUntil(g.Day, g.Start)
		if until <= 0 {
			continue
		}
		in := lineup(g, games.In)
		// Those asked again after a move hold their places: not missing.
		held := games.Held(g)
		when := whenText(g.Day, g.Start)
		url := fmt.Sprintf("/games/%d", g.ID)
		if err := n.taken(g, when, url); err != nil {
			return err
		}
		switch {
		case g.State == games.Booked:
			if hour >= BeforeFrom && g.Day == tomorrow {
				err := n.send(notify.KindBefore, fmt.Sprintf("before-%d", g.ID), notify.Message{
					To: in, Title: "Morgen: " + spanText(g.Start, g.Minutes),
					Body: fmt.Sprintf("%s, %s. Viel Spaß!", g.VenueName, g.Court), URL: url, Tag: fmt.Sprintf("game-%d", g.ID),
				})
				if err != nil {
					return err
				}
			}
		case g.State == games.Proposed && len(held) < g.Players:
			missing := g.Players - len(held)
			if until <= 24*60 {
				err := n.send(notify.KindStale, fmt.Sprintf("stale-%d", g.ID), notify.Message{
					To: []string{g.ProposedBy}, Title: fmt.Sprintf("Noch %d gesucht", missing),
					Body: fmt.Sprintf("%s in %s: es fehlen noch Leute. Weiter warten oder absagen?", when, g.VenueName),
					URL:  url, Tag: fmt.Sprintf("game-%d", g.ID),
				})
				if err != nil {
					return err
				}
			}
			if missing == 1 {
				if err := n.missing(g, when, url); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// pay reminds those in a game that is over who have not said they paid
// their share (Seb, 2026-12-01), once a game, from PayFrom to PayUntil on a
// day after it: the evening of the game itself is left alone. Whoever
// booked is never asked; they paid the venue.
func (n *nudger) pay(owed []games.Game) error {
	hour := n.w.NotBefore / 60
	if hour < PayFrom || hour >= PayUntil {
		return nil
	}
	for _, g := range owed {
		if g.Day >= n.w.Today {
			continue
		}
		grp, err := n.group(g.GroupID)
		if err != nil {
			return err
		}
		body := fmt.Sprintf("%s in %s: ", whenText(g.Day, g.Start), g.VenueName)
		if _, each := euros(g.PriceCents, g.Players); each != nil {
			body += fmt.Sprintf("dein Anteil von %s geht an %s.", euroText(each.Amount), displayName(names(grp), g.BookedBy))
		} else {
			body += fmt.Sprintf("dein Anteil geht an %s.", displayName(names(grp), g.BookedBy))
		}
		body += " Schon bezahlt? Dann bestätige es im Spiel."
		err = n.send(notify.KindPay, fmt.Sprintf("pay-%d", g.ID), notify.Message{
			To: games.Owing(g), Title: "Hast du schon bezahlt?", Body: body,
			URL: fmt.Sprintf("/games/%d", g.ID), Tag: fmt.Sprintf("game-%d", g.ID),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// euroText is "12,75 €" or "13 €".
func euroText(cents int) string {
	if cents%100 == 0 {
		return fmt.Sprintf("%d €", cents/100)
	}
	return fmt.Sprintf("%d,%02d €", cents/100, cents%100)
}

// taken tells whoever proposed g, once, that the latest snapshot shows its
// court taken (Seb, 2026-11-16: only them, they are the one who can act).
// They may have booked it and not said Gebucht, so it asks.
func (n *nudger) taken(g games.Game, when, url string) error {
	hour := n.w.NotBefore / 60
	if g.State != games.Proposed || hour < TakenFrom || hour >= TakenUntil {
		return nil
	}
	if n.snap == nil {
		v, _, err := n.h.venues(n.ctx, groups.Anywhere)
		if errors.Is(err, slots.ErrNone) {
			v = []games.Venue{}
		} else if err != nil {
			return err
		}
		n.snap = v
	}
	if !games.Taken(g, n.snap, n.w) {
		return nil
	}
	return n.send(notify.KindTaken, fmt.Sprintf("taken-%d", g.ID), notify.Message{
		To: []string{g.ProposedBy}, Title: "Platz nicht mehr frei",
		Body: fmt.Sprintf("%s in %s: %s ist laut den Platzdaten belegt. Schon gebucht? Sonst such eine andere Zeit.",
			when, g.VenueName, g.Court),
		URL: url, Tag: fmt.Sprintf("game-%d", g.ID),
	})
}

// missing asks the members who have not answered, drive to the venue and
// either have time for the whole game or have not said anything that day.
func (n *nudger) missing(g games.Game, when, url string) error {
	grp, err := n.group(g.GroupID)
	if err != nil {
		return err
	}
	ps, err := n.h.players(n.ctx, grp)
	if err != nil {
		return err
	}
	answered := map[string]bool{}
	for _, p := range g.Lineup {
		answered[p.Email] = true
	}
	var to []string
	for _, p := range ps {
		if answered[p.Email] || p.Declined[g.Day] || (len(p.Venues) > 0 && !slices.Contains(p.Venues, g.VenueID)) {
			continue
		}
		spans := p.Days[g.Day]
		covers := slices.ContainsFunc(spans, func(s games.Span) bool { return s.From <= g.Start && s.To >= g.Start+g.Minutes })
		if len(spans) == 0 || covers {
			to = append(to, p.Email)
		}
	}
	return n.send(notify.KindMissing, fmt.Sprintf("missing-%d", g.ID), notify.Message{
		To: to, Title: "Es fehlt nur noch eine Person",
		Body: fmt.Sprintf("%s in %s, %s. Bist du dabei?", when, g.VenueName, spanText(g.Start, g.Minutes)),
		URL:  url, Tag: fmt.Sprintf("game-%d", g.ID), Game: g.ID,
	})
}

// fits tells of the first new 90-minute fit of each group in the next
// FitsDays days, from FitsFrom to FitsUntil, to those who can: once a
// group and day of play. A day the group has a game already is no news,
// nor is anyone who plays that day in any group; without four left, the
// fit is none (Seb, 2026-11-10).
func (n *nudger) fits(ahead []games.Game) error {
	hour := n.w.NotBefore / 60
	if hour < FitsFrom || hour >= FitsUntil {
		return nil
	}
	if _, err := n.group(0); err != nil {
		return err
	}
	venuesByArea := map[string][]games.Venue{}
	last := ""
	if t, err := time.Parse(time.DateOnly, n.w.Today); err == nil {
		last = t.AddDate(0, 0, FitsDays-1).Format(time.DateOnly)
	}
	ids := make([]int64, 0, len(n.all))
	for id := range n.all {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		grp := n.all[id]
		if len(grp.List) < games.Players {
			continue
		}
		venues, ok := venuesByArea[grp.Area]
		if !ok {
			v, _, err := n.h.venues(n.ctx, grp.Area)
			if errors.Is(err, slots.ErrNone) {
				return nil // no snapshot yet: no fits to tell of
			}
			if err != nil {
				return err
			}
			venues, venuesByArea[grp.Area] = v, v
		}
		ps, err := n.h.players(n.ctx, grp)
		if err != nil {
			return err
		}
		all, _ := games.All(venues, ps, 90, games.Players, n.w)
		fits, _ := games.Top(played(ahead, id, all, games.Players), nil)
		name := names(grp)
		for _, f := range fits {
			if f.Day > last {
				continue
			}
			// One a group and day of play: later starts that day are the
			// same news.
			key := fmt.Sprintf("fits-%d-%s", id, f.Day)
			first, err := n.h.Push.Once(n.ctx, key)
			if err != nil {
				return err
			}
			if !first {
				continue
			}
			who := make([]string, 0, len(f.Can))
			for _, e := range f.Can {
				who = append(who, displayName(name, e))
			}
			m := notify.Message{
				To: f.Can, Kind: notify.KindFits, Title: "Es passt für vier: " + whenText(f.Day, f.Start),
				Body: fmt.Sprintf("%s können, %s hat 90 Minuten frei. Vorschlagen?", strings.Join(who, ", "), f.VenueName),
				URL:  fmt.Sprintf("/groups/%d/fits", id), Tag: fmt.Sprintf("fits-%d", id),
			}
			if err := n.h.Queue.Enqueue(n.ctx, key, m); err != nil {
				return err
			}
			n.sent["fits"]++
			break // one a group a run; the daily cap does the rest
		}
	}
	return nil
}

// played leaves out what a day's game settled already (Seb, 2026-11-10):
// a day the group has a game, proposed or booked, at any time, and whoever
// is in a game that day in any group. A fit with fewer than need left who
// can is none; fits keeps its order and is not changed.
func played(ahead []games.Game, group int64, fits []games.Fit, need int) []games.Fit {
	planned := map[string]bool{}
	busy := map[string]bool{}
	for _, g := range ahead {
		if g.GroupID == group {
			planned[g.Day] = true
		}
		for _, e := range games.Held(g) {
			busy[g.Day+"/"+e] = true
		}
	}
	out := make([]games.Fit, 0, len(fits))
	for _, f := range fits {
		if planned[f.Day] {
			continue
		}
		gone := func(e string) bool { return busy[f.Day+"/"+e] }
		f.Can = slices.DeleteFunc(slices.Clone(f.Can), gone)
		f.Ask = slices.DeleteFunc(slices.Clone(f.Ask), gone)
		if len(f.Can) < need {
			continue
		}
		out = append(out, f)
	}
	return out
}

func displayName(name map[string]string, email string) string {
	if n := name[email]; n != "" {
		return n
	}
	local, _, _ := strings.Cut(email, "@")
	return local
}
