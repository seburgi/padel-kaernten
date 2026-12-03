package sites

// Booking at an eTennis venue with Seb's own account (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Booking at Padel Ten"). eTennis has no
// API for it; the venue allows it all the same. The booking page's own
// calls are made, as its scripts make them: sign in, open the booking
// form for the court and time, read what it would book. This first step
// stops there and never sends the form, so nothing is booked yet.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Login is an account at a venue's booking site.
type Login struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// ParseLogin reads ETENNIS_LOGIN, JSON with username and password. Empty,
// the platform's stand-in "not set yet" or anything unreadable is no
// login, and booking stays off.
func ParseLogin(raw string) (Login, bool) {
	var l Login
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &l); err != nil {
		return Login{}, false
	}
	l.Username = strings.TrimSpace(l.Username)
	return l, l.Username != "" && l.Password != ""
}

// Booking errors.
var (
	ErrNotBookable = errors.New("the venue takes no bookings from the app")
	ErrSignIn      = errors.New("the booking site did not take the login")
	ErrSlotGone    = errors.New("the court is no longer free for the whole game")
	ErrRefused     = errors.New("the booking site refused")
	ErrForm        = errors.New("the booking form has no such end or no payment by Spielguthaben")
)

// SiteError is the booking site's own words when it refuses.
type SiteError struct {
	Err     error
	Message string
}

func (e *SiteError) Error() string { return fmt.Sprintf("%v: %s", e.Err, e.Message) }
func (e *SiteError) Unwrap() error { return e.Err }

// Bookable says whether the app may book venue id itself: an eTennis
// venue with "booking": true in venues.json.
func Bookable(id string) bool {
	_, ok := bookable(id)
	return ok
}

func bookable(id string) (config, bool) {
	list, err := venues()
	if err != nil {
		return config{}, false
	}
	for _, v := range list {
		if v.ID == id && v.Booking && v.Platform == "etennis" {
			return v, true
		}
	}
	return config{}, false
}

// Preview is what the booking site's form would book.
type Preview struct {
	// CourtID is the site's id of the court, Slots how many free slots
	// follow the start (what the page sends).
	CourtID int
	Slots   int
	// Prices are the amounts the form shows, as it writes them ("€ 51,00").
	Prices []string
	// Credit is the form's line about the Spielguthaben, when it has one.
	Credit string
	// Payments are the choices of how to pay, Durations those of how long.
	Payments  []string
	Durations []string
	// Fields are the form's fields; Action is where it would be sent.
	Fields []Field
	Action string
	// Notes are the form's other short lines (rules, hints), at most ten.
	Notes []string
	// Clues are what the form's own scripts and button say about how it is
	// sent: script lines that name split, end or payment, the button's
	// data and the end options' attributes. Never names; for the log.
	Clues []string
	// Ends is the end the booking would pick, as the form names it, and
	// Pays the payment by Spielguthaben; empty when the form has none,
	// and the app would not book.
	Ends, Pays string
}

// Field is one field of the booking form.
type Field struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
}

// PreviewETennis signs in with l at venue id and opens the booking form for
// court from start (minutes after midnight on day, Vienna) for minutes. It
// sends nothing that books.
func (c *Client) PreviewETennis(ctx context.Context, id, court, day string, start, minutes int, l Login) (Preview, error) {
	o, err := c.open(ctx, id, court, day, start, minutes, l)
	if err != nil {
		return Preview{}, err
	}
	p := readForm(o.html)
	p.CourtID, p.Slots = o.cid, o.slots
	p.Clues = append(clues(o.html), skeleton(o.html)...)
	if f, err := fill(o.html, o.end); err == nil {
		p.Ends, p.Pays = f.ends, f.pays
		said, err := o.check(ctx, &f)
		p.Clues = append(p.Clues, said...)
		if err != nil {
			p.Clues = append(p.Clues, "check: "+err.Error())
			p.Ends, p.Pays = "", ""
		} else {
			p.Ends, p.Pays = f.ends, f.pays
		}
	}
	return p, nil
}

// Booked is what the booking site said to a booking.
type Booked struct {
	// Message is its own words, when it had any.
	Message string
	// Credit is the account's Spielguthaben in cents as the form showed it
	// before this booking ("über Wertguthaben … (derzeit € 150,00)"), nil
	// when the form named no amount (Seb, 2026-12-03: read it with each
	// booking).
	Credit *int
}

