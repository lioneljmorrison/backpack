package web

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Five finished stories whose summaries say their build took 0 seconds are no
// history: the next story's build raises no alarm as it starts.
func TestZeroTimesInTheLogRaiseNoAlarmOnTheFloor(t *testing.T) {
	h, b := alarmSite(t, time.Hour) // only the overrun alarm could rise here
	for range 5 {
		id := heldStoryIn(t, b, "demo", "Finished")
		if err := b.PostWorkLines("demo", "prog", id, []byte(stageLineJSON(1)+"\n")); err != nil {
			t.Fatal(err)
		}
		for _, c := range []board.StatusChange{{To: board.InReview, PRURL: "https://example.invalid/pr/1"}, {To: board.Merged}} {
			if _, err := b.SetStatus("demo", "prog", id, c); err != nil {
				t.Fatal(err)
			}
		}
	}
	times, err := b.CompletedStageTimes("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 5 {
		t.Fatalf("the log holds %d summaries with stage times, want 5: %v", len(times), times)
	}
	for _, m := range times {
		if d, ok := m["build"]; !ok || d != 0 {
			t.Fatalf("a build stage of one line reads %v, %t; want 0", d, ok)
		}
	}

	id := heldStoryIn(t, b, "demo", "Running")
	if err := b.PostWorkLines("demo", "prog", id, []byte(stageLineJSON(1)+"\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // the history is read off the line's callback
	page := get(h, "/", "bp_good").Body.String()
	if strings.Contains(page, `class="desk-alarm"`) || !strings.Contains(page, `<strong class="n-alarm">0</strong>`) {
		t.Fatalf("a build that has just started alarms; desk %s", deskOf(t, page, "a1"))
	}
}
