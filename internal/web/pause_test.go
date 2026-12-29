package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Every program and problem here is invented.

func pausedBannerOf(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `<section class="paused-banner"`)
	if i < 0 {
		t.Fatal("the page has no paused banner")
	}
	return page[i : i+strings.Index(page[i:], "</section>")]
}

func pauseProg(t *testing.T, b *board.Board, ps ...board.PauseProblem) {
	t.Helper()
	if err := b.SetPause("prog", ps); err != nil {
		t.Fatal(err)
	}
}

func pauseOf(t *testing.T, b *board.Board) board.ProgramPause {
	t.Helper()
	ps := must[[]board.ProgramPause](t)(b.Pauses())
	if len(ps) != 1 {
		t.Fatalf("pauses %+v", ps)
	}
	return ps[0]
}

var hostOff = board.PauseProblem{Text: "the build host is off", Fix: "Turn <it> on"}

func TestTheFloorShowsAPausedProgram(t *testing.T) {
	h, b := floorSite(t)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.HasPrefix(pausedBannerOf(t, page), `<section class="paused-banner" hidden>`) {
		t.Fatal("the banner shows with nothing paused")
	}
	pauseProg(t, b, hostOff, board.PauseProblem{Text: "the settings are not valid", Fix: "Correct the file"})
	page = get(h, "/", "bp_good").Body.String()
	banner := pausedBannerOf(t, page)
	for _, want := range []string{"<strong>prog</strong> is paused", "the build host is off", "Turn &lt;it&gt; on",
		"the settings are not valid", "Correct the file", "Try again", "not connected", `value="` + pauseOf(t, b).ID + `"`} {
		if !strings.Contains(banner, want) {
			t.Errorf("the banner lacks %q:\n%s", want, banner)
		}
	}
	if strings.HasPrefix(banner, `<section class="paused-banner" hidden>`) {
		t.Error("the banner is hidden")
	}
	if !strings.Contains(page, `<strong class="n-alarm">1</strong>`) {
		t.Error("the pause is not counted with the alarms")
	}
	pauseProg(t, b)
	if banner := pausedBannerOf(t, get(h, "/", "bp_good").Body.String()); strings.Contains(banner, "prog") {
		t.Errorf("the banner outlived the pause: %s", banner)
	}
}

func TestTryAgainOnTheFloor(t *testing.T) {
	h, b := floorSite(t)
	pauseProg(t, b, hostOff)
	p := pauseOf(t, b)
	press := func() string {
		t.Helper()
		w := post(h, "example.com", "/programs/try-again", "bp_good", url.Values{"program": {"prog"}, "pause": {p.ID}})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
			t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == flashName {
				msg, _ := url.QueryUnescape(c.Value)
				return msg
			}
		}
		return ""
	}
	if msg := press(); msg != "" || !pauseOf(t, b).TryAsked {
		t.Fatalf("the press was not taken: %q", msg)
	}
	banner := pausedBannerOf(t, get(h, "/", "bp_good").Body.String())
	if strings.Contains(banner, "Try again") || !strings.Contains(banner, "when it connects") {
		t.Errorf("after a press while it is away: %s", banner)
	}
	if msg := press(); !strings.Contains(msg, "already checking") {
		t.Errorf("a second press says %q", msg)
	}
	pauseProg(t, b, hostOff)
	if banner := pausedBannerOf(t, get(h, "/", "bp_good").Body.String()); !strings.Contains(banner, "Try again") || !strings.Contains(banner, "still paused") {
		t.Errorf("after the check: %s", banner)
	}
	pauseProg(t, b)
	if msg := press(); !strings.Contains(msg, "carried on") {
		t.Errorf("a press after the pause says %q", msg)
	}
}

func TestTheFeedCarriesThePausesWhole(t *testing.T) {
	_, b := floorSite(t)
	hub := live.New()
	b.OnPause(hub.PublishPause)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Minute)
	t.Cleanup(programs.Close)
	srv := httptest.NewServer(New(known, b, nil, hub, nil, nil, nil, programs))
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Close)
	pauseProg(t, b, hostOff)

	next := func(lines <-chan string) (ps []struct {
		board.ProgramPause
		Connected bool `json:"connected"`
	}) {
		t.Helper()
		for deadline := time.After(3 * time.Second); ; {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("the stream ended")
				}
				if l != "event: pauses" {
					continue
				}
				d, _ := strings.CutPrefix(<-lines, "data: ")
				if err := json.Unmarshal([]byte(d), &ps); err != nil {
					t.Fatalf("%q: %v", d, err)
				}
				return ps
			case <-deadline:
				t.Fatal("no pauses arrived")
			}
		}
	}
	lines := watch(t, srv, "/events", "bp_good")
	if ps := next(lines); len(ps) != 1 || ps[0].Problems[0] != hostOff || ps[0].Connected {
		t.Fatalf("the opening carries %+v", ps)
	}
	done := programs.Connect("demo", "prog")
	hub.PublishPause("prog")
	if ps := next(lines); len(ps) != 1 || !ps[0].Connected {
		t.Fatalf("after connecting: %+v", ps)
	}
	done()
	pauseProg(t, b)
	if ps := next(lines); len(ps) != 0 {
		t.Fatalf("after the pause: %+v", ps)
	}
}