// BookETennis books court at venue id from start for minutes with l, paid
// from the account's Spielguthaben: it opens the form as PreviewETennis
// does, picks the end and the payment by Spielguthaben (never anything
// else) and sends it as the page's button does.
func (c *Client) BookETennis(ctx context.Context, id, court, day string, start, minutes int, l Login) (Booked, error) {
	o, err := c.open(ctx, id, court, day, start, minutes, l)
	if err != nil {
		return Booked{}, err
	}
	f, err := fill(o.html, o.end)
	if err != nil {
		return Booked{}, err
	}
	var out struct {
		Success flag            `json:"success"`
		Msg     string          `json:"msg"`
		Message string          `json:"message"`
		Error   string          `json:"error"`
		Login   flag            `json:"login"`
		Nores   flag            `json:"nores"`
		Modal   json.RawMessage `json:"modal"`
	}
	if _, err := o.check(ctx, &f); err != nil {
		return Booked{}, err
	}
	if err := o.s.post(ctx, o.base+"/ajax/"+strings.TrimPrefix(f.action, "/"), f.sent(), &out); err != nil {
		return Booked{}, err
	}
	words := text(out.Msg + " " + out.Message + " " + out.Error)
	switch {
	case bool(out.Login):
		return Booked{}, &SiteError{ErrSignIn, "Die Seite verlangt eine neue Anmeldung."}
	case bool(out.Nores):
		return Booked{}, &SiteError{ErrSlotGone, words}
	case !bool(out.Success):
		return Booked{}, &SiteError{ErrRefused, words}
	}
	b := Booked{Message: words}
	if c, ok := Cents(f.pays); ok {
		b.Credit = &c
	}
	return b, nil
}

// Cents is the last amount in euros in s ("derzeit € 1.234,50", "150,00 €")
// in cents, false when s names none.
func Cents(s string) (int, bool) {
	m := fmCents.FindAllStringSubmatch(html.UnescapeString(s), -1)
	if len(m) == 0 {
		return 0, false
	}
	last := m[len(m)-1]
	sign, whole, frac := last[1]+last[4], last[2]+last[5], last[3]+last[6]
	e, err := strconv.Atoi(strings.ReplaceAll(whole, ".", ""))
	if err != nil {
		return 0, false
	}
	c := 0
	if frac != "" {
		c, _ = strconv.Atoi((frac + "0")[:2])
	}
	if sign == "-" {
		return -(e*100 + c), true
	}
	return e*100 + c, true
}

// fmCents is an amount in euros with the sign before or after: sign, whole
// euros (dots group thousands) and cents, twice.
var fmCents = regexp.MustCompile(`€\s*(-?)(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d{1,2}))?|(-?)(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d{1,2}))?\s*€`)

// opened is a signed-in session with the booking form open.
type opened struct {
	s          *Client
	base       string
	html       string
	cid, slots int
	begin, end time.Time
}

// signedIn is a session signed in at a venue, with its page for a day.
type signedIn struct {
	s    *Client
	v    config
	date time.Time
	page string
}

// signIn signs in with l at venue id and reads the booking page for day.
func (c *Client) signIn(ctx context.Context, id, day string, l Login) (signedIn, error) {
	v, ok := bookable(id)
	if !ok {
		return signedIn{}, ErrNotBookable
	}
	date, err := time.ParseInLocation(time.DateOnly, day, Vienna)
	if err != nil {
		return signedIn{}, err
	}
	jar, _ := cookiejar.New(nil)
	s := &Client{HTTP: &http.Client{Timeout: c.HTTP.Timeout, Transport: c.HTTP.Transport, Jar: jar}, Now: c.Now}
	page := fmt.Sprintf("%s/reservierung?c=%d&d=%d", v.BaseURL, v.CategoryID, date.Unix())
	if _, err := s.read(ctx, http.MethodGet, page, nil); err != nil { // the session's cookie
		return signedIn{}, err
	}
	var in struct {
		Success flag   `json:"success"`
		Message string `json:"message"`
	}
	if err := s.post(ctx, v.BaseURL+"/ajax/user/login", url.Values{"username": {l.Username}, "password": {l.Password}}, &in); err != nil {
		return signedIn{}, err
	}
	if !in.Success {
		return signedIn{}, &SiteError{ErrSignIn, text(in.Message)}
	}
	body, err := s.read(ctx, http.MethodGet, page, nil)
	if err != nil {
		return signedIn{}, err
	}
	return signedIn{s: s, v: v, date: date, page: body}, nil
}

