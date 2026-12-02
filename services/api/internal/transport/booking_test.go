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
	err, bookErr, cancelErr, goneErr error
	calls                            []string
	booked                           []string
	looked                           []string
	gone                             []string
}

func (f *fakeBooker) CancelETennis(_ context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Cancelled, error) {
	if f.goneErr != nil {
		return sites.Cancelled{}, f.goneErr
	}
	f.gone = append(f.gone, fmt.Sprintf("%s %s %s %d %d %s", id, court, day, start, minutes, l.Username))
	return sites.Cancelled{Message: "Reservierung storniert"}, nil
}

func (f *fakeBooker) PreviewCancelETennis(_ context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.CancelPreview, error) {
	if f.cancelErr != nil {
		return sites.CancelPreview{}, f.cancelErr
	}
	f.looked = append(f.looked, fmt.Sprintf("%s %s %s %d %d %s", id, court, day, start, minutes, l.Username))
	return sites.CancelPreview{Found: true, ID: "17020572", Cancellable: true, Clues: []string{"cell tag: div"}}, nil
}

func (f *fakeBooker) BookETennis(_ context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Booked, error) {
	if f.bookErr != nil {
		return sites.Booked{}, f.bookErr
	}
	f.booked = append(f.booked, fmt.Sprintf("%s %s %s %d %d %s", id, court, day, start, minutes, l.Username))
	return sites.Booked{Message: "Reservierung gespeichert"}, nil
}

func (f *fakeBooker) PreviewETennis(_ context.Context, id, court, day string, start, minutes int, l sites.Login) (sites.Preview, error) {
	f.calls = append(f.calls, fmt.Sprintf("%s %s %s %d %d %s", id, court, day, start, minutes, l.Username))
	if f.err != nil {
		return sites.Preview{}, f.err
	}
	return sites.Preview{CourtID: 15428, Slots: 5, Prices: []string{"€ 51,00"}, Credit: "Spielguthaben: € 120,00",
		Payments: []string{"Spielguthaben"}, Action: "reservation/save", Ends: "20:00", Pays: "über Wertguthaben",
		Fields: []sites.Field{{Name: "payment", Kind: "select", Required: true, Options: []string{"Spielguthaben"}}, {Name: "note", Kind: "text"}}}, nil
}

