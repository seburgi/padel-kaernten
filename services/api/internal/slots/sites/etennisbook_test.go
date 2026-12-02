package sites

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeETennis is Padel Ten's booking site: one day, two courts. Court 1 is
// free 18:00–20:00 and booked after, Court 2 booked at 18:30.
type fakeETennis struct {
	t     *testing.T
	login string // the login's answer
	init  string // the form's answer
	sent  []string
}

var bookDay = time.Date(2026, 12, 4, 0, 0, 0, 0, Vienna)

func cell(at time.Time, free bool) string {
	if free {
		return fmt.Sprintf(`<div class="slot av price41152 " data-begin="%d" data-size="1" style="height:30px;"></div>`, at.Unix())
	}
	return fmt.Sprintf(`<div class="slot price41152 res ug2 " data-begin="%d" data-size="1"></div>`, at.Unix())
}

func (f *fakeETennis) page() string {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 4, h, m, 0, 0, Vienna) }
	var b strings.Builder
	b.WriteString(`<div class="time-schedule-left"><div><span>18:00</span></div><div><span>18:30</span></div></div></div>`)
	fmt.Fprintf(&b, `<div class="calendar-head"><div class="day active" data-dt="%d">Fr</div></div>`, bookDay.Unix())
	b.WriteString(`<div class="day-courts"><div class="court " style="width:50%;">Court 1</div><div class="court " style="width:50%;">Court 2</div></div>`)
	b.WriteString(`<div class="day-body"><div class="court " data-cid="15428" style="width:50%;"><div class="pastSlot" style="height:30px;" ></div>`)
	for _, c := range []struct {
		h, m int
		free bool
	}{{18, 0, true}, {18, 30, true}, {19, 0, true}, {19, 30, true}, {20, 0, false}, {20, 30, true}} {
		b.WriteString(cell(at(c.h, c.m), c.free))
	}
	b.WriteString(`</div><div class="court " data-cid="15429" style="width:50%;">`)
	b.WriteString(cell(at(18, 0), true) + cell(at(18, 30), false) + cell(at(19, 0), true))
	b.WriteString(`</div></div>`)
	return b.String()
}

func (f *fakeETennis) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") != UserAgent {
		f.t.Errorf("%s without our User-Agent", req.URL)
	}
	if req.URL.Host != "villach-padel.tennisplatz.info" {
		f.t.Errorf("unexpected host %s", req.URL)
		return answer(404, ""), nil
	}
	_ = req.ParseForm()
	f.sent = append(f.sent, req.Method+" "+req.URL.Path+" "+req.PostForm.Encode())
	switch req.URL.Path {
	case "/reservierung":
		if req.URL.Query().Get("d") != fmt.Sprint(bookDay.Unix()) || req.URL.Query().Get("c") != "5191" {
			f.t.Errorf("page %s", req.URL)
		}
		r := answer(200, f.page())
		r.Header.Set("Set-Cookie", "PHPSESSID=abc; Path=/")
		return r, nil
	case "/ajax/user/login":
		if c, err := req.Cookie("PHPSESSID"); err != nil || c.Value != "abc" {
			f.t.Errorf("login without the session's cookie")
		}
		return answer(200, f.login), nil
	case "/ajax/reservation/init":
		return answer(200, f.init), nil
	}
	f.t.Errorf("unexpected call %s", req.URL)
	return answer(404, ""), nil
}

const bookForm = `<div id="resModal" class="modal"><h2>Reservierung</h2>
<form class="resform" data-parsley-validate>
<input type="hidden" name="court" value="15428"><input type="hidden" name="begin" value="1">
<label>Dauer</label><select name="duration" required><option value="2">1 Stunde</option><option value="3" selected>1,5 Stunden</option></select>
<label>Mitspieler</label><select name="players[]" id="playerSelector" multiple><option>Anna A.</option></select>
<select name="paymentType"><option value="credit">Spielguthaben</option><option value="cash">Bar vor Ort</option></select>
<input type="radio" name="zahlart" id="z1" value="1"><label for="z1">Spielguthaben</label>
<input type="radio" name="zahlart" id="z2" value="2"><label for="z2">PayPal</label>
<input type="radio" name="zahlart" value="3">
<input name="comment"><textarea name="note"></textarea>
<p>Preis: &euro; 51,00</p><p>Ihr Spielguthaben: 120,00 €</p>
<p>Stornierung bis 24 Stunden vorher kostenlos.</p>
<script>var x = "€ 99";</script>
<a class="btn" data-path="reservation/save" data-class="resform">Reservieren</a>
</form></div>`

