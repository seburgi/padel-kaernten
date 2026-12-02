package sites

// Cancelling a booking at Padel Ten from the app (Seb, 2026-12-02;
// docs/design/booking-sites.md, "Cancelling at Padel Ten"). This first
// step finds the reservation in the booking page and logs how the page
// would cancel it; it never cancels.

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CancelPreview is what the booking site shows of a reservation at a
// court and time.
type CancelPreview struct {
	// Found is whether the court is reserved from the start.
	Found bool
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
	at := -1
	for _, m := range etCell.FindAllStringSubmatchIndex(col, -1) {
		b := etBegin.FindStringSubmatch(col[m[4]:m[5]])
		if b != nil && int64(atoi(b[1])) == begin.Unix() {
			p.Found = strings.Contains(" "+col[m[2]:m[3]]+" ", " res ")
			at = m[0]
			break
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
	return p, nil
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
