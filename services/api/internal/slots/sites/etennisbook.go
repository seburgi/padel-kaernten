package sites

// Booking at an eTennis venue with Seb's own account (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Booking at Padel Ten"). eTennis has no
// API for it; the venue allows it all the same. The booking page's own
// calls are made, as its scripts make them: sign in, open the booking
// form for the court and time, read what it would book. This first step
// stops there and never sends the form, so nothing is booked yet.

import (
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
	v, ok := bookable(id)
	if !ok {
		return Preview{}, ErrNotBookable
	}
	date, err := time.ParseInLocation(time.DateOnly, day, Vienna)
	if err != nil {
		return Preview{}, err
	}
	jar, _ := cookiejar.New(nil)
	s := &Client{HTTP: &http.Client{Timeout: c.HTTP.Timeout, Transport: c.HTTP.Transport, Jar: jar}, Now: c.Now}
	page := fmt.Sprintf("%s/reservierung?c=%d&d=%d", v.BaseURL, v.CategoryID, date.Unix())
	if _, err := s.read(ctx, http.MethodGet, page, nil); err != nil { // the session's cookie
		return Preview{}, err
	}
	var in struct {
		Success flag   `json:"success"`
		Message string `json:"message"`
	}
	if err := s.post(ctx, v.BaseURL+"/ajax/user/login", url.Values{"username": {l.Username}, "password": {l.Password}}, &in); err != nil {
		return Preview{}, err
	}
	if !in.Success {
		return Preview{}, &SiteError{ErrSignIn, text(in.Message)}
	}
	body, err := s.read(ctx, http.MethodGet, page, nil)
	if err != nil {
		return Preview{}, err
	}
	begin := time.Date(date.Year(), date.Month(), date.Day(), start/60, start%60, 0, 0, Vienna)
	cid, slots, err := etennisSlot(body, date, court, begin, minutes)
	if err != nil {
		return Preview{}, err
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
		return Preview{}, err
	}
	switch {
	case bool(form.Login):
		return Preview{}, &SiteError{ErrSignIn, "Die Seite verlangt eine neue Anmeldung."}
	case bool(form.Nores):
		return Preview{}, &SiteError{ErrSlotGone, text(form.Msg)}
	case !bool(form.Success):
		return Preview{}, &SiteError{ErrRefused, text(form.Error + " " + form.Msg)}
	}
	p := readForm(form.HTML)
	p.CourtID, p.Slots = cid, slots
	return p, nil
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
			return freeFrom(col, atoi(ids[ci][1]), begin, minutes, unit)
		}
		return 0, 0, ErrSlotGone
	}
	return 0, 0, ErrSlotGone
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
	fmTag      = regexp.MustCompile(`(?is)<(input|select|textarea)\b([^>]*)>`)
	fmSelect   = regexp.MustCompile(`(?is)<select\b([^>]*)>(.*?)</select>`)
	fmOption   = regexp.MustCompile(`(?is)<option\b[^>]*>(.*?)</option>`)
	fmAttr     = regexp.MustCompile(`(?is)([a-z-]+)\s*=\s*"([^"]*)"`)
	fmRequired = regexp.MustCompile(`(?i)\brequired\b`)
	fmAction   = regexp.MustCompile(`(?is)data-path="([^"]*)"`)
	fmEuro     = regexp.MustCompile(`(?:€|&euro;)\s*-?\d+(?:[.,]\d{1,2})?|-?\d+(?:[.,]\d{1,2})?\s*(?:€|&euro;)`)
	fmTags     = regexp.MustCompile(`(?s)<[^>]*>`)
	fmScript   = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)>`)
	fmChoices  = regexp.MustCompile(`(?is)<select\b.*?</select>|<label\b.*?</label>|<h2\b.*?</h2>`)
	fmSpace    = regexp.MustCompile(`\s+`)
	fmPayment  = regexp.MustCompile(`(?i)zahl|pay|bezahl|guthaben|credit`)
	fmDuration = regexp.MustCompile(`(?i)dauer|duration|length|ende|end\b|bis\b|slots`)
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
	credit := ""
	for _, line := range strings.Split(fmTags.ReplaceAllString(strings.NewReplacer("<br", "\n<br", "</", "\n</").Replace(plain), " "), "\n") {
		line = text(line)
		switch {
		case line == "":
		case strings.Contains(strings.ToLower(line), "guthaben"):
			if p.Credit == "" || credit == "" && fmEuro.MatchString(line) {
				p.Credit = line
			}
			if fmEuro.MatchString(line) {
				credit = line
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
			return html.UnescapeString(m[2])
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
