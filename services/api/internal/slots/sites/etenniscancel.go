package sites

// Cancelling a booking at Padel Ten from the app (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Cancelling at Padel Ten"). This first
// step finds the reservation in the booking page and logs how the page
// would cancel it; it never cancels.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// CancelPreview is what the booking site shows of a reservation at a
// court and time.
type CancelPreview struct {
	// Found is whether the court is reserved from the start, and ID the
	// reservation's id there.
	Found bool
	ID    string
	// Cancellable is whether the opened reservation has its Stornieren
	// button, which the app would send.
	Cancellable bool
	// Clues are the reserved cells' tags without their words, the page's
	// script lines about cancelling and opening a reservation, its
	// scripts' sources and links about reservations. Never names; for the
	// log.
	Clues []string
}

var (
	ccClue   = regexp.MustCompile(`(?i)storn|cancel|delete|remove|reservation/|ajax/`)
	ccSource = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	ccLink   = regexp.MustCompile(`(?is)<a\b[^>]*\bhref\s*=\s*["']([^"'#][^"']*)["']`)
	ccPage   = regexp.MustCompile(`(?i)reserv|storn|buchung|meine`)
	ccCal    = regexp.MustCompile(`(?is)<div\b[^>]*class="calendar[ "][^>]*>`)
	ccModal  = regexp.MustCompile(`(?i)storn|delete|cancel|refund|rueck|rück|confirm`)
	ccMail   = regexp.MustCompile(`[^\s"'<>@]+@[^\s"'<>@]+\.[a-z]{2,}`)
)

// reservation is a reservation found in the booking page and opened as a
// click on it opens it.
type reservation struct {
	in    signedIn
	found bool
	id    string
	// shown is the opened reservation (the modal reservation-show),
	// empty when it was not found or did not open.
	shown string
	clues []string
}

// ErrNoReservation is a court and time the account has no reservation for.
var ErrNoReservation = errors.New("no reservation there")

// findReservation signs in with l at venue id, finds court from start
// (minutes after midnight on day, Vienna) in the booking page and, when it
// is reserved, opens the reservation with reservation/init as the page's
// initReservation does (edit 0, slots the cells up to the next
// reservation, prid from the calendar). That shows it and changes nothing.
func (c *Client) findReservation(ctx context.Context, id, court, day string, start int, l Login) (reservation, error) {
	in, err := c.signIn(ctx, id, day, l)
	if err != nil {
		return reservation{}, err
	}
	cid, col, unit, err := etennisColumn(in.page, in.date, court)
	if err != nil {
		return reservation{}, err
	}
	begin := time.Date(in.date.Year(), in.date.Month(), in.date.Day(), start/60, start%60, 0, 0, Vienna)
	r := reservation{in: in, clues: []string{fmt.Sprintf("court %d, %d minutes a cell", cid, unit)}}
	at, after := -1, 0
	for _, m := range etCell.FindAllStringSubmatchIndex(col, -1) {
		classes := " " + col[m[2]:m[3]] + " "
		if at >= 0 {
			// The cells after it up to the next reservation, as the page's
			// nextUntil(".slot.res") counts them.
			if strings.Contains(classes, " res ") {
				break
			}
			after++
			continue
		}
		b := etBegin.FindStringSubmatch(col[m[4]:m[5]])
		if b != nil && int64(atoi(b[1])) == begin.Unix() {
			r.found = strings.Contains(classes, " res ")
			r.id = attr(col[m[4]:m[5]], "data-id")
			at = m[0]
		}
	}
	if at < 0 {
		r.clues = append(r.clues, "no cell at the start")
	} else {
		cells := skeleton(col[at:min(len(col), at+4000)])
		for _, line := range cells[:min(len(cells), 60)] {
			r.clues = append(r.clues, "cell "+line)
		}
	}
	if !r.found || r.id == "" {
		return r, nil
	}
	prid := ""
	if m := ccCal.FindString(in.page); m != "" {
		prid = attr(m, "data-prid")
	}
	var shown struct {
		Success flag   `json:"success"`
		HTML    string `json:"html"`
		Modal   string `json:"modal"`
		Error   string `json:"error"`
		Msg     string `json:"msg"`
	}
	err = in.s.post(ctx, in.v.BaseURL+"/ajax/reservation/init", url.Values{
		"c": {strconv.Itoa(cid)}, "a": {""}, "begin": {strconv.FormatInt(begin.Unix(), 10)}, "id": {r.id},
		"slots": {strconv.Itoa(after)}, "edit": {"0"}, "prid": {prid},
	}, &shown)
	switch {
	case err != nil:
		r.clues = append(r.clues, "show: "+err.Error())
	default:
		r.clues = append(r.clues, fmt.Sprintf("show: success=%v modal=%q error=%q msg=%q", bool(shown.Success), shown.Modal,
			text(shown.Error), text(shown.Msg)))
		if shown.Success {
			r.shown = shown.HTML
		}
	}
	return r, nil
}

// deleteButton is the opened reservation's Stornieren button: where it
// posts and what it carries, as jQuery's data() names it; false when there
// is none.
func deleteButton(shown string) (string, url.Values, bool) {
	for _, m := range fmAnyTag.FindAllStringSubmatch(shown, -1) {
		if attr(m[2], "id") != "reservation-delete" {
			continue
		}
		path := attr(m[2], "data-path")
		if path == "" {
			return "", nil, false
		}
		data := url.Values{}
		for _, d := range fmData.FindAllStringSubmatch(m[2], -1) {
			data.Set(camel(d[1]), html.UnescapeString(d[2]))
		}
		// The page asks for a note first (data-promptText) and sends it as
		// promptanswer; the app adds none.
		data.Set("promptanswer", "")
		return path, data, true
	}
	return "", nil, false
}

