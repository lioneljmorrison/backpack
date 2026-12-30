package board_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The scorecard is a program's whole list of how each model has done at each
// job (S-190). Everything here is invented.

// score is one valid row; a test changes what it is about.
func score() board.Score {
	return board.Score{
		Job: "find_defects", Source: "service-a", Model: "vendor/model-a:free",
		Usable: 8, Tries: 12, RecentUsable: 7, RecentTries: 10,
		AverageSeconds: 41.5, LastUsed: "2026-12-29T08:00:00.5Z", Group: "ok", InUse: true,
	}
}

func TestValidateScorecardAcceptsEveryShapeTheContractAllows(t *testing.T) {
	never := score()
	never.Model, never.Group = "model-b", ""
	never.Usable, never.Tries, never.RecentUsable, never.RecentTries = 0, 0, 0, 0
	never.AverageSeconds, never.LastUsed = 0, ""
	other := score()
	other.Job = "a job nobody has heard of"
	long := score()
	long.Job, long.Source = strings.Repeat("j", 40), strings.Repeat("s", 40)
	long.Model, long.Group = strings.Repeat("m", 200), "unproven"
	bad := score()
	bad.Source, bad.Group = "service-b", "unreliable"
	if err := board.ValidateScorecard([]board.Score{score(), never, other, long, bad}); err != nil {
		t.Fatal(err)
	}
	if err := board.ValidateScorecard(nil); err != nil {
		t.Fatal(err)
	}
}

func TestValidateScorecardRefusesAndNamesTheField(t *testing.T) {
	cases := []struct {
		name, field string
		change      func(*board.Score)
	}{
		{"empty job", "job", func(s *board.Score) { s.Job = "" }},
		{"long job", "job", func(s *board.Score) { s.Job = strings.Repeat("j", 41) }},
		{"two-line job", "job", func(s *board.Score) { s.Job = "a\nb" }},
		{"empty source", "source", func(s *board.Score) { s.Source = "" }},
		{"long source", "source", func(s *board.Score) { s.Source = strings.Repeat("s", 41) }},
		{"empty model", "model", func(s *board.Score) { s.Model = "" }},
		{"long model", "model", func(s *board.Score) { s.Model = strings.Repeat("m", 201) }},
		{"control character in model", "model", func(s *board.Score) { s.Model = "m\x00" }},
		{"negative usable", "usable", func(s *board.Score) { s.Usable, s.RecentUsable = -1, -1 }},
		{"negative tries", "tries", func(s *board.Score) { s.Tries = -1 }},
		{"usable above tries", "usable", func(s *board.Score) { s.Usable = 13 }},
		{"negative recent_usable", "recent_usable", func(s *board.Score) { s.RecentUsable = -1 }},
		{"negative recent_tries", "recent_tries", func(s *board.Score) { s.RecentTries, s.RecentUsable = -1, -1 }},
		{"recent_tries above 10", "recent_tries", func(s *board.Score) { s.RecentTries = 11 }},
		{"recent_tries above tries", "recent_tries", func(s *board.Score) { s.Usable, s.Tries, s.RecentUsable = 5, 9, 5 }},
		{"recent_usable above recent_tries", "recent_usable", func(s *board.Score) { s.RecentUsable, s.RecentTries = 8, 7 }},
		{"recent_usable above usable", "recent_usable", func(s *board.Score) { s.Usable = 6 }},
		{"negative average", "average_seconds", func(s *board.Score) { s.AverageSeconds = -0.1 }},
		{"tried but no last_used", "last_used", func(s *board.Score) { s.LastUsed = "" }},
		{"last_used not a time", "last_used", func(s *board.Score) { s.LastUsed = "yesterday" }},
		{"never tried but last_used", "last_used", func(s *board.Score) { s.Usable, s.Tries, s.RecentUsable, s.RecentTries = 0, 0, 0, 0 }},
		{"unknown group", "group", func(s *board.Score) { s.Group = "good" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := score()
			c.change(&s)
			err := board.ValidateScorecard([]board.Score{s})
			if err == nil || !strings.Contains(err.Error(), c.field) {
				t.Fatalf("err = %v, want a refusal naming %s", err, c.field)
			}
		})
	}
}

func TestValidateScorecardRefusesTheSameJobServiceAndModelTwice(t *testing.T) {
	again := score()
	again.Group = "unreliable"
	err := board.ValidateScorecard([]board.Score{score(), again})
	if err == nil || !strings.Contains(err.Error(), "repeated") {
		t.Fatalf("err = %v, want a refusal of the repeated row", err)
	}
}

func TestSetScorecardReplacesTheWholeList(t *testing.T) {
	b := newWorkspace(t)
	first := score()
	first.Model = "model <b> & \"one\""
	if err := b.SetScorecard("prog", []board.Score{first}); err != nil {
		t.Fatal(err)
	}
	list, err := b.ProgramScorecards()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Actor != "prog" || list[0].SentAt == "" ||
		!reflect.DeepEqual(list[0].Scores, []board.Score{first}) {
		t.Fatalf("stored %+v", list)
	}
	if err := b.SetScorecard("prog", nil); err != nil {
		t.Fatal(err)
	}
	if list, err = b.ProgramScorecards(); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Scores == nil || len(list[0].Scores) != 0 {
		t.Fatalf("after an empty list: %+v", list)
	}
}