func (c *Client) open(ctx context.Context, id, court, day string, start, minutes int, l Login) (opened, error) {
	in, err := c.signIn(ctx, id, day, l)
	if err != nil {
		return opened{}, err
	}
	s, v, date, body := in.s, in.v, in.date, in.page
	begin := time.Date(date.Year(), date.Month(), date.Day(), start/60, start%60, 0, 0, Vienna)
	cid, slots, err := etennisSlot(body, date, court, begin, minutes)
	if err != nil {
		return opened{}, err
	}
	var form struct {
		Success flag   `json:"success"`
		HTML    string `json:"html"`
		Login   flag   `json:"login"`
		Nores   flag   `json:"nores"`
		Msg     string `json:"msg"`
		Error   string `json:"error"`
	}
	if err := s.post(ctx, v.BaseURL+"/ajax/reservation/init", url.Values{
		"c": {strconv.Itoa(cid)}, "a": {""}, "begin": {strconv.FormatInt(begin.Unix(), 10)}, "id": {""},
		"slots": {strconv.Itoa(slots)}, "edit": {"0"}, "prid": {""},
	}, &form); err != nil {
		return opened{}, err
	}
	switch {
	case bool(form.Login):
		return opened{}, &SiteError{ErrSignIn, "Die Seite verlangt eine neue Anmeldung."}
	case bool(form.Nores):
		return opened{}, &SiteError{ErrSlotGone, text(form.Msg)}
	case !bool(form.Success):
		return opened{}, &SiteError{ErrRefused, text(form.Error + " " + form.Msg)}
	}
	end := begin.Add(time.Duration(minutes) * time.Minute)
	return opened{s: s, base: v.BaseURL, html: form.HTML, cid: cid, slots: slots, begin: begin, end: end}, nil
}

func (c *Client) read(ctx context.Context, method, target string, form url.Values) (string, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return "", err
	}
	header := http.Header{}
	if form != nil {
		header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		header.Set("X-Requested-With", "XMLHttpRequest")
	}
	resp, err := c.do(req, header)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return string(raw), err
}

// flag is a yes or no as eTennis writes it: true, 1 or "1" (its login
// answers 1, not true).
type flag bool

func (f *flag) UnmarshalJSON(b []byte) error {
	switch strings.Trim(strings.TrimSpace(string(b)), `"`) {
	case "true", "1":
		*f = true
	default:
		*f = false
	}
	return nil
}

func (c *Client) post(ctx context.Context, target string, form url.Values, into any) error {
	raw, err := c.read(ctx, http.MethodPost, target, form)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(raw), into); err != nil {
		return fmt.Errorf("%s: not JSON: %w", target, err)
	}
	return nil
}

var (
	etCourt = regexp.MustCompile(`<div class="court[^"]*" data-cid="(\d+)"`)
	etCell  = regexp.MustCompile(`<div\s+class="(slot[^"]*|pastSlot[^"]*)"([^>]*)>`)
	etBegin = regexp.MustCompile(`data-begin="(\d+)"`)
	etSize  = regexp.MustCompile(`data-size="(\d+)"`)
)

// etennisSlot finds court on day in the booking page and checks that it is
// free from begin for minutes: the court's id and how many slots follow the
// start up to the next booking, as the page's script counts them.
func etennisSlot(page string, day time.Time, court string, begin time.Time, minutes int) (int, int, error) {
	cid, col, unit, err := etennisColumn(page, day, court)
	if err != nil {
		return 0, 0, err
	}
	return freeFrom(col, cid, begin, minutes, unit)
}

// etennisColumn is court's column on day in the booking page: its id, its
// cells and the minutes a cell stands for.
func etennisColumn(page string, day time.Time, court string) (int, string, int, error) {
	unit := 30
	scope := page
	if m := etLabels.FindStringSubmatch(page); m != nil {
		scope = m[1]
	}
	if t := etTimes.FindAllStringSubmatch(scope, 2); len(t) == 2 {
		if d := atoi(t[1][1])*60 + atoi(t[1][2]) - atoi(t[0][1])*60 - atoi(t[0][2]); d > 0 {
			unit = d
		}
	}
	var days []time.Time
	for _, m := range etDays.FindAllStringSubmatch(page, -1) {
		days = append(days, time.Unix(int64(atoi(m[1])), 0).In(Vienna))
	}
	parts := strings.Split(page, `class="day-body"`)
	for i, d := range days {
		if i+1 >= len(parts) || !sameDay(d, day) {
			continue
		}
		head := parts[i]
		if k := strings.LastIndex(head, "day-courts"); k >= 0 {
			head = head[k+len("day-courts"):]
		}
		names := etNames.FindAllStringSubmatch(head, -1)
		ids := etCourt.FindAllStringSubmatch(parts[i+1], -1)
		columns := etColumns.Split(parts[i+1], -1)[1:]
		for ci, col := range columns {
			name := fmt.Sprintf("Platz %d", ci+1)
			if ci < len(names) {
				name = strings.TrimSpace(html.UnescapeString(names[ci][1]))
			}
			if name != court || ci >= len(ids) {
				continue
			}
			return atoi(ids[ci][1]), col, unit, nil
		}
		return 0, "", 0, ErrSlotGone
	}
	return 0, "", 0, ErrSlotGone
}