// PreviewCancelETennis finds the reservation at court from start and opens
// it, as the page does on a click. It sends nothing that cancels.
func (c *Client) PreviewCancelETennis(ctx context.Context, id, court, day string, start, _ int, l Login) (CancelPreview, error) {
	r, err := c.findReservation(ctx, id, court, day, start, l)
	if err != nil {
		return CancelPreview{}, err
	}
	p := CancelPreview{Found: r.found, ID: r.id, Clues: append(r.clues, pageClues(r.in.page)...)}
	p.Clues = append(p.Clues, modalClues(r.shown)...)
	_, _, p.Cancellable = deleteButton(r.shown)
	return p, nil
}

// Cancelled is what the booking site said to a cancel.
type Cancelled struct {
	// Message is its own words, when it had any.
	Message string
}

// CancelETennis cancels the reservation at court from start with l: it
// finds and opens it as PreviewCancelETennis does and sends its Stornieren
// button as the page does (POST /ajax/<data-path> with the button's data,
// no note). An answer that asks for more (another modal) is refused, and
// nothing more is sent.
func (c *Client) CancelETennis(ctx context.Context, id, court, day string, start, _ int, l Login) (Cancelled, error) {
	r, err := c.findReservation(ctx, id, court, day, start, l)
	if err != nil {
		return Cancelled{}, err
	}
	if !r.found || r.id == "" {
		return Cancelled{}, ErrNoReservation
	}
	path, data, ok := deleteButton(r.shown)
	if !ok {
		return Cancelled{}, &SiteError{ErrForm, "Padel Ten bietet für diese Reservierung kein Stornieren an."}
	}
	var out struct {
		Success flag   `json:"success"`
		Toast   string `json:"toast"`
		Msg     string `json:"msg"`
		Message string `json:"message"`
		Error   string `json:"error"`
		Login   flag   `json:"login"`
		HTML    string `json:"html"`
		Modal   string `json:"modal"`
	}
	if err := r.in.s.post(ctx, r.in.v.BaseURL+"/ajax/"+strings.TrimPrefix(path, "/"), data, &out); err != nil {
		return Cancelled{}, err
	}
	words := text(out.Toast + " " + out.Msg + " " + out.Message + " " + out.Error)
	switch {
	case bool(out.Login):
		return Cancelled{}, &SiteError{ErrSignIn, "Die Seite verlangt eine neue Anmeldung."}
	case !bool(out.Success):
		return Cancelled{}, &SiteError{ErrRefused, words}
	case strings.TrimSpace(out.HTML) != "" && out.Toast == "":
		return Cancelled{}, &SiteError{ErrRefused, "Padel Ten fragt noch etwas nach (" + out.Modal + "). Storniere bitte auf der Seite von Padel Ten."}
	}
	return Cancelled{Message: words}, nil
}

// modalClues are what an opened reservation says about cancelling it: its
// buttons as they are (their data-* and confirm texts are the site's own
// words), its script lines about cancelling, and its tags without words.
func modalClues(page string) []string {
	var out []string
	for _, m := range fmAnyTag.FindAllStringSubmatch(page, -1) {
		if !strings.Contains(m[2], "data-path") && !strings.Contains(strings.ToLower(m[2]), "confirmtext") {
			continue
		}
		line := []string{"show button: " + strings.ToLower(m[1])}
		for _, a := range fmAttrs.FindAllStringSubmatch(m[2], -1) {
			value := a[2] + a[3]
			if fmPersonal.MatchString(a[1]) {
				value = fmt.Sprintf("(%d)", len(value))
			}
			line = append(line, fmt.Sprintf("%s=%q", a[1], ccMail.ReplaceAllString(fmSpace.ReplaceAllString(value, " "), "(mail)")))
		}
		out = append(out, strings.Join(line, " "))
	}
	for _, m := range fmScriptBody.FindAllStringSubmatch(page, -1) {
		for _, line := range strings.Split(m[1], "\n") {
			if ccModal.MatchString(line) || strings.Contains(line, "ajax/") {
				if line = strings.TrimSpace(fmSpace.ReplaceAllString(line, " ")); len(out) < 120 {
					out = append(out, "show script: "+ccMail.ReplaceAllString(line[:min(len(line), 300)], "(mail)"))
				}
			}
		}
	}
	for _, line := range skeleton(page) {
		out = append(out, "show "+line)
	}
	return out
}

// pageClues are what the booking page says about cancelling and opening
// a reservation: script lines (at most 80), the 30 lines before each call
// to reservation/init, scripts' sources and links about reservations.
func pageClues(page string) []string {
	var out []string
	add := func(prefix, s string) {
		s = strings.TrimSpace(fmSpace.ReplaceAllString(s, " "))
		if r := []rune(s); len(r) > 300 {
			s = string(r[:300])
		}
		if s != "" && len(out) < 200 {
			out = append(out, prefix+s)
		}
	}
	n := 0
	for _, m := range fmScriptBody.FindAllStringSubmatch(page, -1) {
		lines := strings.Split(m[1], "\n")
		for i, line := range lines {
			if ccClue.MatchString(line) && n < 80 {
				add("script: ", line)
				n++
			}
			if strings.Contains(line, "reservation/init") {
				for _, l := range lines[max(0, i-30):min(len(lines), i+5)] {
					add("init: ", l)
				}
			}
		}
	}
	for _, m := range ccSource.FindAllStringSubmatch(page, -1) {
		add("src: ", m[1])
	}
	for _, m := range ccLink.FindAllStringSubmatch(page, -1) {
		if ccPage.MatchString(m[1]) {
			add("link: ", m[1])
		}
	}
	return out
}
