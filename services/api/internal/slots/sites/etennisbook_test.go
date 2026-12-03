package sites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeETennis is Padel Ten's booking site: one day, two courts. Court 1 is
// free 18:00–20:00 and booked after, Court 2 booked at 18:30.
type fakeETennis struct {
	t     *testing.T
	login string     // the login's answer
	init  string     // the form's answer
	save  string     // the booking's answer
	check string     // the check's answer, {} when empty
	extra string     // more of the booking page
	del   string     // the cancel's answer
	gone  url.Values // what the cancel sent
	sent  []string
	saved url.Values
	asked url.Values // what the check was asked
}

var bookDay = time.Date(2026, 12, 4, 0, 0, 0, 0, Vienna)

func cell(at time.Time, free bool) string {
	if free {
		return fmt.Sprintf(`<div class="slot av price41152 " data-begin="%d" data-size="1" style="height:30px;"></div>`, at.Unix())
	}
	return fmt.Sprintf(`<div class="slot price41152 res ug2 " data-id="17020572" data-begin="%d" data-size="1"></div>`, at.Unix())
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
	b.WriteString(f.extra)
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
	case "/ajax/reservation/check":
		f.asked = req.PostForm
		if f.check == "" {
			return answer(200, `{}`), nil
		}
		return answer(200, f.check), nil
	case "/ajax/reservation/delete":
		f.gone = req.PostForm
		return answer(200, f.del), nil
	case "/ajax/reservation/save":
		f.saved = req.PostForm
		return answer(200, f.save), nil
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

// padelTenForm is shaped like Padel Ten's booking form (2026-12-02): the
// end as a select of times, payment as radios, hidden icons, the button.
func padelTenForm() string {
	var opts strings.Builder
	for _, m := range []int{60, 90, 120} {
		at := time.Date(2026, 12, 4, 18, 0, 0, 0, Vienna).Add(time.Duration(m) * time.Minute)
		fmt.Fprintf(&opts, `<option value="%d"%s>%s Uhr</option>`, at.Unix(), map[bool]string{true: " selected", false: ""}[m == 60], at.Format("15:04"))
	}
	return `<div class="modal"><form class="reservation-form" data-parsley-validate>
<input type='hidden' id='players' name='players' value='647449'><input type='hidden' name='starttime' value='1796403600'>
<input type=hidden name=suser value=647449>
<select name="endtime">` + opts.String() + `</select>
<input type="hidden" name="promotioncode" value="">
<input type="radio" name="payment" id="pay-credit" value="credit"><label for="pay-credit">über Wertguthaben Seb B. (derzeit &euro; 150,00)</label>
<input type="radio" name="payment" id="pay-cash" value="cash" checked><label for="pay-cash">bar vor Ort</label>
<input type="checkbox" name="agb" value="1" checked><input type="checkbox" name="newsletter" value="1">
<input type="hidden" name="timeIcon" value="t"><input type="text" name="off" disabled value="x">
<textarea name="comment">Hallo &amp; danke</textarea>
<a class="btn" data-path="reservation/save" data-class="reservation-form" data-court-id="15428" data-begin="1796403600">Reservieren</a>
<a data-path="help/open">?</a>
</form><script>var btn = ".btn";
$(btn).data('splitFactor', 3);
var submitData = {endtime: $("#endtime").val()};
$.post("/ajax/reservation/check", submitData, function() {});
var other = 1;</script></div>`
}

// padelTenCheck is shaped like the answer to reservation/check: the ends
// again and the payment section, with how the price is split.
func padelTenCheck() string {
	return checkAnswer(`<input type="radio" name="payment" id="c-credit" value="credit_euro"><label for="c-credit">über Wertguthaben Seb B. (derzeit &euro; 150,00)</label>
<input type="radio" name="payment" id="c-bar" value="bar" checked><label for="c-bar">bar</label>`)
}

// checkAnswer is padelTenCheck with payments as the payment choices.
func checkAnswer(payments string) string {
	end := time.Date(2026, 12, 4, 19, 30, 0, 0, Vienna).Unix()
	units := fmt.Sprintf(`<option value="%d">19:00 Uhr</option><option value="%d" selected>19:30 Uhr</option>`, end-1800, end)
	pay := `<div class="payment">` + payments + `
<input type="radio" name="splitpriceoption" id="splitpriceoption1" value="1"><input type="radio" name="splitpriceoption" id="splitpriceoption2" value="2" checked>
<select name="split"><option value="2">2</option><option value="4" selected>4</option></select>
<input type="text" name="voucher" disabled value="v"></div>`
	b, _ := json.Marshal(map[string]any{"success": 1, "selectedPaymentOption": "credit_euro", "submit": true,
		"units": map[string]any{"count": 2, "content": units}, "paymentOptions": map[string]any{"content": pay}})
	return string(b)
}

func TestBookETennis(t *testing.T) {
	f := &fakeETennis{t: t, login: `{"success":1}`, init: `{"success":true,"html":` + quote(padelTenForm()) + `}`,
		save: `{"success":1,"msg":"Reservierung <b>gespeichert</b>"}`, check: padelTenCheck()}
	c := &Client{HTTP: &http.Client{Transport: f}}
	l := Login{Username: "seb", Password: "x"}
	p, err := c.PreviewETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, 90, l)
	if err != nil || p.Ends != "19:30 Uhr" || !strings.Contains(p.Pays, "Wertguthaben") ||
		!strings.Contains(strings.Join(p.Clues, "\n"), `button: class="btn" data-path="reservation/save"`) ||
		!strings.Contains(strings.Join(p.Clues, "\n"), "script: $(btn).data('splitFactor', 3);") ||
		!strings.Contains(strings.Join(p.Clues, "\n"), `end: value=`) {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if f.saved != nil {
		t.Fatal("the preview sent the form")
	}
	b, err := c.BookETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, 90, l)
	if err != nil || b.Message != "Reservierung gespeichert" {
		t.Fatalf("book: %+v %v", b, err)
	}
	if b.Credit == nil || *b.Credit != 15000 {
		t.Errorf("credit %v", b.Credit)
	}
	end := time.Date(2026, 12, 4, 19, 30, 0, 0, Vienna).Unix()
	if f.asked.Get("payment") != "credit" || f.asked.Get("endtime") != fmt.Sprint(end) || f.asked.Get("path") != "" ||
		f.asked.Get("starttime") != fmt.Sprint(time.Date(2026, 12, 4, 18, 0, 0, 0, Vienna).Unix()) || f.asked.Get("court") != "15428" || f.asked.Get("players") != "647449" {
		t.Errorf("check asked %s", f.asked.Encode())
	}
	if clues := strings.Join(p.Clues, "\n"); !strings.Contains(clues, "check keys: paymentOptions,selectedPaymentOption,submit,success,units") ||
		!strings.Contains(clues, `check paymentOptions.content field: name="splitpriceoption" radio id="splitpriceoption2" value="2" checked=true`) ||
		!strings.Contains(clues, `check paymentOptions.content select "split": 2 options, selected "4"`) ||
		!strings.Contains(clues, `check units.count: 2`) || !strings.Contains(clues, `check selectedPaymentOption: "credit_euro"`) ||
		!strings.Contains(clues, `submit: var submitData = {endtime: $("#endtime").val()};`) || !strings.Contains(clues, `field: name="payment" radio id="c-credit" value="credit_euro" checked=false`) {
		t.Errorf("clues %s", clues)
	}
	want := url.Values{"endtime": {fmt.Sprint(end)}, "promotioncode": {""}, "payment": {"credit_euro"}, "agb": {"1"},
		"splitpriceoption": {"2"}, "split": {"4"}, "players": {"647449"}, "suser": {"647449"}, "starttime": {"1796403600"},
		"timeIcon": {"t"}, "comment": {"Hallo & danke"}, "path": {"reservation/save"}, "class": {"reservation-form"},
		"courtId": {"15428"}, "begin": {"1796403600"}}
	if f.saved.Encode() != want.Encode() {
		t.Errorf("sent\n%s\nwant\n%s", f.saved.Encode(), want.Encode())
	}

	for _, tc := range []struct {
		name, form, save string
		minutes          int
		want             error
		words            string
	}{
		{"no such end", padelTenForm(), "", 150, ErrSlotGone, ""},
		{"no end at all", strings.Replace(padelTenForm(), `name="endtime"`, `name="x"`, 1), "", 90, ErrForm, ""},
		{"end not offered", strings.NewReplacer("19:30 Uhr", "später", fmt.Sprintf(`value="%d"`, end), `value="0"`).Replace(padelTenForm()), "", 90, ErrForm, "Im Formular gibt es kein Ende um 19:30."},
		{"no credit", strings.Replace(padelTenForm(), "Wertguthaben", "Karte", 1), "", 90, ErrForm, ""},
		{"no button", strings.ReplaceAll(padelTenForm(), "data-path", "data-x"), "", 90, ErrForm, "Das Formular hat keinen Knopf zum Buchen."},
		{"refused", padelTenForm(), `{"success":0,"error":"Zu wenig Guthaben"}`, 90, ErrRefused, "Zu wenig Guthaben"},
		{"taken", padelTenForm(), `{"nores":1,"msg":"Schon weg"}`, 90, ErrSlotGone, "Schon weg"},
		{"signed out", padelTenForm(), `{"login":true}`, 90, ErrSignIn, ""},
		{"not JSON", padelTenForm(), `<html>`, 90, nil, ""},
		{"check not JSON", padelTenForm(), "check:<html>", 90, nil, ""},
		{"check not ready", padelTenForm(), `check:{"success":1,"submit":0,"submitStatus":"Spieler fehlen"}`, 90, ErrForm, "Padel Ten meldet das Formular noch nicht als fertig. Spieler fehlen"},
		{"check refused", padelTenForm(), `check:{"success":0,"error":"Startzeit fehlerhaft"}`, 90, ErrRefused, "Startzeit fehlerhaft"},
		{"check without credit", padelTenForm(), "check:" + strings.ReplaceAll(padelTenCheck(), "Wertguthaben", "Karte"), 90, ErrForm, "Padel Ten bietet keine Zahlung mit Guthaben an."},
		{"check without the end", padelTenForm(), "check:" + strings.NewReplacer("19:30 Uhr", "später", fmt.Sprint(end), "0").Replace(padelTenCheck()), 90, ErrForm, ""},
	} {
		f := &fakeETennis{t: t, login: `{"success":1}`, init: `{"success":1,"html":` + quote(tc.form) + `}`, save: tc.save}
		if c, ok := strings.CutPrefix(tc.save, "check:"); ok {
			f.save, f.check = `{"success":1}`, c
		}
		c := &Client{HTTP: &http.Client{Transport: f}}
		_, err := c.BookETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, tc.minutes, l)
		if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		var site *SiteError
		if tc.words != "" && (!errors.As(err, &site) || site.Message != tc.words) {
			t.Errorf("%s: words %v", tc.name, err)
		}
	}
	// A payment select in the check's answer pays by Spielguthaben.
	f = &fakeETennis{t: t, login: `{"success":1}`, init: `{"success":1,"html":` + quote(padelTenForm()) + `}`, save: `{"success":1}`,
		check: checkAnswer(`<select name="payment"><option value="bar" selected>bar</option><option value="credit_sel">Wertguthaben</option></select>`)}
	if _, err := (&Client{HTTP: &http.Client{Transport: f}}).BookETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, 90, l); err != nil || f.saved.Get("payment") != "credit_sel" {
		t.Errorf("payment select: %v %s", err, f.saved.Encode())
	}
	if _, err := c.BookETennis(context.Background(), "arena-one", "Court 1", "2026-12-04", 1080, 60, l); !errors.Is(err, ErrNotBookable) {
		t.Errorf("arena one: %v", err)
	}
}