// freeFrom reads one court's column: the free cell at begin, then the cells
// after it until the next booking.
func freeFrom(col string, cid int, begin time.Time, minutes, unit int) (int, int, error) {
	at := begin.Unix()
	found, following, free := false, 0, 0
	for _, m := range etCell.FindAllStringSubmatch(col, -1) {
		classes := " " + m[1] + " "
		b := etBegin.FindStringSubmatch(m[2])
		if !found {
			if strings.Contains(classes, " av ") && b != nil && int64(atoi(b[1])) == at {
				found = true
				free = cellMinutes(m[2], unit)
			}
			continue
		}
		if strings.Contains(classes, " res ") {
			break
		}
		following++
		if strings.Contains(classes, " av ") && b != nil && int64(atoi(b[1])) == at+int64(free*60) {
			free += cellMinutes(m[2], unit)
		}
	}
	if !found || free < minutes {
		return 0, 0, ErrSlotGone
	}
	return cid, following, nil
}

func cellMinutes(attrs string, unit int) int {
	if s := etSize.FindStringSubmatch(attrs); s != nil && atoi(s[1]) > 0 {
		return atoi(s[1]) * unit
	}
	return unit
}

var (
	fmTag    = regexp.MustCompile(`(?is)<(input|select|textarea)\b([^>]*)>`)
	fmSelect = regexp.MustCompile(`(?is)<select\b([^>]*)>(.*?)</select>`)
	fmOption = regexp.MustCompile(`(?is)<option\b[^>]*>(.*?)</option>`)
	// fmAttr is an attribute in double, single or no quotes: Padel Ten's
	// hidden fields (players, court, starttime) use single quotes.
	fmAttr     = regexp.MustCompile(`(?is)([a-z_:][-a-z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	fmRequired = regexp.MustCompile(`(?i)\brequired\b`)
	fmAction   = regexp.MustCompile(`(?is)data-path="([^"]*)"`)
	fmEuro     = regexp.MustCompile(`(?:€|&euro;)\s*-?\d+(?:[.,]\d{1,2})?|-?\d+(?:[.,]\d{1,2})?\s*(?:€|&euro;)`)
	fmTags     = regexp.MustCompile(`(?s)<[^>]*>`)
	fmScript   = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)>`)
	fmChoices  = regexp.MustCompile(`(?is)<select\b.*?</select>|<label\b.*?</label>|<h2\b.*?</h2>`)
	fmSpace    = regexp.MustCompile(`\s+`)
	fmPayment  = regexp.MustCompile(`(?i)zahl|pay|bezahl|guthaben|credit`)
	fmDuration = regexp.MustCompile(`(?i)dauer|duration|length|end|bis\b|slots`)
)

// readForm reads the booking form the site sent: its fields, prices, the
// line about the Spielguthaben and where it would be sent.
func readForm(page string) Preview {
	var p Preview
	selects := map[string][]string{}
	for _, m := range fmSelect.FindAllStringSubmatch(page, -1) {
		name := attr(m[1], "name")
		for _, o := range fmOption.FindAllStringSubmatch(m[2], -1) {
			selects[name] = append(selects[name], text(o[1]))
		}
	}
	seen := map[string]bool{}
	for _, m := range fmTag.FindAllStringSubmatch(page, -1) {
		name := attr(m[2], "name")
		kind := strings.ToLower(m[1])
		if kind == "input" {
			kind = strings.ToLower(attr(m[2], "type"))
			if kind == "" {
				kind = "text"
			}
		}
		if kind == "radio" && fmPayment.MatchString(name) {
			p.Payments = append(p.Payments, label(page, attr(m[2], "id")))
		}
		if name == "" || seen[name+kind] {
			continue
		}
		seen[name+kind] = true
		f := Field{Name: name, Kind: kind, Required: fmRequired.MatchString(m[2])}
		if kind == "select" {
			f.Options = selects[name]
			switch {
			case fmPayment.MatchString(name):
				p.Payments = f.Options
			case fmDuration.MatchString(name):
				p.Durations = f.Options
			}
		}
		p.Fields = append(p.Fields, f)
	}
	if m := fmAction.FindAllStringSubmatch(page, -1); len(m) > 0 {
		p.Action = m[len(m)-1][1]
	}
	// The text around the fields; choices and their labels are read above.
	plain := fmChoices.ReplaceAllString(fmScript.ReplaceAllString(page, " "), " ")
	for _, line := range strings.Split(fmTags.ReplaceAllString(strings.NewReplacer("<br", "\n<br", "</", "\n</").Replace(plain), " "), "\n") {
		line = text(line)
		switch {
		case line == "":
		case strings.Contains(strings.ToLower(line), "guthaben") && fmEuro.MatchString(line):
			if p.Credit == "" {
				p.Credit = line
			}
		case len(p.Notes) < 10 && len(line) > 3 && len(line) < 200:
			p.Notes = append(p.Notes, line)
		}
	}
	for _, m := range fmEuro.FindAllString(plain, -1) {
		p.Prices = append(p.Prices, text(m))
	}
	return p
}

func attr(attrs, name string) string {
	for _, m := range fmAttr.FindAllStringSubmatch(attrs, -1) {
		if strings.EqualFold(m[1], name) {
			return html.UnescapeString(m[2] + m[3] + m[4])
		}
	}
	return ""
}

func label(page, id string) string {
	if id == "" {
		return ""
	}
	re := regexp.MustCompile(`(?is)<label[^>]*for="` + regexp.QuoteMeta(id) + `"[^>]*>(.*?)</label>`)
	if m := re.FindStringSubmatch(page); m != nil {
		return text(m[1])
	}
	return id
}

// text is s as plain, short text: no tags, entities read, spaces joined.
func text(s string) string {
	s = html.UnescapeString(fmTags.ReplaceAllString(s, " "))
	s = strings.TrimSpace(fmSpace.ReplaceAllString(s, " "))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}

// filled is the booking form as the page's button would send it.
type filled struct {
	action string
	// values are the form's fields, data what the button carries.
	values, data url.Values
	ends, pays   string
}

// sent is what the button sends: the fields and its data.
func (f filled) sent() url.Values {
	out := url.Values{}
	for k, v := range f.values {
		out[k] = append([]string(nil), v...)
	}
	for k, v := range f.data {
		out[k] = append([]string(nil), v...)
	}
	return out
}

var (
	fmButton  = regexp.MustCompile(`(?is)<(?:a|button|div|span|input)\b([^>]*\bdata-path="[^"]*"[^>]*)>`)
	fmData    = regexp.MustCompile(`(?is)\bdata-([a-z0-9-]+)\s*=\s*"([^"]*)"`)
	fmForm    = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	fmOptAttr = regexp.MustCompile(`(?is)<option\b([^>]*)>(.*?)</option>`)
	fmArea    = regexp.MustCompile(`(?is)<textarea\b([^>]*)>(.*?)</textarea>`)
	fmChecked = regexp.MustCompile(`(?i)\bchecked\b`)
	fmOff     = regexp.MustCompile(`(?i)\bdisabled\b`)
	fmPicked  = regexp.MustCompile(`(?i)\bselected\b`)
	fmCredit  = regexp.MustCompile(`(?i)guthaben`)
	fmSave    = regexp.MustCompile(`(?i)reserv|save|book`)
)