func TestPreviewETennis(t *testing.T) {
	f := &fakeETennis{t: t, login: `{"success":1,"message":""}`, init: `{"success":"1","html":` + quote(bookForm) + `}`}
	c := &Client{HTTP: &http.Client{Transport: f, Timeout: time.Second}}
	l := Login{Username: "seb@example.at", Password: "geheim"}
	p, err := c.PreviewETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, 90, l)
	if err != nil {
		t.Fatal(err)
	}
	if p.CourtID != 15428 || p.Slots != 3 || p.Action != "reservation/save" {
		t.Errorf("court %d, slots %d, action %q", p.CourtID, p.Slots, p.Action)
	}
	if strings.Join(p.Prices, "|") != "€ 51,00|120,00 €" || p.Credit != "Ihr Spielguthaben: 120,00 €" {
		t.Errorf("prices %q, credit %q", p.Prices, p.Credit)
	}
	if strings.Join(p.Durations, "|") != "1 Stunde|1,5 Stunden" || strings.Join(p.Payments, "|") != "Spielguthaben|Bar vor Ort|Spielguthaben|PayPal|" {
		t.Errorf("durations %q, payments %q", p.Durations, p.Payments)
	}
	kinds := []string{}
	for _, fl := range p.Fields {
		kinds = append(kinds, fmt.Sprintf("%s:%s:%v", fl.Name, fl.Kind, fl.Required))
	}
	if want := "court:hidden:false begin:hidden:false duration:select:true players[]:select:false paymentType:select:false zahlart:radio:false comment:text:false note:textarea:false"; strings.Join(kinds, " ") != want {
		t.Errorf("fields %s", strings.Join(kinds, " "))
	}
	if len(p.Notes) == 0 || !strings.Contains(strings.Join(p.Notes, "|"), "Stornierung bis 24 Stunden") {
		t.Errorf("notes %q", p.Notes)
	}
	sent := strings.Join(f.sent, "\n")
	if !strings.Contains(sent, "POST /ajax/user/login password=geheim&username=seb%40example.at") ||
		!strings.Contains(sent, fmt.Sprintf("begin=%d&c=15428&edit=0&id=&prid=&slots=3", time.Date(2026, 12, 4, 18, 0, 0, 0, Vienna).Unix())) {
		t.Errorf("sent:\n%s", sent)
	}
	if strings.Contains(sent, "save") {
		t.Errorf("the form was sent:\n%s", sent)
	}
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

func TestPreviewETennisRefusals(t *testing.T) {
	l := Login{Username: "seb", Password: "x"}
	for _, tc := range []struct {
		name, venue, court, login, init string
		start, minutes                  int
		want                            error
		words                           string
	}{
		{"not bookable", "arena-one", "Court 1", "", "", 1080, 90, ErrNotBookable, ""},
		{"wrong login", "padel-ten-villach", "Court 1", `{"success":0,"message":"Passwort <b>falsch</b>"}`, "", 1080, 90, ErrSignIn, "Passwort falsch"},
		{"login not JSON", "padel-ten-villach", "Court 1", `<html>`, "", 1080, 90, nil, ""},
		{"too long", "padel-ten-villach", "Court 1", `{"success":true}`, "", 1080, 150, ErrSlotGone, ""},
		{"booked at the start", "padel-ten-villach", "Court 2", `{"success":true}`, "", 1110, 60, ErrSlotGone, ""},
		{"no such court", "padel-ten-villach", "Court 9", `{"success":true}`, "", 1080, 60, ErrSlotGone, ""},
		{"no such time", "padel-ten-villach", "Court 1", `{"success":true}`, "", 1065, 60, ErrSlotGone, ""},
		{"signed out", "padel-ten-villach", "Court 1", `{"success":true}`, `{"login":true}`, 1080, 60, ErrSignIn, ""},
		{"taken meanwhile", "padel-ten-villach", "Court 1", `{"success":true}`, `{"nores":true,"msg":"Schon vergeben"}`, 1080, 60, ErrSlotGone, "Schon vergeben"},
		{"refused", "padel-ten-villach", "Court 1", `{"success":true}`, `{"success":false,"error":"Maximal 2 Buchungen"}`, 1080, 60, ErrRefused, "Maximal 2 Buchungen"},
	} {
		f := &fakeETennis{t: t, login: tc.login, init: tc.init}
		c := &Client{HTTP: &http.Client{Transport: f}}
		_, err := c.PreviewETennis(context.Background(), tc.venue, tc.court, "2026-12-04", tc.start, tc.minutes, l)
		if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		var site *SiteError
		if tc.words != "" && (!errors.As(err, &site) || site.Message != tc.words) {
			t.Errorf("%s: words %v", tc.name, err)
		}
	}
	c := &Client{HTTP: &http.Client{Transport: &fakeETennis{t: t}}}
	if _, err := c.PreviewETennis(context.Background(), "padel-ten-villach", "Court 1", "4.12.", 1080, 60, l); err == nil {
		t.Error("a day that is no date")
	}
	if Bookable("arena-one") || !Bookable("padel-ten-villach") {
		t.Error("Bookable")
	}
}

func TestParseLogin(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"username":" seb@example.at ","password":"x"}`: true,
		`not set yet`:                    false,
		``:                               false,
		`{"username":"seb"}`:             false,
		`{"username":"","password":"x"}`: false,
	} {
		if l, got := ParseLogin(raw); got != ok || ok && l.Username != "seb@example.at" {
			t.Errorf("%q: %v %+v", raw, got, l)
		}
	}
}
