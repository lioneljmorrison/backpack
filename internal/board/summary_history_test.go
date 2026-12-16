package board

import (
	"testing"
	"time"
)

// --- S-138: the overrun alarm's history — the stage times a workspace's
// recent completed stories' work summaries name ---

func TestParseSummaryStages(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		want map[string]time.Duration
	}{
		{
			"a summary with stages answers each stage's time",
			"Work summary: 3 lines kept of 3 posted, 0 dropped by the 1 MiB cap; " +
				"first line at 2026-12-15T10:00:00Z, last line at 2026-12-15T10:12:30Z, span 12m30s; " +
				"stages: build 2 tries in 12m0s, tests 1 try in 2m30s; " +
				"agents: a1; models are not recorded on work lines",
			map[string]time.Duration{"build": 12 * time.Minute, "tests": 2*time.Minute + 30*time.Second},
		},
		{
			"a summary with no stages answers none",
			"Work summary: 1 line kept of 1 posted, 0 dropped by the 1 MiB cap; " +
				"first line at 2026-12-15T10:00:00Z, last line at 2026-12-15T10:00:00Z, span 0s; " +
				"stages: none; agents: a1; models are not recorded on work lines",
			map[string]time.Duration{},
		},
		{
			"a summary with no stages section answers none",
			"Work summary: 1 line kept of 1 posted, 0 dropped by the 1 MiB cap",
			nil,
		},
		{
			"a stage whose time cannot be read is skipped",
			"Work summary: 1 line kept of 1 posted; stages: build 1 try in soon; agents: a1",
			map[string]time.Duration{},
		},
		{
			"a stage that ran in no time at all is a time",
			"Work summary: 2 lines kept of 2 posted; stages: build 2 tries in 0s; agents: a1",
			map[string]time.Duration{"build": 0},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := parseSummaryStages(c.text)
			if len(got) != len(c.want) {
				t.Fatalf("parseSummaryStages answered %v, want %v", got, c.want)
			}
			for stage, want := range c.want {
				if got[stage] != want {
					t.Fatalf("stage %q answered %v, want %v", stage, got[stage], want)
				}
			}
		})
	}
}