// fill reads the booking form and fills it as Seb would: the end at end,
// payment by Spielguthaben. It refuses a form without either.
func fill(page string, end time.Time) (filled, error) {
	buttons := fmButton.FindAllStringSubmatch(page, -1)
	if len(buttons) == 0 {
		return filled{}, &SiteError{ErrForm, "Das Formular hat keinen Knopf zum Buchen."}
	}
	button := buttons[len(buttons)-1][1]
	for _, b := range buttons {
		if fmSave.MatchString(attr(b[1], "data-path")) {
			button = b[1]
		}
	}
	f := filled{action: attr(button, "data-path"), values: url.Values{}, data: url.Values{}}
	scope := page
	forms := fmForm.FindAllStringSubmatch(page, -1)
	if cls := attr(button, "data-class"); cls != "" {
		for _, m := range forms {
			if strings.Contains(" "+attr(m[1], "class")+" ", " "+cls+" ") {
				scope = m[2]
			}
		}
	} else if len(forms) > 0 {
		scope = forms[0][2]
	}
	hhmm := end.Format("15:04")
	endSet, paySet := false, false
	// Selects: the one for the end picks it, a payment select the credit;
	// any other keeps what is selected (or its first option).
	for _, m := range fmSelect.FindAllStringSubmatch(scope, -1) {
		name := attr(m[1], "name")
		if name == "" || fmOff.MatchString(m[1]) {
			continue
		}
		type option struct{ value, label string }
		var opts []option
		chosen := -1
		for i, o := range fmOptAttr.FindAllStringSubmatch(m[2], -1) {
			label := text(o[2])
			value := label
			if strings.Contains(strings.ToLower(o[1]), "value=") {
				value = attr(o[1], "value")
			}
			opts = append(opts, option{value, label})
			if chosen < 0 && fmPicked.MatchString(o[1]) {
				chosen = i
			}
		}
		if len(opts) == 0 {
			continue
		}
		if chosen < 0 {
			chosen = 0
		}
		switch {
		case fmDuration.MatchString(name):
			chosen = -1
			for i, o := range opts {
				if o.value == strconv.FormatInt(end.Unix(), 10) || strings.Contains(o.label, hhmm) || strings.Contains(o.value, hhmm) {
					chosen = i
					f.ends = o.label
					endSet = true
					break
				}
			}
			if chosen < 0 {
				return filled{}, &SiteError{ErrForm, "Im Formular gibt es kein Ende um " + hhmm + "."}
			}
		case fmPayment.MatchString(name):
			chosen = -1
			for i, o := range opts {
				if fmCredit.MatchString(o.label) {
					chosen = i
					f.pays = o.label
					paySet = true
					break
				}
			}
			if chosen < 0 {
				return filled{}, &SiteError{ErrForm, "Im Formular gibt es keine Zahlung mit Guthaben."}
			}
		}
		f.values.Add(name, opts[chosen].value)
	}
	f.inputs(scope)
	paySet = paySet || f.pays != ""
	if !endSet || !paySet {
		return filled{}, &SiteError{ErrForm, "Das Formular hat kein passendes Ende oder keine Zahlung mit Guthaben."}
	}
	// What the button carries, as jQuery's data() names it.
	for _, d := range fmData.FindAllStringSubmatch(button, -1) {
		f.data.Set(camel(d[1]), html.UnescapeString(d[2]))
	}
	return f, nil
}

