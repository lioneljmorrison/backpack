package board

import (
	"regexp"
	"strings"
)

// EndsJob says whether a work line of this kind ends the job of the agent
// that sent it: its last line is then a result or a failure, and it is free.
// Any later line of another kind starts it working again. It is the one rule
// the floor's desks, its count and its alarms read.
func EndsJob(kind string) bool { return kind == "result" || kind == "failure" }

// refusedLine is the result of a check that turned the tests down, with why
// when it says. A model's name may hold a colon, so the reason starts at the
// first colon followed by a space.
var refusedLine = regexp.MustCompile(`^Refused the tests in \d+ (?:s|min) with \S+?(?:: (?s:(.*)))?$`)

// refusal is why a line turned the tests down, empty when it gave no reason;
// false for any other line. The check did its job: this is not a failure.
func refusal(l WorkLine) (reason string, ok bool) {
	m := refusedLine.FindStringSubmatch(l.Text)
	if l.Kind != "result" || m == nil {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// stageJobs is what an agent does on each stage, in plain words.
var stageJobs = map[string]string{
	"plan":   "planning the story",
	"tests":  "writing the tests",
	"build":  "building the change",
	"check":  "running the checks",
	"review": "reviewing the build",
	"pr":     "publishing the pull request",
}

// modelJobs is what a model job is, by the name a program's step line gives it.
var modelJobs = map[string]string{
	"write_tests":    "writing the tests",
	"check_tests":    "checking the tests",
	"find_defects":   "looking for defects",
	"check_claim":    claimJob,
	"decide":         judgeJob,
	"write_question": "writing a question",
	"rescue":         "working out a rescue",
}

// sendJob is what a try does when it only delivers a task already written and
// checked: nothing is being planned.
const sendJob = "sending the task to the builder"

// claimJob is a model reading a builder's claim that the tests cannot be
// passed.
const claimJob = "checking the builder's claim"

// judgeJob is a second model deciding whether a build can merge. Its program
// calls the job "decide".
const judgeJob = "judging the build"

// wordsNow is a job's words, lower case, as they are read now. A program not
// yet updated says the judging as deciding a question, though none is asked,
// and either half may be updated first.
func wordsNow(said string) string {
	if rest, ok := strings.CutPrefix(said, "deciding a question"); ok {
		return judgeJob + rest
	}
	if rest, ok := strings.CutPrefix(said, "decided a question"); ok {
		return "judged the build" + rest
	}
	return said
}

// jobsDone is each job as it is said once it has ended, before the story's id.
var jobsDone = map[string]string{
	"planning the story":             "planned",
	sendJob:                          "sent the task to the builder for",
	"writing the tests":              "wrote the tests for",
	"writing and checking the tests": "wrote and checked the tests for",
	"checking the tests":             "checked the tests for",
	"building the change":            "built",
	"running the checks":             "ran the checks for",
	"reviewing the build":            "reviewed",
	"publishing the pull request":    "published the pull request for",
	"arranging the merge":            "arranged the merge of",
	"looking for defects":            "looked for defects in",
	claimJob:                         "checked the builder's claim on",
	judgeJob:                         "judged the build for",
	"writing a question":             "wrote a question on",
	"working out a rescue":           "worked out a rescue for",
}

// JobDone is a job as it is said once it has ended: "planned" for planning
// the story, and "worked on" for a job with no words of its own.
func JobDone(job string) string {
	if done, ok := jobsDone[job]; ok {
		return done
	}
	return "worked on"
}

var runningStep = regexp.MustCompile(`\bis running the (\w+) job\b`)

// jobNamed is the job a line itself names — the step that says which model
// job runs, or a still-working line — and "" for a line that names none this
// board knows.
func jobNamed(l WorkLine) string {
	switch l.Kind {
	case "step":
		if m := runningStep.FindStringSubmatch(l.Text); m != nil {
			return modelJobs[m[1]]
		}
	case "still_running":
		what, ok := strings.CutPrefix(l.Text, "Still working: ")
		if !ok {
			return ""
		}
		what, _, _ = strings.Cut(what, ",")
		if what != "" {
			what = wordsNow(strings.ToLower(what[:1]) + what[1:])
		}
		if _, known := jobsDone[what]; known {
			return what
		}
	}
	return ""
}

// AgentJob answers an agent's display name and the job its last line was on,
// for the silence alarm's words; each is empty when the board cannot tell.
func (b *Board) AgentJob(actor, agentID string) (name, job string) {
	b.heartbeatsMu.Lock()
	job = b.heartbeats[heartbeatKey{actor, agentID}].Job
	b.heartbeatsMu.Unlock()
	if staff, err := b.roster(actor); err == nil {
		for _, a := range staff {
			if a.ID == agentID {
				name = a.Name
			}
		}
	}
	return name, job
}
