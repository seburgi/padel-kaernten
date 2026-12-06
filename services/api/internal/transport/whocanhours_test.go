package transport_test

import (
	"strings"
	"testing"
)

func TestWhoCanHours(t *testing.T) {
	a := setup(t)
	if w := a.do(a.as(anna, "GET", "/api/v1/me", "")); w.Code != 200 || !strings.Contains(w.Body.String(), `"whoCanHours":{"from":420,"to":1320}`) {
		t.Fatalf("at first 7 to 22: %d %s", w.Code, w.Body)
	}
	if w := a.send(anna, "PUT", "/api/v1/me/who-can-hours", `{"from":1020,"to":1380}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"whoCanHours":{"from":1020,"to":1380}`) {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if w := a.do(a.as(anna, "GET", "/api/v1/me", "")); !strings.Contains(w.Body.String(), `"whoCanHours":{"from":1020,"to":1380}`) {
		t.Errorf("kept: %s", w.Body)
	}
	// Someone else still sees 7 to 22.
	if w := a.do(a.as(seb, "GET", "/api/v1/me", "")); !strings.Contains(w.Body.String(), `"whoCanHours":{"from":420,"to":1320}`) {
		t.Errorf("seb: %s", w.Body)
	}
	for _, bad := range []string{
		`{"from":300,"to":1320}`,  // before 6
		`{"from":420,"to":1470}`,  // after 24
		`{"from":1020,"to":1080}`, // one hour
		`{"from":1015,"to":1320}`, // off the grid
		`{"from":1320,"to":420}`,  // backwards
	} {
		if w := a.send(anna, "PUT", "/api/v1/me/who-can-hours", bad); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid-hours") {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := a.do(a.as(anna, "PUT", "/api/v1/me/who-can-hours", `{"from":420,"to":1320}`)); w.Code != 400 {
		t.Errorf("no key: %d %s", w.Code, w.Body)
	}
}
