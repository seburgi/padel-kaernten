package transport_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
)

// The Konto over the API (konto.md): shares of a game once it is over,
// payments both ways, rejecting, a game's lines, expenses and changes.
func TestKontoAPI(t *testing.T) {
	const markus, lisa, eva = "markus@example.at", "lisa@example.at", "eva@example.at"
	a := setup(t)
	var shift time.Duration
	a.now = func() time.Time { return time.Now().Add(shift) }
	a.h = a.router(a.pool)
	day := time.Now().In(sites.Vienna).AddDate(0, 0, 2).Format(time.DateOnly)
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
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: []string{day},
		Venues: []sites.Venue{{ID: "villach", Name: "Padel Villach", Step: 30, NotBookable: []string{},
			Courts: []sites.Court{{Name: "Court 1", Free: []sites.Slot{{Day: day, From: 600, To: 1260,
				PricePerHour: &sites.Money{Amount: 2200, Currency: "EUR"}}}}}}}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	w = a.send(seb, "POST", group+"/games", fmt.Sprintf(`{"venueId":"villach","court":"Court 1","day":%q,"start":600,"minutes":90}`, day))
	var game struct{ ID int64 }
	if err := json.Unmarshal(w.Body.Bytes(), &game); err != nil || game.ID == 0 {
		t.Fatalf("propose: %d %s", w.Code, w.Body)
	}
	path := fmt.Sprintf("/api/v1/games/%d", game.ID)
	if !strings.Contains(w.Body.String(), `"konto":true`) {
		t.Errorf("a new game is not on the accounts: %s", w.Body)
	}
	for _, who := range []string{anna, markus, lisa} {
		_ = a.send(who, "PUT", path+"/players/me", `{"answer":"in"}`)
	}
	_ = a.send(seb, "PATCH", path, `{"state":"booked"}`)
	if w := a.do(a.as(anna, "GET", "/api/v1/konto", "")); w.Code != 200 || !strings.HasPrefix(w.Body.String(), `{"balances":[],"coming":[{"amount":{"amount":-825,"currency":"EUR"}`) ||
		!strings.Contains(w.Body.String(), `"kind":"coming"`) || !strings.Contains(w.Body.String(), `"entries":[],"people":[{`) ||
		!strings.Contains(w.Body.String(), `"name":"Seb"`) || strings.Contains(w.Body.String(), anna) {
		t.Errorf("before the game: %d %s", w.Code, w.Body)
	}

	// Three days later the game is over: 33 € over four, 8,25 € each to Seb.
	shift = 3 * 24 * time.Hour
	w = a.do(a.as(anna, "GET", "/api/v1/konto", ""))
	if body := w.Body.String(); strings.Contains(body, `"kind":"coming"`) {
		t.Errorf("still coming once over: %s", body)
	}
	if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, `"balances":[{"amount":{"amount":-825,"currency":"EUR"},"person":{"email":"seb@example.at","name":"Seb"}}]`) ||
		!strings.Contains(body, `"kind":"share"`) || !strings.Contains(body, `"venueName":"Padel Villach"`) {
		t.Fatalf("anna's account: %d %s", w.Code, body)
	}
	w = a.do(a.as(seb, "GET", "/api/v1/konto", ""))
	var konto struct {
		Balances []struct {
			Person struct{ Email string }
			Amount struct{ Amount int }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &konto); err != nil || len(konto.Balances) != 3 || konto.Balances[0].Amount.Amount != 825 {
		t.Errorf("seb's account: %s", w.Body)
	}

	// Anna transfers 50 €: Seb hears of it and may reject it.
	a.queue.take()
	w = a.send(anna, "POST", "/api/v1/konto/payments", `{"to":"seb@example.at","amount":5000,"note":"Für die nächsten Spiele"}`)
	var pay struct {
		ID     int64
		Amount struct{ Amount int }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &pay); w.Code != 201 || err != nil || pay.Amount.Amount != 5000 {
		t.Fatalf("pay: %d %s", w.Code, w.Body)
	}
	if told := a.queue.take(); len(told) != 1 || told[0].To[0] != seb || !strings.Contains(told[0].Title, "Anna hat dir 50 € überwiesen") {
		t.Errorf("seb told: %+v", told)
	}
	if w := a.do(a.as(anna, "GET", "/api/v1/konto", "")); !strings.Contains(w.Body.String(), `"amount":{"amount":4175`) {
		t.Errorf("anna's credit: %s", w.Body)
	}
	if w := a.do(a.as(seb, "GET", "/api/v1/konto", "")); !strings.Contains(w.Body.String(), `"canReject":true`) ||
		!strings.Contains(w.Body.String(), `"toMe":true`) {
		t.Errorf("seb may not reject: %s", w.Body)
	}
	reject := fmt.Sprintf("/api/v1/konto/payments/%d/reject", pay.ID)
	if w := a.send(anna, "POST", reject, ""); w.Code != 403 || problemType(w) != "not-creditor" {
		t.Errorf("anna rejects: %d %s", w.Code, w.Body)
	}
	if w := a.send(markus, "POST", reject, ""); w.Code != 404 || problemType(w) != "no-entry" {
		t.Errorf("markus rejects: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "POST", reject, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"rejected":true`) {
		t.Errorf("seb rejects: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(anna, "GET", "/api/v1/konto", "")); !strings.Contains(w.Body.String(), `"amount":{"amount":-825`) {
		t.Errorf("after rejecting: %s", w.Body)
	}
	// Seb got cash from Markus; nobody outside one's groups.
	if w := a.send(seb, "POST", "/api/v1/konto/payments", `{"from":"markus@example.at","amount":825}`); w.Code != 201 {
		t.Errorf("received: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "POST", "/api/v1/konto/payments", fmt.Sprintf(`{"to":%q,"amount":100}`, eva)); w.Code != 409 || problemType(w) != "not-together" {
		t.Errorf("a stranger: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "POST", "/api/v1/konto/payments", `{"to":"anna@example.at","from":"markus@example.at","amount":100}`); w.Code != 400 {
		t.Errorf("both: %d %s", w.Code, w.Body)
	}

	// The game's lines; Lisa bought drinks for Anna and Seb, Anna changes
	// her own part.
	w = a.do(a.as(lisa, "GET", path+"/konto", ""))
	var lines struct {
		Lines []struct {
			ID     int64
			Kind   string
			Debtor struct{ Email string }
		}
		People []struct{ Email string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lines); w.Code != 200 || err != nil || len(lines.Lines) != 3 || len(lines.People) != 4 {
		t.Fatalf("lines: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(eva, "GET", path+"/konto", "")); w.Code != 404 {
		t.Errorf("eva sees the lines: %d %s", w.Code, w.Body)
	}
	w = a.send(lisa, "POST", path+"/expenses", `{"note":"Getränke","parts":[{"email":"anna@example.at","amount":450},{"email":"seb@example.at","amount":450}]}`)
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"note":"Getränke"`) {
		t.Fatalf("expense: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lines); err != nil || len(lines.Lines) != 5 {
		t.Fatalf("lines after: %s", w.Body)
	}
	var annas int64
	for _, l := range lines.Lines {
		if l.Kind == "expense" && l.Debtor.Email == anna {
			annas = l.ID
		}
	}
	w = a.send(anna, "PUT", fmt.Sprintf("%s/konto/%d", path, annas), `{"amount":350}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"amount":{"amount":350,"currency":"EUR"},"changed":true`) {
		t.Errorf("change: %d %s", w.Code, w.Body)
	}
	if w := a.send(anna, "PUT", fmt.Sprintf("%s/konto/%d", path, annas), `{"amount":-1}`); w.Code != 400 {
		t.Errorf("negative: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(seb, "GET", "/api/v1/konto", "")); !strings.Contains(w.Body.String(), `{"amount":{"amount":375,"currency":"EUR"},"person":{"email":"lisa@example.at"`) {
		t.Errorf("seb and lisa: %s", w.Body)
	}
}
