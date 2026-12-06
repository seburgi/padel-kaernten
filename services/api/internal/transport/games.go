package transport

// Fits and games (docs/design/games.md). The games slice gets the snapshot,
// the members and their times as plain values from here: transport is where
// slots, groups, availability and games meet.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/seburgi/padel-kaernten/services/api/internal/availability"
	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/groups"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/idempotency"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// venues is the latest snapshot as the games slice reads it, with only the
// courts of area (groups.Anywhere for all of them).
func (h *Handler) venues(ctx context.Context, area string) ([]games.Venue, time.Time, error) {
	s, takenAt, err := h.snapshot(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	return gameVenues(s, func(court string) bool { return inArea(court, area) }), takenAt, nil
}

// snapshot is the latest snapshot and when it was taken.
func (h *Handler) snapshot(ctx context.Context) (sites.Snapshot, time.Time, error) {
	snap, err := h.Slots.Latest(ctx)
	if err != nil {
		return sites.Snapshot{}, time.Time{}, err
	}
	var s sites.Snapshot
	if err := json.Unmarshal(snap.JSON, &s); err != nil {
		return sites.Snapshot{}, time.Time{}, err
	}
	return s, snap.TakenAt, nil
}

// gameVenues is the snapshot as the games slice reads it, with the courts
// whose area keep says yes to.
func gameVenues(s sites.Snapshot, keep func(area string) bool) []games.Venue {
	out := make([]games.Venue, len(s.Venues))
	for i, v := range s.Venues {
		gv := games.Venue{ID: v.ID, Name: v.Name, Step: v.Step, Failed: v.Failed, NotBookable: v.NotBookable, Links: v.Links}
		for _, c := range v.Courts {
			if !keep(c.Area) {
				continue
			}
			gc := games.Court{Name: c.Name}
			for _, f := range c.Free {
				slot := games.Slot{Day: f.Day, From: f.From, To: f.To}
				if f.PricePerHour != nil {
					p := f.PricePerHour.Amount
					slot.PricePerHour = &p
				}
				gc.Free = append(gc.Free, slot)
			}
			gv.Courts = append(gv.Courts, gc)
		}
		out[i] = gv
	}
	return out
}

// inArea says whether a court of the snapshot's area counts for a group
// playing in area. Überdacht is weatherproof, so with the halls, as on the
// courts page; a court of unknown area counts only for groups.Anywhere.
func inArea(court, area string) bool {
	if area == groups.Anywhere || area == "" {
		return true
	}
	if court == "ueberdacht" {
		court = groups.Hall
	}
	return court == area
}

// noSnapshot answers when the booking sites were never asked.
func noSnapshot(w http.ResponseWriter) {
	problem.Write(w, problem.New(http.StatusServiceUnavailable, "no-snapshot",
		"No free courts yet", "The booking sites have not been asked yet; refresh."))
}

// member is group id when viewer is in it, or a 404 written.
func (h *Handler) member(w http.ResponseWriter, r *http.Request, viewer string, id int64) (groups.Group, bool) {
	g, err := h.Groups.Get(r.Context(), viewer, id)
	if err == nil && g.How != "member" {
		err = groups.ErrNotFound
	}
	if err != nil {
		h.groupError(w, r, err)
		return groups.Group{}, false
	}
	return g, true
}

func names(g groups.Group) map[string]string {
	out := make(map[string]string, len(g.List))
	for _, m := range g.List {
		out[m.Email] = m.Name
	}
	return out
}

func people(emails []string, name map[string]string) []gen.Person {
	out := make([]gen.Person, len(emails))
	for i, e := range emails {
		out[i] = gen.Person{Email: e, Name: name[e]}
	}
	return out
}

func euros(cents *int, players int) (*gen.Money, *gen.Money) {
	if cents == nil {
		return nil, nil
	}
	return &gen.Money{Amount: *cents, Currency: "EUR"},
		&gen.Money{Amount: (*cents + players/2) / players, Currency: "EUR"}
}

func link(links map[string]string, day string) *string {
	if l, ok := links[day]; ok && l != "" {
		return &l
	}
	return nil
}

// players are the group's members as the games slice sees them.
func (h *Handler) players(ctx context.Context, g groups.Group) ([]games.Person, error) {
	emails := make([]string, len(g.List))
	for i, m := range g.List {
		emails[i] = m.Email
	}
	said, err := h.Availability.Of(ctx, emails)
	if err != nil {
		return nil, err
	}
	ps := make([]games.Person, len(emails))
	for i, e := range emails {
		days := map[string][]games.Span{}
		for day, spans := range said[e].Days {
			for _, s := range spans {
				days[day] = append(days[day], games.Span{From: s.From, To: s.To})
			}
		}
		ps[i] = games.Person{Email: e, Days: days, Declined: said[e].Declined, Venues: said[e].Venues}
	}
	return ps, nil
}

// drivesTo keeps the venues the person with email drives to; one who chose
// none drives everywhere, as availability.md says.
func drivesTo(venues []games.Venue, ps []games.Person, email string) []games.Venue {
	for _, p := range ps {
		if p.Email != email || len(p.Venues) == 0 {
			continue
		}
		return slices.DeleteFunc(slices.Clone(venues), func(v games.Venue) bool {
			return !slices.Contains(p.Venues, v.ID)
		})
	}
	return venues
}

// ListFours is every half hour four members can, for "Wer kann wann", and
// why no game fits where none does.
func (h *Handler) ListFours(w http.ResponseWriter, r *http.Request, id gen.GroupId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, ok := h.member(w, r, email, id)
	if !ok {
		return
	}
	snap, takenAt, err := h.snapshot(r.Context())
	if errors.Is(err, slots.ErrNone) {
		noSnapshot(w)
		return
	}
	if err != nil {
		h.internal(w, r, "reading the snapshot", err)
		return
	}
	in := gameVenues(snap, func(court string) bool { return inArea(court, g.Area) })
	outside := gameVenues(snap, func(court string) bool { return !inArea(court, g.Area) })
	ps, err := h.players(r.Context(), g)
	if err != nil {
		h.internal(w, r, "reading availability", err)
		return
	}
	list := games.Fours(in, outside, ps, games.Players, h.Games.Window())
	out := gen.FourList{TakenAt: utc(takenAt), Need: games.Players, HalfHours: make([]gen.FourHalfHour, len(list))}
	for _, c := range games.NoCourt(in, availability.Days, h.Games.Window()) {
		out.NoCourt = append(out.NoCourt, gen.NoCourtDay{Day: date(c.Day), Starts: c.Starts})
	}
	if out.NoCourt == nil {
		out.NoCourt = []gen.NoCourtDay{}
	}
	for i, x := range list {
		hh := gen.FourHalfHour{Day: date(x.Day), Start: x.Start, Fits: x.Fits, Venues: x.Venues}
		if x.Why != "" {
			why := gen.FourHalfHourWhy(x.Why)
			hh.Why = &why
		}
		out.HalfHours[i] = hh
	}
	writeJSON(w, http.StatusOK, out)
}

// ListFits is the games of four the group's times and the free courts allow,
// and those for three or two.
func (h *Handler) ListFits(w http.ResponseWriter, r *http.Request, id gen.GroupId, params gen.ListFitsParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	if !slices.Contains(games.Durations, int(params.Minutes)) {
		h.gameError(w, r, games.ErrInvalid)
		return
	}
	g, ok := h.member(w, r, email, id)
	if !ok {
		return
	}
	venues, takenAt, err := h.venues(r.Context(), g.Area)
	if errors.Is(err, slots.ErrNone) {
		noSnapshot(w)
		return
	}
	if err != nil {
		h.internal(w, r, "reading the snapshot", err)
		return
	}
	ps, err := h.players(r.Context(), g)
	if err != nil {
		h.internal(w, r, "reading availability", err)
		return
	}
	// Only the venues the caller drives to (Seb, 2026-12-06): a time at a
	// venue they did not choose is no time for them, even when others can.
	venues = drivesTo(venues, ps, email)
	links := map[string]map[string]string{}
	for _, v := range venues {
		links[v.ID] = v.Links
	}
	// As the hourly run (notify.md): a day with a game of the group shows no
	// more times, and whoever plays that day elsewhere does not count. That
	// comes before the limit, or the first day's game hides every later one.
	ahead, err := h.Games.Ahead(r.Context())
	if err != nil {
		h.internal(w, r, "reading the games", err)
		return
	}
	fits, nearly := games.All(venues, ps, int(params.Minutes), games.Players, h.Games.Window())
	fits, nearly = games.Top(played(ahead, g.ID, fits, games.Players), played(ahead, g.ID, nearly, 0))
	// Three or two, for when four do not (feedback #79); a time four could
	// play until one of them plays elsewhere that day lands here too.
	fewer := games.Fewer(played(ahead, g.ID, games.Every(venues, ps, int(params.Minutes), 2, h.Games.Window()), 2),
		games.Players)
	name := names(g)
	out := gen.FitList{TakenAt: utc(takenAt), Need: games.Players, Fits: make([]gen.Fit, 0, len(fits)),
		Nearly: make([]gen.Fit, 0, len(nearly)), Fewer: make([]gen.Fit, 0, len(fewer))}
	conv := func(f games.Fit) gen.Fit {
		price, each := euros(f.PriceCents, games.Players)
		return gen.Fit{Day: date(f.Day), Start: f.Start, Minutes: f.Minutes, VenueId: f.VenueID, VenueName: f.VenueName,
			Court: f.Court, Price: price, PerHead: each, Link: link(links[f.VenueID], f.Day),
			Can: people(f.Can, name), Ask: people(f.Ask, name)}
	}
	for _, f := range fits {
		out.Fits = append(out.Fits, conv(f))
	}
	for _, f := range nearly {
		out.Nearly = append(out.Nearly, conv(f))
	}
	for _, f := range fewer {
		out.Fewer = append(out.Fewer, conv(f))
	}
	writeJSON(w, http.StatusOK, out)
}

// ProposeGame makes a game of a fit.
func (h *Handler) ProposeGame(w http.ResponseWriter, r *http.Request, id gen.GroupId, params gen.ProposeGameParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.NewGame
	if !decode(w, r, &body) {
		return
	}
	venues, _, err := h.venues(r.Context(), groups.Anywhere)
	if errors.Is(err, slots.ErrNone) {
		noSnapshot(w)
		return
	}
	if err != nil {
		h.internal(w, r, "reading the snapshot", err)
		return
	}
	g, err := h.Games.Propose(r.Context(), email, params.IdempotencyKey.String(), id, games.Proposal{
		VenueID: body.VenueId, Court: body.Court, Day: body.Day.Format(time.DateOnly), Start: body.Start, Minutes: body.Minutes,
	}, venues)
	h.answerGame(w, r, http.StatusCreated, email, g, err)
}

// ListGames is the coming games of the caller's groups.
func (h *Handler) ListGames(w http.ResponseWriter, r *http.Request, params gen.ListGamesParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var group int64
	if params.GroupId != nil {
		group = *params.GroupId
	}
	list, err := h.Games.Upcoming(r.Context(), email, group)
	if err != nil {
		h.internal(w, r, "listing games", err)
		return
	}
	out := gen.GameList{Items: make([]gen.Game, 0, len(list))}
	seen := map[int64]groups.Group{}
	venues, _, _ := h.venues(r.Context(), groups.Anywhere) // links and courtTaken; none without a snapshot
	win := h.Games.Window()
	on := h.autoOn(r.Context())
	for _, g := range list {
		grp, ok := seen[g.GroupID]
		if !ok {
			if grp, err = h.Groups.Get(r.Context(), email, g.GroupID); err != nil {
				h.internal(w, r, "reading a game's group", err)
				return
			}
			seen[g.GroupID] = grp
		}
		out.Items = append(out.Items, gameOut(g, grp, venues, win, email, h.bookingCan(g, grp, email, win, on)))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetGame is one game.
func (h *Handler) GetGame(w http.ResponseWriter, r *http.Request, id gen.GameId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, err := h.Games.Get(r.Context(), email, id)
	h.answerGame(w, r, http.StatusOK, email, g, err)
}

// UpdateGame books or cancels a game, changes its places or keeps its access code.
func (h *Handler) UpdateGame(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.UpdateGameParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.GameChange
	if !decode(w, r, &body) {
		return
	}
	key := params.IdempotencyKey.String()
	var g games.Game
	var err error
	given := 0
	for _, set := range []bool{body.State != nil, body.Players != nil, body.Accept != nil, body.Move != nil, body.Remove != nil,
		body.Code != nil && body.State == nil} {
		if set {
			given++
		}
	}
	note := ""
	if body.Note != nil {
		note = *body.Note
	}
	// What the game was, for a reservation it may no longer need (release.go).
	var before games.Game
	if body.State != nil || body.Move != nil {
		before, _ = h.Games.Get(r.Context(), email, id)
	}
	switch {
	case given != 1 || note != "" && body.Move == nil && body.State == nil:
		err = games.ErrInvalid
	case body.State != nil:
		g, err = h.Games.SetState(r.Context(), email, key, id, *body.State, note, body.Code)
	case body.Players != nil:
		g, err = h.Games.SetPlayers(r.Context(), email, key, id, *body.Players)
	case body.Accept != nil:
		g, err = h.Games.Accept(r.Context(), email, key, id, strings.ToLower(*body.Accept))
	case body.Remove != nil:
		g, err = h.Games.Remove(r.Context(), email, key, id, strings.ToLower(*body.Remove))
	case body.Code != nil:
		g, err = h.Games.SetCode(r.Context(), email, key, id, *body.Code)
	case body.Move != nil:
		var venues []games.Venue
		venues, _, err = h.venues(r.Context(), groups.Anywhere)
		if errors.Is(err, slots.ErrNone) {
			noSnapshot(w)
			return
		}
		if err == nil {
			m := body.Move
			g, err = h.Games.Move(r.Context(), email, key, id, games.Proposal{
				VenueID: m.VenueId, Court: m.Court, Day: m.Day.Format(time.DateOnly), Start: m.Start, Minutes: m.Minutes,
			}, note, venues)
		}
	}
	if err == nil && before.ID != 0 {
		h.release(r.Context(), before, g)
	}
	h.answerGame(w, r, http.StatusOK, email, g, err)
}

// ListMoves is where and when a game could move to, for whoever proposed
// it: the free courts of the group's area, without the days the group has
// another game.
func (h *Handler) ListMoves(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.ListMovesParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	if !slices.Contains(games.Durations, int(params.Minutes)) {
		h.gameError(w, r, games.ErrInvalid)
		return
	}
	g, err := h.Games.Get(r.Context(), email, id)
	if err == nil && g.ProposedBy != email {
		err = games.ErrForbidden
	}
	if err != nil {
		h.gameError(w, r, err)
		return
	}
	grp, ok := h.member(w, r, email, g.GroupID)
	if !ok {
		return
	}
	venues, takenAt, err := h.venues(r.Context(), grp.Area)
	if errors.Is(err, slots.ErrNone) {
		noSnapshot(w)
		return
	}
	if err != nil {
		h.internal(w, r, "reading the snapshot", err)
		return
	}
	ahead, err := h.Games.Ahead(r.Context())
	if err != nil {
		h.internal(w, r, "reading the games", err)
		return
	}
	planned := map[string]bool{}
	for _, a := range ahead {
		if a.GroupID == g.GroupID && a.ID != g.ID {
			planned[a.Day] = true
		}
	}
	out := gen.MoveList{TakenAt: utc(takenAt), Moves: []gen.Move{}}
	for _, m := range games.Moves(venues, g, int(params.Minutes), h.Games.Window()) {
		if planned[m.Day] {
			continue
		}
		price, each := euros(m.PriceCents, g.Players)
		out.Moves = append(out.Moves, gen.Move{Day: date(m.Day), Start: m.Start, Minutes: m.Minutes, VenueId: m.VenueID,
			VenueName: m.VenueName, Court: m.Court, Price: price, PerHead: each})
	}
	writeJSON(w, http.StatusOK, out)
}

// AnswerGame is the caller saying yes or no.
func (h *Handler) AnswerGame(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.AnswerGameParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.GameAnswer
	if !decode(w, r, &body) {
		return
	}
	g, err := h.Games.Answer(r.Context(), email, params.IdempotencyKey.String(), id, body.Answer)
	h.answerGame(w, r, http.StatusOK, email, g, err)
}

// SetPaid says someone in paid their share of a game that is over, or
// takes it back: oneself, or anyone for whoever proposed the game.
func (h *Handler) SetPaid(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.SetPaidParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.GamePaid
	if !decode(w, r, &body) {
		return
	}
	g, err := h.Games.Paid(r.Context(), email, params.IdempotencyKey.String(), id, strings.ToLower(body.Email), body.Paid)
	h.answerGame(w, r, http.StatusOK, email, g, err)
}

func (h *Handler) answerGame(w http.ResponseWriter, r *http.Request, status int, viewer string, g games.Game, err error) {
	if err != nil {
		h.gameError(w, r, err)
		return
	}
	grp, err := h.Groups.Get(r.Context(), viewer, g.GroupID)
	if err != nil {
		h.internal(w, r, "reading a game's group", err)
		return
	}
	venues, _, _ := h.venues(r.Context(), groups.Anywhere) // links and courtTaken; none without a snapshot
	win := h.Games.Window()
	writeJSON(w, status, gameOut(g, grp, venues, win, viewer, h.bookingCan(g, grp, viewer, win, h.autoOn(r.Context()))))
}

// gameOut is a game as the API hands it out; venues, the latest snapshot,
// give the booking link and whether the court is still free. The access
// code goes only to those viewer may see it as (games.Game.Sees); can is
// whether the app books or cancels it for viewer (booking.go).
func gameOut(g games.Game, grp groups.Group, venues []games.Venue, w games.Window, viewer string, can bookingCan) gen.Game {
	name := names(grp)
	price, each := euros(g.PriceCents, g.Players)
	out := gen.Game{Id: g.ID, GroupId: g.GroupID, GroupName: grp.Name, VenueId: g.VenueID, VenueName: g.VenueName,
		Court: g.Court, Day: date(g.Day), Start: g.Start, Minutes: g.Minutes, Players: g.Players,
		Price: price, PerHead: each, State: g.State, ProposedBy: gen.Person{Email: g.ProposedBy, Name: name[g.ProposedBy]},
		Lineup: make([]gen.Player, 0, len(g.Lineup))}
	for _, v := range venues {
		if v.ID == g.VenueID {
			out.Link = link(v.Links, g.Day)
		}
	}
	if g.State == games.Booked {
		out.BookedBy = &gen.Person{Email: g.BookedBy, Name: name[g.BookedBy]}
	}
	if g.Code != "" && g.Sees(viewer) {
		out.Code = &g.Code
	}
	if games.Taken(g, venues, w) {
		taken := true
		out.CourtTaken = &taken
	}
	for _, p := range g.Lineup {
		gp := gen.Player{Email: p.Email, Name: name[p.Email], State: p.State}
		if p.PaidAt != nil {
			paid := true
			gp.Paid = &paid
		}
		if p.LateOut {
			late := true
			gp.LateOut = &late
		}
		out.Lineup = append(out.Lineup, gp)
	}
	if g.Konto {
		out.Konto = &g.Konto
	}
	if g.Over(w) {
		over := true
		out.Over = &over
	}
	if g.PayDue(w) {
		due := true
		out.PayDue = &due
	}
	if c := g.Change; c != nil {
		out.Change = &gen.GameMoved{At: c.At.UTC(), Day: date(c.Day), Start: c.Start, Minutes: c.Minutes,
			VenueName: c.VenueName, Court: c.Court}
		if c.Note != "" {
			out.Change.Note = &c.Note
		}
	}
	if g.CancelNote != "" {
		out.CancelNote = &g.CancelNote
	}
	if can.book {
		out.CanBook = &can.book
	}
	if can.cancel {
		out.CanCancel = &can.cancel
	}
	if can.auto {
		out.AutoBook = &can.auto
	}
	if can.locked {
		out.Locked = &can.locked
	}
	return out
}

func (h *Handler) gameError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, games.ErrNotFound):
		problem.Write(w, problem.New(http.StatusNotFound, "no-game", "No such game", ""))
	case errors.Is(err, games.ErrForbidden):
		problem.Write(w, problem.New(http.StatusForbidden, "not-allowed", "Only whoever proposed the game may", ""))
	case errors.Is(err, games.ErrInvalid):
		problem.Write(w, problem.New(http.StatusBadRequest, "invalid-game",
			"A game is 60, 90 or 120 minutes with 2 to 8 places; an answer in or out; a code of at most 40 characters; one change at a time", ""))
	case errors.Is(err, games.ErrPlaces):
		problem.Write(w, problem.New(http.StatusConflict, "places", "Fewer places than are in, or more than 8", ""))
	case errors.Is(err, games.ErrNotReserve):
		problem.Write(w, problem.New(http.StatusConflict, "not-reserve", "Nobody of that address is waiting", ""))
	case errors.Is(err, games.ErrGone):
		problem.Write(w, problem.New(http.StatusConflict, "court-gone", "The court is no longer free", ""))
	case errors.Is(err, games.ErrDayTaken):
		problem.Write(w, problem.New(http.StatusConflict, "day-taken", "The group has another game that day", ""))
	case errors.Is(err, games.ErrLocked):
		problem.Write(w, problem.New(http.StatusConflict, "locked", "The game is booked and starts within 24 hours",
			"Nobody in may leave it, and it can be neither called off nor moved."))
	case errors.Is(err, games.ErrNotPlaying):
		problem.Write(w, problem.New(http.StatusConflict, "not-playing", "Nobody of that address is in the game", ""))
	case errors.Is(err, games.ErrNotDue):
		problem.Write(w, problem.New(http.StatusConflict, "not-due", "The game asks nobody to pay now", ""))
	case errors.Is(err, games.ErrClosed):
		problem.Write(w, problem.New(http.StatusConflict, "game-closed", "The game is cancelled or over", ""))
	case errors.Is(err, idempotency.ErrKeyReused):
		keyReused(w)
	default:
		h.internal(w, r, "games", err)
	}
}
