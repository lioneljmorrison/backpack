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
// are none has nothing to summarise and answers "". Models are not recorded
// on work lines, so the summary says what it could not count.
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
	// The stages, in board order, each with its tries and the time from its
	// first to its last stage line. A stage with no kept line is not named.
	var stages []string
	for _, name := range streamStages {
		var first, last time.Time
		tries := 0
		seen := false
		for _, l := range lines {
			if l.Kind != "stage" || l.Stage != name {
				continue
			}
			seen = true
			if l.Try > tries {
				tries = l.Try
			}
			t, err := time.Parse(time.RFC3339, l.At)
			if err != nil {
				continue
			}
			if first.IsZero() {
				first = t
			}
			last = t
		}
		if seen {
			stages = append(stages, fmt.Sprintf("%s %d %s in %s", name, tries, plural(tries, "try", "tries"), last.Sub(first)))
		}
	}
	if len(stages) == 0 {
		sb.WriteString("; stages: none")
	} else {
		sb.WriteString("; stages: " + strings.Join(stages, ", "))
	}
	var agents []string
	for _, l := range lines {
		if !slices.Contains(agents, l.AgentID) {
			agents = append(agents, l.AgentID)
		}
	}
	slices.Sort(agents)
	sb.WriteString("; agents: " + strings.Join(agents, ", "))
	sb.WriteString("; models are not recorded on work lines")
	return sb.String()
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
		if t, err := time.Parse(time.RFC3339, l.At); err == nil {
			out = append(out, t)
		}
	}
	return out
}
