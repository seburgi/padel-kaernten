package sites

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestPreviewCancelETennis(t *testing.T) {
	f := &fakeETennis{t: t, login: `{"success":1}`, extra: `<script src="/js/res.js"></script>
<script>
var a = 1;
$.post("/ajax/reservation/init", {id: $(this).data("id")});
$(".storno").on("click", function() { $.post("/ajax/reservation/delete", {id: rid}); });
</script>
<a href="/meine-reservierungen">Meine Reservierungen</a><a href="/impressum">Impressum</a><a href="#!">x</a>
<div class="calendar" data-prid="7" data-aid="">`,
		init: `{"success":1,"modal":"reservation-show","html":` + quote(`<div id="reservation-show"><p>Seb Burgstaller</p>
<a class="sendPin ajax-modal" data-confirmText="E-Mail an seb@example.at senden?" data-id="17020572" data-path="reservation/sendPin">PIN</a>
<a href="#!" id="reservation-delete" data-promptanswer="" data-promptText="Du kannst eine Anmerkung hinzufügen" class="ajax-modal red btn right" data-id="17020572" data-path="reservation/delete" data-name="Seb Burgstaller">Stornieren</a>
<script>$("#x").on("click", function(){ $.post("/ajax/reservation/refund", {}); });
var y = 2;</script></div>`) + `}`}
	c := &Client{HTTP: &http.Client{Transport: f}}
	l := Login{Username: "seb", Password: "x"}
	p, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 20*60, 60, l)
	clues := strings.Join(p.Clues, "\n")
	if err != nil || !p.Found || !p.Cancellable {
		t.Fatalf("20:00: %+v %v", p, err)
	}
	for _, want := range []string{
		"court 15428, 30 minutes a cell",
		`cell tag: div class="slot price41152 res ug2 " data-id="17020572" data-begin="`,
		`script: $(".storno").on("click", function() { $.post("/ajax/reservation/delete", {id: rid}); });`,
		`init: var a = 1;`,
		`src: /js/res.js`,
		`link: /meine-reservierungen`,
		`show: success=true modal="reservation-show" error="" msg=""`,
		`show button: a href="#!" id="reservation-delete" data-promptanswer="" data-promptText="Du kannst eine Anmerkung hinzufügen" class="ajax-modal red btn right" data-id="17020572" data-path="reservation/delete" data-name="(15)"`,
		`data-confirmText="E-Mail an (mail) senden?"`,
		`show script: $("#x").on("click", function(){ $.post("/ajax/reservation/refund", {}); });`,
		`show tag: div id="reservation-show"`,
	} {
		if !strings.Contains(clues, want) {
			t.Errorf("no %s in\n%s", want, clues)
		}
	}
	if p.ID != "17020572" || strings.Contains(clues, "Seb") || strings.Contains(clues, "seb@") || strings.Contains(clues, "var y") || f.gone != nil {
		t.Errorf("id %q, or words in\n%s", p.ID, clues)
	}
	if strings.Contains(clues, "impressum") {
		t.Errorf("an unrelated link:\n%s", clues)
	}
	var asked []string
	for _, s := range f.sent {
		if strings.Contains(s, "/ajax/reservation/") {
			asked = append(asked, s)
		}
	}
	if len(asked) != 1 || asked[0] != "POST /ajax/reservation/init a=&begin=1796410800&c=15428&edit=0&id=17020572&prid=7&slots=1" {
		t.Errorf("the preview asked %q", asked)
	}
	f.init = `<html>`
	if p, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 20*60, 60, l); err != nil || !p.Found ||
		!strings.Contains(strings.Join(p.Clues, "\n"), "show: ") {
		t.Errorf("show not JSON: %+v %v", p, err)
	}
	if p, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 18*60, 60, l); err != nil || p.Found {
		t.Errorf("18:00, free: %+v %v", p, err)
	}
	if p, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 22*60, 60, l); err != nil || p.Found ||
		!strings.Contains(strings.Join(p.Clues, "\n"), "no cell at the start") {
		t.Errorf("22:00, no cell: %+v %v", p, err)
	}
	if _, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 9", "2026-12-04", 20*60, 60, l); !errors.Is(err, ErrSlotGone) {
		t.Errorf("no such court: %v", err)
	}
	if _, err := c.PreviewCancelETennis(context.Background(), "arena-one", "Court 1", "2026-12-04", 20*60, 60, l); !errors.Is(err, ErrNotBookable) {
		t.Errorf("arena one: %v", err)
	}
	f.login = `{"success":0,"message":"Falsch"}`
	if _, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 20*60, 60, l); !errors.Is(err, ErrSignIn) {
		t.Errorf("sign-in: %v", err)
	}
}

func TestCancelETennis(t *testing.T) {
	shown := func(button string) string {
		return `{"success":1,"modal":"reservation-show","html":` + quote(`<div id="reservation-show">`+button+`</div>`) + `}`
	}
	del := `<a href="#!" id="reservation-delete" data-promptanswer="" data-promptText="Anmerkung?" class="ajax-modal" data-id="17020572" data-path="reservation/delete">Stornieren</a>`
	l := Login{Username: "seb", Password: "x"}
	cancel := func(f *fakeETennis, start int) (Cancelled, error) {
		return (&Client{HTTP: &http.Client{Transport: f}}).CancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", start, 60, l)
	}
	f := &fakeETennis{t: t, login: `{"success":1}`, init: shown(del), del: `{"success":1,"toast":"Reservierung <b>storniert</b>","reload":"1"}`}
	got, err := cancel(f, 20*60)
	if err != nil || got.Message != "Reservierung storniert" {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	if want := "id=17020572&path=reservation%2Fdelete&promptanswer=&prompttext=Anmerkung%3F"; f.gone.Encode() != want {
		t.Errorf("sent %s, want %s", f.gone.Encode(), want)
	}
	for _, tc := range []struct {
		name, init, del string
		start           int
		want            error
		words           string
	}{
		{"free", shown(del), "", 18 * 60, ErrNoReservation, ""},
		{"no button", shown(`<a data-path="reservation/sendPin">PIN</a>`), "", 20 * 60, ErrForm, "Padel Ten bietet für diese Reservierung kein Stornieren an."},
		{"not shown", `{"success":0,"error":"nein"}`, "", 20 * 60, ErrForm, ""},
		{"refused", shown(del), `{"success":0,"error":"Zu spät"}`, 20 * 60, ErrRefused, "Zu spät"},
		{"signed out", shown(del), `{"login":1}`, 20 * 60, ErrSignIn, ""},
		{"asks more", shown(del), `{"success":1,"modal":"refund","html":"<div>Wie erstatten?</div>"}`, 20 * 60, ErrRefused, "Padel Ten fragt noch etwas nach (refund). Storniere bitte auf der Seite von Padel Ten."},
		{"not JSON", shown(del), `<html>`, 20 * 60, nil, ""},
	} {
		f := &fakeETennis{t: t, login: `{"success":1}`, init: tc.init, del: tc.del}
		_, err := cancel(f, tc.start)
		if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		var site *SiteError
		if tc.words != "" && (!errors.As(err, &site) || site.Message != tc.words) {
			t.Errorf("%s: words %v", tc.name, err)
		}
		if tc.del == "" && f.gone != nil {
			t.Errorf("%s: sent a cancel", tc.name)
		}
	}
	if _, err := cancel(&fakeETennis{t: t, login: `{"success":0}`}, 20*60); !errors.Is(err, ErrSignIn) {
		t.Errorf("sign-in: %v", err)
	}
}
