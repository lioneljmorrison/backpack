package board

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// buildStreamSummary is the one summary a story's work gains in its log when
// the story first completes: what the kept lines say, counted. appended is
// the count the record beside the lines kept of every line ever posted, and
// recordOK says whether that record could be read. A story whose kept lines
// are none has nothing to summarise and answers "". Each stage is measured
// from its stage line to the end its agent reported, or when cut short to the
// next stage line, or to the story's last line when no stage line follows; a
// stage cut short on its last run is marked unfinished. Every attempt keeps
// its job, model, time and outcome, as WalkRun reads them; the summary says
// models are not recorded only when none is named.
func buildStreamSummary(data []byte, appended int, recordOK bool) string {
	lines := parseWorkLines(data)
	if len(lines) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Work summary: ")
	fmt.Fprintf(&sb, "%d %s kept", len(lines), plural(len(lines), "line", "lines"))
	if recordOK {
		dropped := appended - len(lines)
		if dropped < 0 {
			dropped = 0 // a record that counts fewer than the file holds is broken; count none dropped
		}
		fmt.Fprintf(&sb, " of %d posted, %d dropped by the 1 MiB cap", appended, dropped)
	} else {
		sb.WriteString("; the total posted and the drops could not be counted, the summary record is missing or broken")
	}
	if times := streamTimes(lines); len(times) > 0 {
		fmt.Fprintf(&sb, "; first line at %s, last line at %s, span %s",
			times[0].Format(time.RFC3339), times[len(times)-1].Format(time.RFC3339),
			times[len(times)-1].Sub(times[0]))
	}
	// The stages, in board order, each with its tries and the sum of the time
	// its runs really took. A stage with no kept line is not named.
	runs := stageRuns(lines)
	var stages []string
	for _, name := range streamStages {
		tries := 0
		var total time.Duration
		seen, unfinished := false, false
		for _, r := range runs {
			if r.stage != name {
				continue
			}
			seen = true
			if r.tries > tries {
				tries = r.tries
			}
			total += r.duration()
			unfinished = r.unfinished
		}
		if !seen {
			continue
		}
		entry := fmt.Sprintf("%s %d %s in %s", name, tries, plural(tries, "try", "tries"), total)
		if unfinished {
			entry += " (unfinished)"
		}
		stages = append(stages, entry)
	}
	if len(stages) == 0 {
		sb.WriteString("; stages: none")
	} else {
		sb.WriteString("; stages: " + strings.Join(stages, ", "))
	}
	// Every attempt WalkRun reads, oldest first: its job, the model that did
	// it, how long it took and how it ended, without the failure's reason.
	complete := recordOK && appended <= len(lines)
	run := WalkRun(lines, complete)
	var attempts []string
	namedModel := false
	for i, a := range run.Attempts {
		job := a.Job
		if job == "" {
			job = "working on the story"
		}
		if a.Model != "" {
			job += " with " + a.Model
			namedModel = true
		}
		var ending string
		switch a.Outcome {
		case AttemptDone:
			ending = "done in "
		case AttemptRefused:
			ending = "refused in "
		case AttemptFailed:
			ending = "failed after "
		case AttemptStopped:
			ending = "stopped after "
		default: // AttemptOpen, AttemptUnreported
			ending = "unfinished after "
		}
		attempts = append(attempts, job+" "+ending+attemptDuration(lines, run.Attempts, i, a))
	}
	if len(attempts) == 0 {
		sb.WriteString("; attempts: none")
	} else {
		sb.WriteString("; attempts: " + strings.Join(attempts, ", "))
	}
	var agents []string
	for _, l := range lines {
		if !slices.Contains(agents, l.AgentID) {
			agents = append(agents, l.AgentID)
		}
	}
	slices.Sort(agents)
	sb.WriteString("; agents: " + strings.Join(agents, ", "))
	if !namedModel {
		sb.WriteString("; models are not recorded on work lines")
	}
	return sb.String()
}

