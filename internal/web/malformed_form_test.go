package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A form body that cannot be parsed (an invalid escape) is refused whole: the
// readable part of it must not be acted on.
func TestAMalformedFormBodyIsRefusedAndChangesNothing(t *testing.T) {
	for _, c := range []struct{ name, path, back string }{
		{"approve", "/w/demo/approve", "/w/demo"},
		{"approve a phase", "/w/demo/phases/1/approve", "/w/demo/phases/1"},
		{"add stories to a phase", "/w/demo/phases/1/stories", "/w/demo/phases/1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, b := withDemo(t)
			must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
			one := story(t, b, board.NewStory{Title: "One", Proposed: true, Reasoning: "first"})

			r := httptest.NewRequest("POST", "http://"+host+c.path, strings.NewReader("id="+one.ID+"&id=%zz&decision=approve"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			wantRedirect(t, w, c.back)

			g := httptest.NewRequest("GET", c.back, nil)
			g.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
			for _, ck := range w.Result().Cookies() {
				if ck.Name != cookieName && ck.MaxAge >= 0 {
					g.AddCookie(ck)
				}
			}
			page := httptest.NewRecorder()
			h.ServeHTTP(page, g)
			if !strings.Contains(page.Body.String(), "The form could not be read.") {
				t.Error("the refusal is not shown")
			}
			got := must[board.Story](t)(b.Story("demo", one.ID))
			if got.Status != board.Proposed || got.Phase != 0 {
				t.Fatalf("the story changed: %+v", got)
			}
		})
	}
}
