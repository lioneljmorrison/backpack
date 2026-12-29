package live

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-177: the zero times old summaries hold are no history ---

func TestOverrunLimitIgnoresZeroTimes(t *testing.T) {
	zero := map[string]time.Duration{"build": 0}
	zeros := map[string]time.Duration{"plan": 0, "build": 0, "review": 0}
	ten := map[string]time.Duration{"build": 10 * time.Minute}
	twenty := map[string]time.Duration{"build": 20 * time.Minute}
	mixed := map[string]time.Duration{"build": 0, "tests": 5 * time.Minute}
	for _, c := range []struct {
		name      string
		summaries []map[string]time.Duration
		stage     string
		want      time.Duration
		ok        bool
	}{
		{"more zeros than real times leave the real median", slices.Concat(slices.Repeat([]map[string]time.Duration{zero}, 6),
			[]map[string]time.Duration{ten, ten, ten, twenty, twenty}), "build", 30 * time.Minute, true},
		{"zeros do not pull an even count down", []map[string]time.Duration{zero, zero, zero, ten, ten, ten, twenty, twenty, twenty}, "build", 45 * time.Minute, true},
		{"nothing but zeros is no history", slices.Repeat([]map[string]time.Duration{zeros}, 20), "build", 0, false},
		{"four real summaries and one of zeros are under the floor", []map[string]time.Duration{ten, ten, zeros, ten, ten}, "build", 0, false},
		{"a summary with a real time for another stage counts to the floor", []map[string]time.Duration{ten, ten, ten, ten, mixed}, "build", 30 * time.Minute, true},
		{"a stage with only zeros has no median", slices.Repeat([]map[string]time.Duration{mixed}, 5), "build", 0, false},
		{"the other stage of those summaries has one", slices.Repeat([]map[string]time.Duration{mixed}, 5), "tests", 15 * time.Minute, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := overrunLimit(c.summaries, c.stage)
			if ok != c.ok || got != c.want {
				t.Fatalf("overrunLimit answered %v, %t; want %v, %t", got, ok, c.want, c.ok)
			}
		})
	}
}

// A history of old zeros alone raises nothing, however long the stage runs.
func TestAHistoryOfZeroTimesRaisesNoOverrunAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		zero := map[string]time.Duration{"build": 0}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(zero, zero, zero, zero, zero, zero))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(2 * time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}

// With old zeros beside real times the alarm raises at three times the real
// median: not at once, and not never.
func TestOldZeroTimesDoNotBringTheAlarmForward(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		zero := map[string]time.Duration{"build": 0}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter,
			summaries(ten, ten, ten, ten, ten, zero, zero, zero, zero, zero, zero))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(30*time.Minute - time.Nanosecond)
		wantAlarms(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		wantAlarms(t, n, 1, 0)
	})
}