// attemptDuration answers how long attempt i took as Go's duration text, or
// "an unknown time" when its start or end cannot be read. An attempt with no
// end runs to the start of the next attempt that has one, or to the story's
// last line when none follows. The failure WalkRun adds for a stage whose
// work another agent did is timed from that agent's latest stage line instead
// of the failure; with no stage line kept, it is an unknown time.
func attemptDuration(lines []WorkLine, attempts []Attempt, i int, a Attempt) string {
	start := a.Start
	if a.stageFailed {
		start = a.stageStart
	}
	end := a.End
	if end == "" {
		end = lines[len(lines)-1].At
		for _, next := range attempts[i+1:] {
			if next.Start != "" {
				end = next.Start
				break
			}
		}
	}
	t0, ok0 := lineTime(start)
	t1, ok1 := lineTime(end)
	if !ok0 || !ok1 {
		return "an unknown time"
	}
	if d := t1.Sub(t0); d > 0 {
		return d.String()
	}
	return time.Duration(0).String()
}

// stageRun is one stage line's run: the time its stage really took, and
// whether it was cut short without an end of its own.
type stageRun struct {
	stage          string
	tries          int
	start, end     time.Time
	startOK, endOK bool
	unfinished     bool
}

// stageRuns measures each stage line in the story, oldest first. A run's end
// is looked for among the lines of the agent that opened it, up to that
// agent's next stage line: the first result or failure whose text closes the
// stage, or with none of those the last one that is not just one model's job
// ending. Another agent's stage line never cuts a run that has an end of its
// own. A run with no end runs to the next stage line in the story, sent by
// any agent, or to the story's last line.
func stageRuns(lines []WorkLine) []stageRun {
	var runs []stageRun
	for i, l := range lines {
		if l.Kind != "stage" {
			continue
		}
		r := stageRun{stage: l.Stage, tries: l.Try}
		r.start, r.startOK = lineTime(l.At)
		// Only this agent's own lines can end its run.
		limit := len(lines)
		for j := i + 1; j < len(lines); j++ {
			c := lines[j]
			if c.Kind == "stage" && c.Actor == l.Actor && c.AgentID == l.AgentID {
				limit = j
				break
			}
		}
		var end string
		found := false
		for j := i + 1; j < limit; j++ {
			c := lines[j]
			if c.Actor != l.Actor || c.AgentID != l.AgentID || !EndsJob(c.Kind) {
				continue
			}
			if closingLine.MatchString(c.Text) {
				end, found = c.At, true
				break
			}
			if !endedWith.MatchString(c.Text) {
				end, found = c.At, true
			}
		}
		if found {
			r.end, r.endOK = lineTime(end)
		} else {
			// Cut short: to the next stage line in the story, or to the last
			// line when no stage line follows.
			cut := len(lines) - 1
			for j := i + 1; j < len(lines); j++ {
				if lines[j].Kind == "stage" {
					cut = j
					break
				}
			}
			r.unfinished = true
			r.end, r.endOK = lineTime(lines[cut].At)
		}
		runs = append(runs, r)
	}
	return runs
}

// duration answers how long the run took, or 0 when either end of it cannot
// be read or the clock went back.
func (r stageRun) duration() time.Duration {
	if !r.startOK || !r.endOK {
		return 0
	}
	if d := r.end.Sub(r.start); d > 0 {
		return d
	}
	return 0
}

// lineTime reads a line's time, answering whether it could be read.
func lineTime(at string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, at)
	return t, err == nil
}

// plural answers the noun for n: one is "line", any other count is "lines".
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// streamTimes answers the times of the lines that carry one, in order.
func streamTimes(lines []WorkLine) []time.Time {
	out := make([]time.Time, 0, len(lines))
	for _, l := range lines {
		if t, ok := lineTime(l.At); ok {
			out = append(out, t)
		}
	}
	return out
}