// Booking at Padel Ten (booking-sites.md): Seb alone, on his proposed
// games there, and only a preview.
func TestPreviewBooking(t *testing.T) {
	a := setup(t)
	site := &fakeBooker{}
	a.booking = &transport.Booking{Site: site, Login: sites.Login{Username: "seb", Password: "x"}}
	a.h = a.router(a.pool)
	tomorrow := time.Now().In(sites.Vienna).AddDate(0, 0, 3).Format(time.DateOnly)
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
		!strings.Contains(body, `"options":["Spielguthaben"]`) || !strings.Contains(body, `"durations":[]`) ||
		!strings.Contains(body, `"bookable":true`) || !strings.Contains(body, `"ends":"20:00"`) {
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

// Booking for real (booking-sites.md): Seb alone, paid from his credit,
// never within 24 hours of the game; the game is then booked.
func TestBookGame(t *testing.T) {
	a := setup(t)
	site := &fakeBooker{}
	a.booking = &transport.Booking{Site: site, Login: sites.Login{Username: "seb", Password: "x"}}
	later := time.Now().In(sites.Vienna).AddDate(0, 0, 3)
	day := later.Format(time.DateOnly)
	a.h = a.router(a.pool)
	w := a.send(seb, "POST", "/api/v1/groups", `{"name":"Runde","kind":"private"}`)
	var g struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	group := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	_ = a.send(seb, "POST", group+"/invitations", fmt.Sprintf(`{"email":%q}`, anna))
	_ = a.send(anna, "POST", group+"/join", "")
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: []string{day},
		Venues: []sites.Venue{{ID: "padel-ten-villach", Name: "Padel Ten Villach", Step: 30, NotBookable: []string{},
			Courts: []sites.Court{{Name: "Court 1", Area: "halle", Free: []sites.Slot{{Day: day, From: 1080, To: 1260}}}}}}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	w = a.send(seb, "POST", group+"/games", fmt.Sprintf(`{"venueId":"padel-ten-villach","court":"Court 1","day":%q,"start":1110,"minutes":90}`, day))
	var game struct{ ID int64 }
	if err := json.Unmarshal(w.Body.Bytes(), &game); w.Code != 201 || err != nil {
		t.Fatalf("propose: %d %s", w.Code, w.Body)
	}
	path := fmt.Sprintf("/api/v1/games/%d", game.ID)
	_ = a.send(anna, "PUT", path+"/players/me", `{"answer":"in"}`)

	if w := a.do(a.as(seb, "POST", path+"/booking", "")); w.Code != 400 {
		t.Errorf("no Idempotency-Key: %d %s", w.Code, w.Body)
	}
	if w := a.send(anna, "POST", path+"/booking", ""); w.Code != 403 {
		t.Errorf("anna: %d %s", w.Code, w.Body)
	}

	// Within 24 hours of the start: never.
	start := time.Date(later.Year(), later.Month(), later.Day(), 18, 30, 0, 0, sites.Vienna)
	a.now = func() time.Time { return start.Add(-23 * time.Hour) }
	a.h = a.router(a.pool)
	if w := a.send(seb, "POST", path+"/booking", ""); w.Code != 409 || problemType(w) != "too-late" {
		t.Errorf("within 24 hours: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(seb, "POST", path+"/booking/preview", "")); !strings.Contains(w.Body.String(), `"bookable":false`) {
		t.Errorf("preview within 24 hours: %s", w.Body)
	}
	a.now = nil
	a.h = a.router(a.pool)

	site.bookErr = &sites.SiteError{Err: sites.ErrRefused, Message: "Zu wenig Guthaben"}
	if w := a.send(seb, "POST", path+"/booking", ""); w.Code != 502 || !strings.Contains(w.Body.String(), "Zu wenig Guthaben") {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}
	site.bookErr = sites.ErrSlotGone
	if w := a.send(seb, "POST", path+"/booking", ""); w.Code != 409 || problemType(w) != "court-gone" {
		t.Errorf("gone: %d %s", w.Code, w.Body)
	}
	site.bookErr = nil
	a.queue.take()
	w = a.send(seb, "POST", path+"/booking", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"booked"`) || strings.Contains(w.Body.String(), "canBook") {
		t.Fatalf("book: %d %s", w.Code, w.Body)
	}
	if want := "padel-ten-villach Court 1 " + day + " 1110 90 seb"; len(site.booked) != 1 || site.booked[0] != want {
		t.Errorf("booked %q", site.booked)
	}
	if len(a.queue.take()) == 0 {
		t.Error("nobody told it is booked")
	}
	if w := a.send(seb, "POST", path+"/booking", ""); w.Code != 409 || problemType(w) != "booking-off" || len(site.booked) != 1 {
		t.Errorf("again: %d %s", w.Code, w.Body)
	}

	// Booked: the app may look up the reservation and cancel it, Seb alone.
	if w := a.do(a.as(seb, "GET", path, "")); !strings.Contains(w.Body.String(), `"canCancel":true`) {
		t.Errorf("no canCancel for seb: %s", w.Body)
	}
	if w := a.do(a.as(anna, "GET", path, "")); strings.Contains(w.Body.String(), "canCancel") {
		t.Errorf("anna sees canCancel: %s", w.Body)
	}
	if w := a.do(a.as(anna, "POST", path+"/booking/cancel/preview", "")); w.Code != 403 {
		t.Errorf("anna looks up: %d %s", w.Code, w.Body)
	}
	w = a.do(a.as(seb, "POST", path+"/booking/cancel/preview", ""))
	if w.Code != 200 || w.Body.String() != `{"cancellable":true,"found":true}`+"\n" {
		t.Errorf("cancel preview: %d %q", w.Code, w.Body)
	}
	if want := "padel-ten-villach Court 1 " + day + " 1110 90 seb"; len(site.looked) != 1 || site.looked[0] != want {
		t.Errorf("looked up %q", site.looked)
	}
	site.cancelErr = &sites.SiteError{Err: sites.ErrSignIn, Message: "Passwort falsch"}
	if w := a.do(a.as(seb, "POST", path+"/booking/cancel/preview", "")); w.Code != 502 || !strings.Contains(w.Body.String(), "Passwort falsch") {
		t.Errorf("sign-in: %d %s", w.Code, w.Body)
	}
	site.cancelErr = nil

	if w := a.do(a.as(seb, "POST", path+"/booking/cancel", "")); w.Code != 400 {
		t.Errorf("cancel without Idempotency-Key: %d %s", w.Code, w.Body)
	}
	if w := a.send(anna, "POST", path+"/booking/cancel", ""); w.Code != 403 || len(site.gone) != 0 {
		t.Errorf("anna cancels: %d %s", w.Code, w.Body)
	}
	// Within 24 hours: never; the preview says so too.
	a.now = func() time.Time { return start.Add(-23 * time.Hour) }
	a.h = a.router(a.pool)
	if w := a.send(seb, "POST", path+"/booking/cancel", ""); w.Code != 409 || problemType(w) != "too-late" || len(site.gone) != 0 {
		t.Errorf("cancel within 24 hours: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(seb, "POST", path+"/booking/cancel/preview", "")); !strings.Contains(w.Body.String(), `"cancellable":false`) {
		t.Errorf("cancel preview within 24 hours: %s", w.Body)
	}
	a.now = nil
	a.h = a.router(a.pool)
	site.goneErr = sites.ErrNoReservation
	if w := a.send(seb, "POST", path+"/booking/cancel", ""); w.Code != 409 || problemType(w) != "no-reservation" {
		t.Errorf("no reservation: %d %s", w.Code, w.Body)
	}
	site.goneErr = &sites.SiteError{Err: sites.ErrRefused, Message: "Zu spät"}
	if w := a.send(seb, "POST", path+"/booking/cancel", ""); w.Code != 502 || !strings.Contains(w.Body.String(), "Zu spät") {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}
	site.goneErr = nil
	a.queue.take()
	w = a.send(seb, "POST", path+"/booking/cancel", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"proposed"`) || !strings.Contains(w.Body.String(), `"canBook":true`) {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	if want := "padel-ten-villach Court 1 " + day + " 1110 90 seb"; len(site.gone) != 1 || site.gone[0] != want {
		t.Errorf("cancelled %q", site.gone)
	}
	if told := a.queue.take(); len(told) == 0 || !strings.HasPrefix(told[0].Title, "Nicht mehr gebucht: ") ||
		!strings.Contains(told[0].Body, "wieder als Vorschlag") {
		t.Errorf("nobody told it is no longer booked: %+v", told)
	}
	if w := a.send(seb, "POST", path+"/booking/cancel", ""); w.Code != 409 || problemType(w) != "booking-off" || len(site.gone) != 1 {
		t.Errorf("cancel again: %d %s", w.Code, w.Body)
	}

	_ = a.send(seb, "PATCH", path, `{"state":"cancelled","note":"Test"}`)
	if w := a.do(a.as(seb, "POST", path+"/booking/cancel/preview", "")); w.Code != 409 || problemType(w) != "booking-off" {
		t.Errorf("cancelled: %d %s", w.Code, w.Body)
	}
}