func TestPaymentSelect(t *testing.T) {
	form := `<form><select name="dauer"><option>19:00</option><option value="x">19:30</option></select>
<select name="zahlart"><option value="b">Bar</option><option value="g">Spielguthaben</option></select>
<select name="size" disabled><option>1</option></select><select name="other"><option value="o1">a</option></select>
<button data-path="reservation/book">Buchen</button></form>`
	f, err := fill(form, time.Date(2026, 12, 4, 19, 30, 0, 0, Vienna))
	if err != nil || f.values.Get("dauer") != "x" || f.values.Get("zahlart") != "g" || f.values.Get("other") != "o1" || f.action != "reservation/book" {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := fill(strings.Replace(form, "Spielguthaben", "Karte", 1), time.Date(2026, 12, 4, 19, 30, 0, 0, Vienna)); !errors.Is(err, ErrForm) {
		t.Errorf("no credit: %v", err)
	}
	if camel("court-id") != "courtId" || camel("x--y") != "xY" {
		t.Error(camel("court-id"), camel("x--y"))
	}
}

func TestShapeOf(t *testing.T) {
	raw := `{"players":{"content":"<input id=\"players\" name=\"players\" value=\"12|Anna Huber;\"><select name=\"anzplayers\"><option value=\"3\" selected>3</option></select>"},
"playerSubmit":"Anna Huber","submitStatus":"Bitte Spieler wählen","list":[1,2],"n":4,"split":"1;2"}`
	var obj map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &obj)
	var got []string
	for _, k := range []string{"players", "playerSubmit", "submitStatus", "list", "n", "split"} {
		got = append(got, shapeOf("check "+k, obj[k], 0)...)
	}
	got = append(got, shapeOf("check x", json.RawMessage(`{`), 0)...)
	all := strings.Join(got, "\n")
	if strings.Contains(all, "Anna") {
		t.Errorf("a name in the log:\n%s", all)
	}
	for _, want := range []string{
		`check players: {content}`,
		`check players.content field: name="players" text id="players" value="(14 characters)"`,
		`check players.content select "anzplayers": 1 options, selected "3"`,
		`check playerSubmit: text (10 characters)`,
		`check submitStatus: "Bitte Spieler wählen"`,
		`check list: list of 2`, `check n: 4`, `check split: "1;2"`, `check x: (not JSON)`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in\n%s", want, all)
		}
	}
}

