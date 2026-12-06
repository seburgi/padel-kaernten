package transport

import (
	"slices"
	"testing"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
)

// Wann passt es? shows only the venues the caller drives to (Seb,
// 2026-12-06); one who chose none sees every venue.
func TestDrivesTo(t *testing.T) {
	venues := []games.Venue{{ID: "villach"}, {ID: "moosburg"}, {ID: "poertschach"}}
	ps := []games.Person{
		{Email: "seb@example.at", Venues: []string{"poertschach", "villach"}},
		{Email: "anna@example.at"},
	}
	ids := func(vs []games.Venue) []string {
		out := []string{}
		for _, v := range vs {
			out = append(out, v.ID)
		}
		return out
	}
	if got := ids(drivesTo(venues, ps, "seb@example.at")); !slices.Equal(got, []string{"villach", "poertschach"}) {
		t.Errorf("seb: %v", got)
	}
	if got := ids(drivesTo(venues, ps, "anna@example.at")); len(got) != 3 {
		t.Errorf("anna, none chosen: %v", got)
	}
	if got := ids(drivesTo(venues, ps, "eva@example.at")); len(got) != 3 {
		t.Errorf("not in the list: %v", got)
	}
	if len(venues) != 3 || venues[1].ID != "moosburg" {
		t.Errorf("the snapshot's venues changed: %v", ids(venues))
	}
}
