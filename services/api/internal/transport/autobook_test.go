package transport_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seburgi/burgstaller-platform/kit/go/gateway/gatewaytest"

	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/slots/sites"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport"
)

// The app booking by itself (booking-sites.md, "Booking by itself"): once
// every place of a game Seb is in at Padel Ten is taken, it books with his
// login, marks the game booked by him, and tells him either way.
func TestAutoBook(t *testing.T) {
	const markus, lisa, eva = "markus@example.at", "lisa@example.at", "eva@example.at"
	a := setup(t)
	site := &fakeBooker{}
	a.booking = &transport.Booking{Site: site, Login: sites.Login{Username: "seb", Password: "x"}}
	now := time.Now().In(sites.Vienna)
	var days []string
	var free []sites.Slot
	for i := range 5 {
		d := now.AddDate(0, 0, 3+i).Format(time.DateOnly)
		days, free = append(days, d), append(free, sites.Slot{Day: d, From: 480, To: 1320})
	}
	a.h = a.router(a.pool)
	w := a.send(seb, "POST", "/api/v1/groups", `{"name":"Runde","kind":"private"}`)
	var g struct{ ID int64 }
	_ = json.Unmarshal(w.Body.Bytes(), &g)
	group := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	for _, who := range []string{anna, markus, lisa, eva} {
		_ = a.send(seb, "POST", group+"/invitations", fmt.Sprintf(`{"email":%q}`, who))
		_ = a.send(who, "POST", group+"/join", "")
	}
	a.sites.snap = &sites.Snapshot{TakenAt: time.Now().UTC().Truncate(time.Second), Days: days,
		Venues: []sites.Venue{{ID: "padel-ten-villach", Name: "Padel Ten Villach", Step: 30, NotBookable: []string{},
			Courts: []sites.Court{{Name: "Court 1", Area: "halle", Free: free}}}}}
	if w := a.send(seb, "POST", "/api/v1/slots/refresh", ""); w.Code != 200 {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	// Each game on a day of its own, at 10:00: a group has one game a day.
	propose := func(who string, i int) string {
		t.Helper()
		w := a.send(who, "POST", group+"/games",
			fmt.Sprintf(`{"venueId":"padel-ten-villach","court":"Court 1","day":%q,"start":600,"minutes":90}`, days[i]))
		var game struct{ ID int64 }
		if err := json.Unmarshal(w.Body.Bytes(), &game); w.Code != 201 || err != nil {
			t.Fatalf("propose: %d %s", w.Code, w.Body)
		}
		return fmt.Sprintf("/api/v1/games/%d", game.ID)
	}
	join := func(path string, who ...string) {
		t.Helper()
		for _, p := range who {
			if w := a.send(p, "PUT", path+"/players/me", `{"answer":"in"}`); w.Code != 200 {
				t.Fatalf("%s joins: %d %s", p, w.Code, w.Body)
			}
		}
	}
	task := func(caller, body string) *httptest.ResponseRecorder {
		r := gatewaytest.From(caller, "POST", transport.BookPath, "")
		r.Body = io.NopCloser(strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return a.do(r)
	}
	toSeb := func(sent []notify.Message) []notify.Message {
		var out []notify.Message
		for _, m := range sent {
			if len(m.To) == 1 && m.To[0] == seb {
				out = append(out, m)
			}
		}
		return out
	}

	// Anna's game: Seb in, but not full yet, nothing is booked.
	path := propose(anna, 0)
	join(path, seb, markus)
	if jobs := a.tasks.take(); len(jobs) != 0 {
		t.Fatalf("booked before four are in: %q", jobs)
	}
	// Seb, in, may book it himself.
	if w := a.do(a.as(seb, "GET", path, "")); !strings.Contains(w.Body.String(), `"canBook":true`) {
		t.Errorf("seb may not book anna's game: %s", w.Body)
	}
	a.queue.take()
	join(path, lisa)
	jobs := a.tasks.take()
	if len(jobs) != 1 || a.tasks.paths[0] != transport.BookPath {
		t.Fatalf("no booking task once four are in: %q", jobs)
	}
	full := a.queue.take()
	if len(full) != 1 || full[0].To[0] != anna || !strings.Contains(full[0].Body, "Die App bucht jetzt selbst") {
		t.Errorf("anna not told the app books: %+v", full)
	}
	if len(site.booked) != 0 {
		t.Fatal("booked before the task came back")
	}

	// Only the queue's account may run it.
	if w := task(gatewayAccount, jobs[0]); w.Code != http.StatusForbidden || problemType(w) != "not-the-queue" {
		t.Errorf("gateway books: %d %s", w.Code, w.Body)
	}
	if w := task(apiAccount, "{"); w.Code != 400 {
		t.Errorf("broken task: %d %s", w.Code, w.Body)
	}
	if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent {
		t.Fatalf("task: %d %s", w.Code, w.Body)
	}
	if want := "padel-ten-villach Court 1 " + days[0] + " 600 90 seb"; len(site.booked) != 1 || site.booked[0] != want {
		t.Errorf("booked %q", site.booked)
	}
	w = a.do(a.as(anna, "GET", path, ""))
	if body := w.Body.String(); !strings.Contains(body, `"state":"booked"`) ||
		!strings.Contains(body, fmt.Sprintf(`"bookedBy":{"email":%q`, seb)) || strings.Contains(body, "canCancel") {
		t.Errorf("anna's game after: %s", body)
	}
	if w := a.do(a.as(seb, "GET", path, "")); !strings.Contains(w.Body.String(), `"canCancel":true`) {
		t.Errorf("seb may not cancel what he booked: %s", w.Body)
	}
	told := a.queue.take()
	if mine := toSeb(told); len(mine) != 1 || !strings.HasPrefix(mine[0].Title, "Automatisch gebucht: ") {
		t.Errorf("seb not told: %+v", told)
	}
	var others bool
	for _, m := range told {
		if strings.HasPrefix(m.Title, "Gebucht: ") && strings.Contains(m.Body, "seb hat gebucht") {
			others = true
		}
	}
	if !others {
		t.Errorf("the others not told who booked: %+v", told)
	}
	// The same task again books nothing more.
	if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent || len(site.booked) != 1 {
		t.Errorf("again: %d, booked %q", w.Code, site.booked)
	}
	// Anna, who proposed it, may not set it back; Seb, who booked, cancels.
	if w := a.send(anna, "POST", path+"/booking/cancel", ""); w.Code != 403 {
		t.Errorf("anna cancels: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "POST", path+"/booking/cancel", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"proposed"`) ||
		strings.Contains(w.Body.String(), "bookedBy") {
		t.Errorf("seb cancels: %d %s", w.Code, w.Body)
	}

	// The court gone at the venue: Seb hears why, the game stays proposed.
	gone := propose(markus, 1)
	join(gone, anna, lisa)
	a.queue.take()
	join(gone, seb)
	jobs = a.tasks.take()
	if len(jobs) != 1 {
		t.Fatalf("no task when seb is the fourth: %q", jobs)
	}
	site.bookErr = sites.ErrSlotGone
	if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent {
		t.Fatalf("task: %d %s", w.Code, w.Body)
	}
	if mine := toSeb(a.queue.take()); len(mine) != 1 || !strings.Contains(mine[0].Body, "nicht mehr frei") {
		t.Errorf("seb not told the court is gone: %+v", mine)
	}
	if w := a.do(a.as(seb, "GET", gone, "")); !strings.Contains(w.Body.String(), `"state":"proposed"`) {
		t.Errorf("not proposed after a refusal: %s", w.Body)
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{&sites.SiteError{Err: sites.ErrRefused, Message: "Zu wenig Guthaben"}, "„Zu wenig Guthaben“"},
		{errors.New("down"), "nicht geantwortet"},
	} {
		site.bookErr = c.err
		if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent {
			t.Fatalf("task: %d %s", w.Code, w.Body)
		}
		if mine := toSeb(a.queue.take()); len(mine) != 1 || !strings.Contains(mine[0].Body, c.want) {
			t.Errorf("%v: seb told %+v", c.err, mine)
		}
	}
	site.bookErr = nil

	// A game Seb is not in, in a group he is in: the app books it too (Seb,
	// 2026-12-03), and Anna, who proposed it, sees so before.
	other := propose(anna, 2)
	if w := a.do(a.as(anna, "GET", other, "")); !strings.Contains(w.Body.String(), `"autoBook":true`) {
		t.Errorf("anna not shown the app books: %s", w.Body)
	}
	// Seb switches it off: no task, and nobody is shown it.
	if w := a.send(anna, "PUT", "/api/v1/booking/auto", `{"on":false}`); w.Code != 403 {
		t.Errorf("anna switches: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "PUT", "/api/v1/booking/auto", `{"on":false}`); w.Code != 200 || w.Body.String() != `{"on":false}`+"\n" {
		t.Errorf("seb switches off: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "PUT", "/api/v1/booking/auto", `{`); w.Code != 400 {
		t.Errorf("a broken switch: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(anna, "GET", "/api/v1/booking/auto", "")); w.Code != 403 {
		t.Errorf("anna reads the switch: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(seb, "GET", "/api/v1/booking/auto", "")); w.Body.String() != `{"on":false}`+"\n" {
		t.Errorf("switch: %s", w.Body)
	}
	if w := a.do(a.as(anna, "GET", other, "")); strings.Contains(w.Body.String(), "autoBook") {
		t.Errorf("shown while off: %s", w.Body)
	}
	join(other, markus, lisa)
	a.queue.take()
	join(other, eva)
	if jobs := a.tasks.take(); len(jobs) != 0 {
		t.Errorf("a task while off: %q", jobs)
	}
	// On again: Eva steps out and back in, and the app books.
	if w := a.send(seb, "PUT", "/api/v1/booking/auto", `{"on":true}`); w.Code != 200 {
		t.Errorf("seb switches on: %d %s", w.Code, w.Body)
	}
	if w := a.send(eva, "PUT", other+"/players/me", `{"answer":"out"}`); w.Code != 200 {
		t.Fatalf("eva out: %d %s", w.Code, w.Body)
	}
	a.queue.take()
	join(other, eva)
	jobs = a.tasks.take()
	if len(jobs) != 1 {
		t.Fatalf("no task for a game without seb: %q", jobs)
	}
	if full := a.queue.take(); len(full) != 1 || full[0].To[0] != anna || !strings.Contains(full[0].Body, "Die App bucht jetzt selbst") {
		t.Errorf("anna not told the app books: %+v", full)
	}
	// Refused: Anna hears it too, since Seb does not play.
	site.bookErr = &sites.SiteError{Err: sites.ErrRefused, Message: "Zu wenig Guthaben"}
	if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent {
		t.Fatalf("task: %d %s", w.Code, w.Body)
	}
	if told := a.queue.take(); len(told) != 1 || len(told[0].To) != 2 || told[0].To[1] != anna {
		t.Errorf("anna not told it failed: %+v", told)
	}
	site.bookErr = nil
	if w := task(apiAccount, jobs[0]); w.Code != http.StatusNoContent || len(site.booked) != 2 {
		t.Fatalf("task: %d, booked %q", w.Code, site.booked)
	}
	if w := a.do(a.as(anna, "GET", other, "")); !strings.Contains(w.Body.String(), fmt.Sprintf(`"bookedBy":{"email":%q`, seb)) {
		t.Errorf("not booked by seb: %s", w.Body)
	}
	// Padel Ten mails Seb the code: he enters it, though he does not play;
	// Markus, who plays, may not.
	if w := a.send(markus, "PATCH", other, `{"code":"4711"}`); w.Code != 403 {
		t.Errorf("markus enters the code: %d %s", w.Code, w.Body)
	}
	if w := a.send(seb, "PATCH", other, `{"code":"4711"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"4711"`) {
		t.Errorf("seb enters the code: %d %s", w.Code, w.Body)
	}

	// Less than 24 hours before: no task, Seb hears to book himself.
	soon := propose(anna, 3)
	join(soon, seb, markus)
	d, _ := time.ParseInLocation(time.DateOnly, days[3], sites.Vienna)
	start := d.Add(10 * time.Hour)
	a.now = func() time.Time { return start.Add(-23 * time.Hour) }
	a.h = a.router(a.pool)
	a.queue.take()
	join(soon, lisa)
	if jobs := a.tasks.take(); len(jobs) != 0 {
		t.Errorf("a task within 24 hours: %q", jobs)
	}
	told = a.queue.take()
	if mine := toSeb(told); len(mine) != 1 || !strings.HasPrefix(mine[0].Title, "Nicht automatisch gebucht: ") {
		t.Errorf("seb not told it is too late: %+v", told)
	}
	a.now = nil
	a.h = a.router(a.pool)

	// The queue refusing: Seb hears to book himself.
	queued := propose(seb, 4)
	join(queued, anna, markus)
	a.tasks.err = errors.New("queue down")
	a.queue.take()
	join(queued, lisa)
	var failed bool
	for _, m := range toSeb(a.queue.take()) {
		failed = failed || strings.Contains(m.Body, "nicht starten")
	}
	if !failed {
		t.Error("seb not told the queue failed")
	}
}