// inputs adds scope's inputs and textareas to f as the page serializes
// them: radios and checkboxes only when checked, except that the payment's
// radio is the one by Spielguthaben (setting f.pays), unless f pays already.
func (f *filled) inputs(scope string) {
	for _, m := range fmTag.FindAllStringSubmatch(scope, -1) {
		if !strings.EqualFold(m[1], "input") {
			continue
		}
		name, kind := attr(m[2], "name"), strings.ToLower(attr(m[2], "type"))
		if name == "" || fmOff.MatchString(m[2]) || kind == "submit" || kind == "button" || kind == "file" || kind == "image" {
			continue
		}
		value := attr(m[2], "value")
		switch {
		case kind == "radio" && fmPayment.MatchString(name):
			if l := label(scope, attr(m[2], "id")); fmCredit.MatchString(l) && f.pays == "" {
				f.values.Set(name, value)
				f.pays = l
			}
		case kind == "radio" || kind == "checkbox":
			if fmChecked.MatchString(m[2]) {
				if value == "" {
					value = "on"
				}
				f.values.Add(name, value)
			}
		default:
			f.values.Add(name, value)
		}
	}
	for _, m := range fmArea.FindAllStringSubmatch(scope, -1) {
		if name := attr(m[1], "name"); name != "" && !fmOff.MatchString(m[1]) {
			f.values.Add(name, html.UnescapeString(m[2]))
		}
	}
}

