package transport_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/seburgi/burgstaller-platform/kit/go/gateway/gatewaytest"

	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
)

func TestPaying(t *testing.T) {
	a := setup(t)
	vienna, _ := time.LoadLocation("Europe/Vienna")
	now := time.Date(2026, 11, 10, 19, 30, 0, 0, vienna)
	a.now = func() time.Time { return now }
	a.h = a.router(a.pool)
	const markus, lisa = "markus@example.at", "lisa@example.at"
	d1 := "2026-11-11"

	w := a.send(seb, "POST", "/api/v1/groups", `{"name":"Runde","kind":"private"}`)
	var g struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	group := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	for _, who := range []string{anna, markus, lisa} {
		_ = a.send(seb, "POST", group+"/invitations", fmt.Sprintf(`{"email":%q}`, who))
		_ = a.send(who, "POST", group+"/join", "")
	}
	_ = a.send(seb, "PUT", "/api/v1/me/name", `{"name":"Seb"}`)
	_ = a.send(anna, "PUT", "/api/v1/me/name", `{"name":"Anna"}`)
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: []string{d1},
		Venues: []sites.Venue{{ID: "villach", Name: "Padel Villach", Step: 30, NotBookable: []string{},
			Courts: []sites.Court{{Name: "Court 1", Free: []sites.Slot{{Day: d1, From: 1080, To: 1260, PricePerHour: &sites.Money{Amount: 4000, Currency: "EUR"}}}}}}}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	w = a.send(seb, "POST", group+"/games", fmt.Sprintf(`{"venueId":"villach","court":"Court 1","day":%q,"start":1080,"minutes":90}`, d1))
	var game struct{ ID int64 }
	if err := json.Unmarshal(w.Body.Bytes(), &game); err != nil || game.ID == 0 {
		t.Fatalf("propose: %d %s", w.Code, w.Body)
	}
	path := fmt.Sprintf("/api/v1/games/%d", game.ID)
	// A game from before the accounts asks who paid (konto.md).
	if _, err := a.pool.Exec(t.Context(), `UPDATE games SET pay = true, konto = false WHERE id = $1`, game.ID); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{anna, markus, lisa} {
		_ = a.send(who, "PUT", path+"/players/me", `{"answer":"in"}`)
	}
	_ = a.send(seb, "PATCH", path, `{"state":"booked"}`)
	if w := a.send(anna, "PUT", path+"/paid", fmt.Sprintf(`{"email":%q,"paid":true}`, anna)); w.Code != 409 || problemType(w) != "not-due" {
		t.Errorf("before: %d %s", w.Code, w.Body)
	}
	a.queue.take()

	// The evening after the game: Anna says she paid, Seb hears of it.
	now = time.Date(2026, 11, 11, 21, 0, 0, 0, vienna)
	if w := a.send(markus, "PUT", path+"/paid", fmt.Sprintf(`{"email":%q,"paid":true}`, anna)); w.Code != 403 || problemType(w) != "not-allowed" {
		t.Errorf("markus for anna: %d %s", w.Code, w.Body)
	}
	w = a.send(anna, "PUT", path+"/paid", fmt.Sprintf(`{"email":%q,"paid":true}`, anna))
	var out struct {
		PayDue bool
		Lineup []struct {
			Email string
			Paid  bool
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || !out.PayDue {
		t.Fatalf("anna pays: %d %s", w.Code, w.Body)
	}
	for _, p := range out.Lineup {
		if p.Paid != (p.Email == anna) {
			t.Errorf("paid: %+v", out.Lineup)
		}
	}
	if sent := a.queue.take(); len(sent) != 1 || sent[0].Kind != notify.KindPay || !sameSet(sent[0].To, seb) ||
		sent[0].Title != "Anna hat bezahlt" || sent[0].Body != "Spiel Mi 11.11., 18:00 in Padel Villach. Noch offen: markus, lisa." {
		t.Errorf("paid sent %+v", sent)
	}
	if w := a.send(seb, "PUT", path+"/paid", fmt.Sprintf(`{"email":%q,"paid":true}`, seb)); w.Code != 409 || problemType(w) != "not-playing" {
		t.Errorf("seb booked: %d %s", w.Code, w.Body)
	}
	// Not on the evening of the game.
	if w := a.do(gatewaytest.From(nudgeAccount, "POST", "/nudge", "")); w.Body.String() != "{}\n" {
		t.Errorf("evening: %s", w.Body)
	}

	// The morning after, those who owe are reminded, once.
	now = time.Date(2026, 11, 12, 10, 0, 0, 0, vienna)
	if w := a.do(gatewaytest.From(nudgeAccount, "POST", "/nudge", "")); w.Body.String() != `{"pay":1}`+"\n" {
		t.Errorf("morning: %s", w.Body)
	}
	if sent := a.queue.take(); len(sent) != 1 || sent[0].Kind != notify.KindPay || !sameSet(sent[0].To, markus, lisa) ||
		sent[0].Title != "Hast du schon bezahlt?" || sent[0].URL != path[len("/api/v1"):] ||
		sent[0].Body != "Mi 11.11., 18:00 in Padel Villach: dein Anteil von 15 € geht an Seb. Schon bezahlt? Dann bestätige es im Spiel." {
		t.Errorf("reminder %+v", sent)
	}
	if w := a.do(gatewaytest.From(nudgeAccount, "POST", "/nudge", "")); w.Body.String() != "{}\n" {
		t.Errorf("again: %s", w.Body)
	}
	// Still listed while someone owes.
	w = a.send(lisa, "GET", "/api/v1/games", "")
	var list struct{ Items []struct{ ID int64 } }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Errorf("listed: %s", w.Body)
	}
}
