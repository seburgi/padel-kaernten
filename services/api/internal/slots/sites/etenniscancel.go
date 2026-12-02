package sites

// Cancelling a booking at Padel Ten from the app (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Cancelling at Padel Ten"). This first
// step finds the reservation in the booking page and logs how the page
// would cancel it; it never cancels.

import (
	"context"
	"fmt"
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
)

// PreviewCancelETennis signs in with l at venue id and looks at court from
// start (minutes after midnight on day, Vienna) in the booking page. It
// sends nothing that cancels.
func (c *Client) PreviewCancelETennis(ctx context.Context, id, court, day string, start, minutes int, l Login) (CancelPreview, error) {
	in, err := c.signIn(ctx, id, day, l)
	if err != nil {
		return CancelPreview{}, err
	}
	cid, col, unit, err := etennisColumn(in.page, in.date, court)
	if err != nil {
		return CancelPreview{}, err
	}
	begin := time.Date(in.date.Year(), in.date.Month(), in.date.Day(), start/60, start%60, 0, 0, Vienna)
	p := CancelPreview{Clues: []string{fmt.Sprintf("court %d, %d minutes a cell", cid, unit)}}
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
			p.Found = strings.Contains(classes, " res ")
			p.ID = attr(col[m[4]:m[5]], "data-id")
			at = m[0]
		}
	}
	if at < 0 {
		p.Clues = append(p.Clues, "no cell at the start")
	} else {
		cells := skeleton(col[at:min(len(col), at+4000)])
		for _, line := range cells[:min(len(cells), 60)] {
			p.Clues = append(p.Clues, "cell "+line)
		}
	}
	p.Clues = append(p.Clues, pageClues(in.page)...)
	if p.Found && p.ID != "" {
		// Open the reservation as a click on it does; that shows it and
		// changes nothing.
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
		err := in.s.post(ctx, in.v.BaseURL+"/ajax/reservation/init", url.Values{
			"c": {strconv.Itoa(cid)}, "a": {""}, "begin": {strconv.FormatInt(begin.Unix(), 10)}, "id": {p.ID},
			"slots": {strconv.Itoa(after)}, "edit": {"0"}, "prid": {prid},
		}, &shown)
		if err != nil {
			p.Clues = append(p.Clues, "show: "+err.Error())
		} else {
			p.Clues = append(p.Clues, fmt.Sprintf("show: success=%v modal=%q error=%q msg=%q", bool(shown.Success), shown.Modal,
				text(shown.Error), text(shown.Msg)))
			p.Clues = append(p.Clues, modalClues(shown.HTML)...)
		}
	}
	return p, nil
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
			line = append(line, fmt.Sprintf("%s=%q", a[1], fmSpace.ReplaceAllString(value, " ")))
		}
		out = append(out, strings.Join(line, " "))
	}
	for _, m := range fmScriptBody.FindAllStringSubmatch(page, -1) {
		for _, line := range strings.Split(m[1], "\n") {
			if ccModal.MatchString(line) || strings.Contains(line, "ajax/") {
				if line = strings.TrimSpace(fmSpace.ReplaceAllString(line, " ")); len(out) < 120 {
					out = append(out, "show script: "+line[:min(len(line), 300)])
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
