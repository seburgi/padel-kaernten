package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport"
)

// fakeBooker stands in for Padel Ten's booking site.
type fakeBooker struct {
	err   error
	calls []string
}

func (f *fakeBooker) PreviewETennis(_ context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Preview, error) {
	f.calls = append(f.calls, fmt.Sprintf("%s %s %s %d %d %s", id, court, day, start, minutes, l.Username))
	if f.err != nil {
		return sites.Preview{}, f.err
	}
	return sites.Preview{CourtID: 15428, Slots: 5, Prices: []string{"€ 51,00"}, Credit: "Spielguthaben: € 120,00",
		Payments: []string{"Spielguthaben"}, Action: "reservation/save",
		Fields: []sites.Field{{Name: "payment", Kind: "select", Required: true, Options: []string{"Spielguthaben"}}, {Name: "note", Kind: "text"}}}, nil
}

// Booking at Padel Ten (booking-sites.md): Seb alone, on his proposed
// games there, and only a preview.
func TestPreviewBooking(t *testing.T) {
	a := setup(t)
	site := &fakeBooker{}
	a.booking = &transport.Booking{Site: site, Login: sites.Login{Username: "seb", Password: "x"}}
	a.h = a.router(a.pool)
	tomorrow := time.Now().In(time.FixedZone("CET", 3600)).AddDate(0, 0, 1).Format(time.DateOnly)
	w := a.send(seb, "POST", "/api/v1/groups", `{"name":"Runde","kind":"private"}`)
	var g struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	group := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	_ = a.send(seb, "POST", group+"/invitations", fmt.Sprintf(`{"email":%q}`, anna))
	_ = a.send(anna, "POST", group+"/join", "")
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: []string{tomorrow},
		Venues: []sites.Venue{
			{ID: "padel-ten-villach", Name: "Padel Ten Villach", Step: 30, NotBookable: []string{},
				Courts: []sites.Court{{Name: "Court 1", Area: "halle", Free: []sites.Slot{{Day: tomorrow, From: 1080, To: 1260}}}}},
			{ID: "arena-one", Name: "Arena One", Step: 30, NotBookable: []string{},
				Courts: []sites.Court{{Name: "Padel 1", Area: "halle", Free: []sites.Slot{{Day: tomorrow, From: 1080, To: 1260}}}}},
		}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	propose := func(who, venue, court string) string {
		t.Helper()
		w := a.send(who, "POST", group+"/games",
			fmt.Sprintf(`{"venueId":%q,"court":%q,"day":%q,"start":1110,"minutes":90}`, venue, court, tomorrow))
		var game struct{ ID int64 }
		if err := json.Unmarshal(w.Body.Bytes(), &game); w.Code != 201 || err != nil {
			t.Fatalf("propose: %d %s", w.Code, w.Body)
		}
		return fmt.Sprintf("/api/v1/games/%d", game.ID)
	}
	ten := propose(seb, "padel-ten-villach", "Court 1")

	// canBook: Seb on his own game at Padel Ten, nobody else.
	if w := a.do(a.as(seb, "GET", ten, "")); !strings.Contains(w.Body.String(), `"canBook":true`) {
		t.Errorf("seb's game: %s", w.Body)
	}
	if w := a.do(a.as(anna, "GET", ten, "")); strings.Contains(w.Body.String(), `canBook`) {
		t.Errorf("anna sees canBook: %s", w.Body)
	}
	if w := a.do(a.as(seb, "GET", "/api/v1/games", "")); !strings.Contains(w.Body.String(), `"canBook":true`) {
		t.Errorf("seb's list: %s", w.Body)
	}

	if w := a.do(a.as(anna, "POST", ten+"/booking/preview", "")); w.Code != 403 {
		t.Errorf("anna: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(seb, "POST", "/api/v1/games/999999/booking/preview", "")); w.Code != 404 {
		t.Errorf("no such game: %d %s", w.Code, w.Body)
	}
	w = a.do(a.as(seb, "POST", ten+"/booking/preview", ""))
	if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, `"credit":"Spielguthaben: € 120,00"`) ||
		!strings.Contains(body, `"options":["Spielguthaben"]`) || !strings.Contains(body, `"durations":[]`) {
		t.Fatalf("preview: %d %s", w.Code, body)
	}
	if want := "padel-ten-villach Court 1 " + tomorrow + " 1110 90 seb"; len(site.calls) != 1 || site.calls[0] != want {
		t.Errorf("asked the site %q", site.calls)
	}

	site.err = sites.ErrSlotGone
	if w := a.do(a.as(seb, "POST", ten+"/booking/preview", "")); w.Code != 409 || problemType(w) != "court-gone" {
		t.Errorf("gone: %d %s", w.Code, w.Body)
	}
	site.err = &sites.SiteError{Err: sites.ErrSignIn, Message: "Passwort falsch"}
	if w := a.do(a.as(seb, "POST", ten+"/booking/preview", "")); w.Code != 502 || problemType(w) != "booking-site" ||
		!strings.Contains(w.Body.String(), "Passwort falsch") {
		t.Errorf("sign-in: %d %s", w.Code, w.Body)
	}
	site.err = errors.New("down")
	if w := a.do(a.as(seb, "POST", ten+"/booking/preview", "")); w.Code != 502 {
		t.Errorf("down: %d %s", w.Code, w.Body)
	}

	// Elsewhere, or once booked, the app does not book.
	_ = a.send(seb, "PATCH", ten, `{"state":"booked"}`)
	if w := a.do(a.as(seb, "POST", ten+"/booking/preview", "")); w.Code != 409 || problemType(w) != "booking-off" {
		t.Errorf("booked: %d %s", w.Code, w.Body)
	}
	_ = a.send(seb, "PATCH", ten, `{"state":"cancelled"}`)
	arena := propose(seb, "arena-one", "Padel 1")
	if w := a.do(a.as(seb, "POST", arena+"/booking/preview", "")); w.Code != 409 || problemType(w) != "booking-off" {
		t.Errorf("arena one: %d %s", w.Code, w.Body)
	}
}