func TestSkeleton(t *testing.T) {
	got := strings.Join(skeleton(padelTenForm()+`<div id="x" data-player="Anna Huber" class="Anna Huber's & co" style="display:none"><svg></svg></div>`), "\n")
	if strings.Contains(got, "Anna") || strings.Contains(got, "Seb") || strings.Contains(got, "svg") {
		t.Errorf("words in the skeleton:\n%s", got)
	}
	for _, want := range []string{
		`tag: input type="radio" name="payment" id="pay-credit" value="credit"`,
		`tag: input type="radio" name="payment" id="pay-cash" value="cash" checked`,
		`tag: form class="reservation-form" data-parsley-validate=""`,
		`tag: div id="x" data-player="(10)" class="(17)" style="display:none"`,
		`tag: label for="pay-credit"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
}

// The Spielguthaben is read as Padel Ten writes amounts (Seb, 2026-12-03).
func TestCents(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"über Wertguthaben Seb B. (derzeit € 150,00)", 15000, true},
		{"über Wertguthaben (derzeit &euro; 1.234,5)", 123450, true},
		{"Preis 33 € , Guthaben 84,20 €", 8420, true},
		{"€ -12,00", -1200, true},
		{"€ 7", 700, true},
		{"über Wertguthaben", 0, false},
		{"", 0, false},
	} {
		got, ok := Cents(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Cents(%q) = %d %v, want %d %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