// camel is a data attribute's name as jQuery's data() gives it.
func camel(s string) string {
	parts := strings.Split(strings.ToLower(s), "-")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

var (
	fmScriptBody = regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`)
	fmClue       = regexp.MustCompile(`(?i)split|endtime|payment|data\(|reservation/`)
	fmEndSelect  = regexp.MustCompile(`(?is)<select\b[^>]*name="endtime"[^>]*>(.*?)</select>`)
)

// clues are the lines of the form's scripts that say how it is sent, the
// button's attributes and the end options' attributes, each at most 300
// characters and 60 in all.
func clues(page string) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(fmSpace.ReplaceAllString(s, " "))
		if r := []rune(s); len(r) > 300 {
			s = string(r[:300])
		}
		if s != "" && len(out) < 60 {
			out = append(out, s)
		}
	}
	var around []string
	for _, m := range fmScriptBody.FindAllStringSubmatch(page, -1) {
		lines := strings.Split(m[1], "\n")
		for i, line := range lines {
			if fmClue.MatchString(line) {
				add("script: " + line)
			}
			if strings.Contains(line, "reservation/check") {
				// How the page builds what it asks: the lines before.
				for _, l := range lines[max(0, i-40):min(len(lines), i+3)] {
					if l = strings.TrimSpace(fmSpace.ReplaceAllString(l, " ")); l != "" && len(around) < 45 {
						if r := []rune(l); len(r) > 300 {
							l = string(r[:300])
						}
						around = append(around, "submit: "+l)
					}
				}
			}
		}
	}
	for _, b := range fmButton.FindAllStringSubmatch(page, -1) {
		add("button: " + b[1])
	}
	if m := fmEndSelect.FindStringSubmatch(page); m != nil {
		for _, o := range fmOptAttr.FindAllStringSubmatch(m[1], -1) {
			add("end: " + o[1] + " | " + text(o[2]))
		}
	}
	for _, m := range regexp.MustCompile(`(?is)<[a-z]+\b[^>]*split[^>]*>`).FindAllString(page, -1) {
		add("split: " + m)
	}
	return append(out, around...)
}

var (
	// fmPlain is a value that cannot carry a name: digits and separators.
	fmPlain = regexp.MustCompile(`^[0-9.,;:|_ +-]{0,40}$`)
	// fmToken in a field fmChoice names is the site's own word, such as
	// credit_euro for the payment.
	fmToken  = regexp.MustCompile(`^[a-z0-9_]{1,30}$`)
	fmChoice = regexp.MustCompile(`(?i)payment|split|option`)
	// fmSays are the answer's keys whose words are the site's own, never
	// a person's.
	fmSays = regexp.MustCompile(`(?i)^(submit|submitstatus|success|error|msg|message|selectedpaymentoption|selectedpayment|startpayment|duration|price|count|promotioncode)$`)
)

// shapeOf is what a part of the check's answer looks like, for the log:
// scalars as they are where they cannot name anyone, objects by their
// keys (one level deep), HTML by its fields. Never a name.
func shapeOf(at string, raw json.RawMessage, depth int) []string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return []string{at + ": (not JSON)"}
	}
	key := at[strings.LastIndexAny(at, " .")+1:]
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := []string{at + ": {" + strings.Join(keys, ",") + "}"}
		if depth == 0 {
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(raw, &obj)
			for _, k := range keys {
				out = append(out, shapeOf(at+"."+k, obj[k], 1)...)
			}
		}
		return out
	case []any:
		return []string{fmt.Sprintf("%s: list of %d", at, len(x))}
	case string:
		if strings.Contains(x, "<") {
			return append([]string{fmt.Sprintf("%s: HTML (%d characters)", at, len(x))}, fieldShapes(at, x)...)
		}
		if fmPlain.MatchString(x) || fmSays.MatchString(key) {
			r := []rune(text(x))
			return []string{fmt.Sprintf("%s: %q", at, string(r[:min(len(r), 200)]))}
		}
		return []string{fmt.Sprintf("%s: text (%d characters)", at, len(x))}
	default:
		return []string{fmt.Sprintf("%s: %v", at, x)}
	}
}

// fieldShapes are the form fields in page: name, kind, id, and the value
// only where it cannot carry a name.
func fieldShapes(at, page string) []string {
	var out []string
	for _, m := range fmTag.FindAllStringSubmatch(page, -1) {
		kind := strings.ToLower(m[1])
		if kind == "input" {
			kind = cmp.Or(strings.ToLower(attr(m[2], "type")), "text")
		}
		value := attr(m[2], "value")
		if shown := fmPlain.MatchString(value) || fmToken.MatchString(value) && fmChoice.MatchString(attr(m[2], "name")); !shown {
			value = fmt.Sprintf("(%d characters)", len(value))
		}
		out = append(out, fmt.Sprintf("%s field: name=%q %s id=%q value=%q checked=%v disabled=%v", at, attr(m[2], "name"), kind,
			attr(m[2], "id"), value, fmChecked.MatchString(m[2]), fmOff.MatchString(m[2])))
	}
	for _, m := range fmSelect.FindAllStringSubmatch(page, -1) {
		opts := fmOptAttr.FindAllStringSubmatch(m[2], -1)
		picked := ""
		for _, o := range opts {
			if fmPicked.MatchString(o[1]) {
				if picked = attr(o[1], "value"); !fmPlain.MatchString(picked) {
					picked = "(text)"
				}
			}
		}
		out = append(out, fmt.Sprintf("%s select %q: %d options, selected %q", at, attr(m[1], "name"), len(opts), picked))
	}
	return out
}

var (
	fmAnyTag = regexp.MustCompile(`(?s)<([a-zA-Z][a-zA-Z0-9]*)\b([^>]*)>`)
	fmAttrs  = regexp.MustCompile(`([a-zA-Z_:][-a-zA-Z0-9_:.]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'))?`)
	fmWord   = regexp.MustCompile(`^[\w\s\-\[\]#.:/]{0,80}$`)
	// fmPersonal names attributes that may hold a person's name or login.
	fmPersonal = regexp.MustCompile(`(?i)name|user|title|player|club|tooltip|mail|img|image`)
	fmSkip     = regexp.MustCompile(`(?i)^(svg|path|i|br|span|b|strong|p|h\d|img|use|g|circle)$`)
)

// skeleton is the booking form's tags without their words, for the log:
// each tag with its id, class, name, type, for, the data-* attributes and
// its value, those only where they cannot carry a name, at most 400.
func skeleton(page string) []string {
	var out []string
	for _, m := range fmAnyTag.FindAllStringSubmatch(page, -1) {
		if fmSkip.MatchString(m[1]) || len(out) >= 400 {
			continue
		}
		line := []string{"tag: " + strings.ToLower(m[1])}
		for _, a := range fmAttrs.FindAllStringSubmatch(m[2], -1) {
			name, value := strings.ToLower(a[1]), a[2]+a[3]
			switch {
			case name == "checked" || name == "selected" || name == "disabled" || name == "required" || name == "multiple":
				line = append(line, name)
			case name == "value" || strings.HasPrefix(name, "data-"):
				if shown := fmPlain.MatchString(value) || fmToken.MatchString(value) && !fmPersonal.MatchString(name); !shown {
					value = fmt.Sprintf("(%d)", len(value))
				}
				line = append(line, fmt.Sprintf("%s=%q", name, value))
			case name == "id" || name == "class" || name == "name" || name == "type" || name == "for":
				if !fmWord.MatchString(value) {
					value = fmt.Sprintf("(%d)", len(value))
				}
				line = append(line, fmt.Sprintf("%s=%q", name, value))
			case name == "style" && strings.Contains(value, "display"):
				line = append(line, fmt.Sprintf("style=%q", fmSpace.ReplaceAllString(value, " ")))
			}
		}
		out = append(out, strings.Join(line, " "))
	}
	return out
}

// check asks the site about the filled form, as the page does whenever
// the end changes (POST /ajax/reservation/check, the form's fields). Its
// answer brings the payment section (the payment choices and how the price
// is split) and the ends again; their fields join f, the end and the
// payment by Spielguthaben picked anew. said is what the answer held, for
// the preview's log: keys, the payment choice, its fields' shape.
func (o opened) check(ctx context.Context, f *filled) (said []string, err error) {
	// The form's hidden fields hold the start and the court; should they
	// be missing, Padel Ten says "Startzeit fehlerhaft" (2026-12-02).
	ask := url.Values{}
	for k, v := range f.values {
		ask[k] = v
	}
	if ask.Get("starttime") == "" {
		ask.Set("starttime", strconv.FormatInt(o.begin.Unix(), 10))
	}
	if ask.Get("court") == "" {
		ask.Set("court", strconv.Itoa(o.cid))
	}
	raw, err := o.s.read(ctx, http.MethodPost, o.base+"/ajax/reservation/check", ask)
	if err != nil {
		return nil, err
	}
	var answer map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &answer); err != nil {
		return nil, fmt.Errorf("reservation/check: not JSON: %w", err)
	}
	keys := make([]string, 0, len(answer))
	for k := range answer {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	said = append(said, "check keys: "+strings.Join(keys, ","))
	for _, k := range keys {
		said = append(said, shapeOf("check "+k, answer[k], 0)...)
	}
	if v, ok := answer["success"]; ok {
		var yes flag
		if err := json.Unmarshal(v, &yes); err != nil || !yes {
			var words []string
			for _, k := range []string{"error", "msg", "message"} {
				var w string
				if json.Unmarshal(answer[k], &w) == nil && w != "" {
					words = append(words, w)
				}
			}
			return said, &SiteError{ErrRefused, text(strings.Join(words, " "))}
		}
	}
	if v, ok := answer["submit"]; ok {
		var yes flag
		if err := json.Unmarshal(v, &yes); err != nil || !yes {
			var why string
			_ = json.Unmarshal(answer["submitStatus"], &why)
			return said, &SiteError{ErrForm, text("Padel Ten meldet das Formular noch nicht als fertig. " + why)}
		}
	}
	var nested struct {
		Content string `json:"content"`
		Count   any    `json:"count"`
	}
	section := func(k string) string {
		nested.Content = ""
		if v, ok := answer[k]; ok {
			_ = json.Unmarshal(v, &nested)
		}
		return nested.Content
	}
	if units := section("units"); units != "" {
		page := `<select name="endtime">` + units + `</select>`
		g, err := fill(page+`<input type="radio" name="payment" id="x"><label for="x">Guthaben</label><a data-path="x">`, o.end)
		if err != nil {
			return said, err
		}
		f.values.Set("endtime", g.values.Get("endtime"))
		f.ends = g.ends
	}
	pay := section("paymentOptions")
	if pay == "" {
		return said, nil
	}
	g := filled{values: url.Values{}, data: url.Values{}}
	g.inputs(pay)
	for _, m := range fmSelect.FindAllStringSubmatch(pay, -1) {
		name := attr(m[1], "name")
		opts := fmOptAttr.FindAllStringSubmatch(m[2], -1)
		if name == "" || fmOff.MatchString(m[1]) || len(opts) == 0 {
			continue
		}
		o := opts[0]
		for _, c := range opts {
			if fmPicked.MatchString(c[1]) {
				o = c
				break
			}
		}
		if fmPayment.MatchString(name) {
			// A payment select pays by Spielguthaben, or not at all.
			o = nil
			for _, c := range opts {
				if fmCredit.MatchString(c[2]) {
					o, g.pays = c, text(c[2])
					break
				}
			}
			if o == nil {
				continue
			}
		}
		value := text(o[2])
		if strings.Contains(strings.ToLower(o[1]), "value=") {
			value = attr(o[1], "value")
		}
		g.values.Set(name, value)
	}
	for k, v := range g.values {
		f.values[k] = v
	}
	offers := false
	for _, m := range fmTag.FindAllStringSubmatch(pay, -1) {
		offers = offers || fmPayment.MatchString(attr(m[2], "name"))
	}
	if g.pays != "" {
		f.pays = g.pays
	}
	if offers && g.pays == "" || f.pays == "" {
		return said, &SiteError{ErrForm, "Padel Ten bietet keine Zahlung mit Guthaben an."}
	}
	return said, nil
}
