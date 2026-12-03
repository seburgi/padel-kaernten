package transport_test

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/seburgi/burgstaller-platform/kit/go/gateway/gatewaytest"

	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport"
)

// Cancelling along (booking-sites.md): a game the app booked with Seb's
// login that whoever proposed it calls off or moves is cancelled at Padel
// Ten too while that is free, and Seb hears either way. The credit the
// booking form showed is kept and shown to Seb alone.
func TestRelease(t *testing.T) {
	const markus, lisa = "markus@example.at", "lisa@example.at"
	a := setup(t)
	credit := 15000
	site := &fakeBooker{credit: &credit}
	a.booking = &transport.Booking{Site: site, Login: sites.Login{Username: "seb", Password: "x"}}
	var shift time.Duration
	a.now = func() time.Time { return time.Now().Add(shift) }
	now := time.Now().In(sites.Vienna)
	var days []string
	var free []sites.Slot
	for i := range 6 {
		d := now.AddDate(0, 0, 3+i).Format(time.DateOnly)
		days = append(days, d)
		free = append(free, sites.Slot{Day: d, From: 480, To: 1320, PricePerHour: &sites.Money{Amount: 2200, Currency: "EUR"}})
	}
	a.h = a.router(a.pool)
	w := a.send(seb, "POST", "/api/v1/groups", `{"name":"Runde","kind":"private"}`)
	var g struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	group := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	for _, who := range []string{anna, markus, lisa} {
		_ = a.send(seb, "POST", group+"/invitations", fmt.Sprintf(`{"email":%q}`, who))
		_ = a.send(who, "POST", group+"/join", "")
	}
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: days,
		Venues: []sites.Venue{{ID: "padel-ten-villach", Name: "Padel Ten Villach", Step: 30, NotBookable: []string{},
			Courts: []sites.Court{{Name: "Court 1", Area: "halle", Free: free}, {Name: "Court 2", Area: "halle", Free: free}}}}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	// Seb has no credit to see before the app booked anything.
	if w := a.do(a.as(seb, "GET", "/api/v1/booking/credit", "")); w.Code != 404 || problemType(w) != "no-credit" {
		t.Errorf("credit before any booking: %d %s", w.Code, w.Body)
	}
	// booked is a game of Anna's on day i, booked by the app for Seb.
	booked := func(i int) string {
		t.Helper()
		w := a.send(anna, "POST", group+"/games",
			fmt.Sprintf(`{"venueId":"padel-ten-villach","court":"Court 1","day":%q,"start":600,"minutes":90}`, days[i]))
		var game struct{ ID int64 }
		if err := json.Unmarshal(w.Body.Bytes(), &game); w.Code != 201 || err != nil {
			t.Fatalf("propose: %d %s", w.Code, w.Body)
		}
		path := fmt.Sprintf("/api/v1/games/%d", game.ID)
		for _, p := range []string{seb, markus, lisa} {
			if w := a.send(p, "PUT", path+"/players/me", `{"answer":"in"}`); w.Code != 200 {
				t.Fatalf("%s joins: %d %s", p, w.Code, w.Body)
			}
		}
		for _, job := range a.tasks.take() {
			r := gatewaytest.From(apiAccount, "POST", transport.BookPath, "")
			r.Body = io.NopCloser(strings.NewReader(job))
			r.Header.Set("Content-Type", "application/json")
			if w := a.do(r); w.Code != 204 {
				t.Fatalf("task: %d %s", w.Code, w.Body)
			}
		}
		if w := a.do(a.as(anna, "GET", path, "")); !strings.Contains(w.Body.String(), `"state":"booked"`) {
			t.Fatalf("not booked by the app: %s", w.Body)
		}
		a.queue.take()
		return path
	}
	toSeb := func() []notify.Message {
		var out []notify.Message
		for _, m := range a.queue.take() {
			if len(m.To) == 1 && m.To[0] == seb {
				out = append(out, m)
			}
		}
		return out
	}

	// The credit: what the form showed, less the game's 33 €; Seb alone.
	first := booked(0)
	w = a.do(a.as(seb, "GET", "/api/v1/booking/credit", ""))
	if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, `"credit":{"amount":11700,"currency":"EUR"}`) ||
		!strings.Contains(body, `"before":{"amount":15000`) || !strings.Contains(body, `"venueName":"Padel Ten Villach"`) {
		t.Errorf("credit: %d %s", w.Code, body)
	}
	if w := a.do(a.as(anna, "GET", "/api/v1/booking/credit", "")); w.Code != 403 || problemType(w) != "not-owner" {
		t.Errorf("anna sees the credit: %d %s", w.Code, w.Body)
	}

	// Anna calls it off: cancelled at Padel Ten too.
	if w := a.send(anna, "PATCH", first, `{"state":"cancelled","note":"Regen"}`); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	if want := "padel-ten-villach Court 1 " + days[0] + " 600 90 seb"; len(site.gone) != 1 || site.gone[0] != want {
		t.Errorf("cancelled at the site %q", site.gone)
	}
	if told := toSeb(); len(told) != 1 || !strings.HasPrefix(told[0].Title, "Storniert: ") || !strings.Contains(told[0].Body, "abgesagt") {
		t.Errorf("seb told %+v", told)
	}
	// Saying it again changes nothing and cancels nothing more.
	_ = a.send(anna, "PATCH", first, `{"state":"cancelled","note":"Regen"}`)
	if len(site.gone) != 1 {
		t.Errorf("cancelled twice: %q", site.gone)
	}

	// Anna moves one to another day: its reservation goes, the game is proposed.
	second := booked(1)
	move := fmt.Sprintf(`{"move":{"venueId":"padel-ten-villach","court":"Court 1","day":%q,"start":600,"minutes":90}}`, days[2])
	if w := a.send(anna, "PATCH", second, move); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"proposed"`) {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	if len(site.gone) != 2 || !strings.Contains(site.gone[1], days[1]) {
		t.Errorf("not cancelled on moving: %q", site.gone)
	}
	if told := toSeb(); len(told) != 1 || !strings.Contains(told[0].Body, "verschoben") {
		t.Errorf("seb told %+v", told)
	}

	// Another court at the same time keeps the booking: nothing cancelled,
	// Seb told to change it there.
	third := booked(3)
	court := fmt.Sprintf(`{"move":{"venueId":"padel-ten-villach","court":"Court 2","day":%q,"start":600,"minutes":90}}`, days[3])
	if w := a.send(anna, "PATCH", third, court); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"booked"`) {
		t.Fatalf("court change: %d %s", w.Code, w.Body)
	}
	if len(site.gone) != 2 {
		t.Errorf("cancelled on a court change: %q", site.gone)
	}
	if told := toSeb(); len(told) != 1 || !strings.HasPrefix(told[0].Title, "Anderer Platz: ") {
		t.Errorf("seb told %+v", told)
	}

	// Padel Ten refuses: the game is off anyway, Seb hears to cancel himself.
	fourth := booked(4)
	site.goneErr = &sites.SiteError{Err: sites.ErrRefused, Message: "Nicht möglich"}
	if w := a.send(anna, "PATCH", fourth, `{"state":"cancelled"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"cancelled"`) {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	if told := toSeb(); len(told) != 1 || !strings.HasPrefix(told[0].Title, "Nicht storniert: ") || !strings.Contains(told[0].Body, "Nicht möglich") {
		t.Errorf("seb told %+v", told)
	}
	site.goneErr = nil

	// Within 24 hours the game cannot be called off at all (Seb,
	// 2026-12-03): the reservation stays and whoever is in pays.
	fifth := booked(5)
	shift = time.Duration(8) * 24 * time.Hour
	if w := a.send(anna, "PATCH", fifth, `{"state":"cancelled"}`); w.Code != 409 || problemType(w) != "locked" {
		t.Errorf("called off within 24 hours: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(anna, "GET", fifth, "")); !strings.Contains(w.Body.String(), `"locked":true`) {
		t.Errorf("not shown locked: %s", w.Body)
	}
	if len(site.gone) != 2 || len(toSeb()) != 0 {
		t.Errorf("cancelled within 24 hours: %q", site.gone)
	}
}
