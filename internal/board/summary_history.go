package board

import (
	"fmt"
	"strings"
	"time"
)

// summaryWindow is how many of the most recently completed stories' work
// summaries the overrun alarm's history reads: the last 20.
const summaryWindow = 20

// CompletedStageTimes answers the stage times of the workspace's most
// recently completed stories, newest first and at most summaryWindow of
// them: one map per work summary, each naming the stages the summary
// recorded and the time each stage really ran, as the summary wrote it.
// A stage cut short is marked unfinished in the summary, and its time
// counts like any other; old summaries written from first to last stage
// line read as they were written. A summary without stage times — a story
// whose work kept no stage lines — is skipped: the overrun alarm has no
// use for one. The read is one query; a story that never completed
// contributes nothing.
func (b *Board) CompletedStageTimes(ws string) ([]map[string]time.Duration, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	res, err := g.ROQuery(`MATCH (s:Story)
		WHERE s.status IN ['merged', 'released', 'closed']
		MATCH (s)-[:LOGGED]->(e:LogEntry {kind: 'note', actor: 'backpack'})
		WHERE e.text STARTS WITH 'Work summary: '
		RETURN e.at AS at, e.text AS text
		ORDER BY e.at DESC
		LIMIT $lim`, map[string]any{"lim": summaryWindow}, nil)
	if err != nil {
		return nil, fmt.Errorf("read completed summaries: %w", err)
	}
	out := []map[string]time.Duration{}
	for res.Next() {
		if stages := parseSummaryStages(str(res.Record(), "text")); len(stages) > 0 {
			out = append(out, stages)
		}
	}
	return out, nil
}

// parseSummaryStages answers the stage times one work summary names: each
// stage and the time its runs really took, as buildStreamSummary wrote them
// ("stages: build 2 tries in 12m0s, tests 1 try in 2m30s (unfinished)").
// A stage cut short is marked " (unfinished)" and its time is still a time;
// old summaries written from first to last stage line read the same way. A
// summary with no stages — "stages: none", or no stages section at all —
// answers an empty map. The grammar is the summary's own: the stage is the
// first word of each entry, and the time is what follows " in ", without
// the unfinished mark.
func parseSummaryStages(text string) map[string]time.Duration {
	i := strings.Index(text, "; stages: ")
	if i < 0 {
		return nil
	}
	rest := text[i+len("; stages: "):]
	if j := strings.Index(rest, "; "); j >= 0 {
		rest = rest[:j]
	}
	out := map[string]time.Duration{}
	for _, item := range strings.Split(rest, ", ") {
		name, times, ok := strings.Cut(item, " in ")
		if !ok {
			continue
		}
		stage, _, ok := strings.Cut(name, " ")
		if !ok {
			continue
		}
		d, err := time.ParseDuration(strings.TrimSuffix(times, " (unfinished)"))
		if err != nil || d < 0 {
			continue
		}
		out[stage] = d
	}
	return out
}
