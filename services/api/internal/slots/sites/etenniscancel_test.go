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
<a href="/meine-reservierungen">Meine Reservierungen</a><a href="/impressum">Impressum</a><a href="#!">x</a>`}
	c := &Client{HTTP: &http.Client{Transport: f}}
	l := Login{Username: "seb", Password: "x"}
	p, err := c.PreviewCancelETennis(context.Background(), "padel-ten-villach", "Court 1", "2026-12-04", 20*60, 60, l)
	clues := strings.Join(p.Clues, "\n")
	if err != nil || !p.Found {
		t.Fatalf("20:00: %+v %v", p, err)
	}
	for _, want := range []string{
		"court 15428, 30 minutes a cell",
		`cell tag: div class="slot price41152 res ug2 " data-begin="`,
		`script: $(".storno").on("click", function() { $.post("/ajax/reservation/delete", {id: rid}); });`,
		`init: var a = 1;`,
		`src: /js/res.js`,
		`link: /meine-reservierungen`,
	} {
		if !strings.Contains(clues, want) {
			t.Errorf("no %s in\n%s", want, clues)
		}
	}
	if strings.Contains(clues, "impressum") {
		t.Errorf("an unrelated link:\n%s", clues)
	}
	for _, s := range f.sent {
		if strings.Contains(s, "reservation/") {
			t.Errorf("the preview sent %s", s)
		}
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
