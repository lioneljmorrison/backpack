package board

import (
	"cmp"
	"slices"
)

// Heartbeat is the last line an agent sent: when it was, what the agent said,
// and the story, stage and try it is on. Stage and Try are set on a stage
// line and kept until a line about a different story starts them empty. The
// heartbeats live in the board's memory only: they are empty after a restart
// until an agent's next line.
type Heartbeat struct {
	// Actor is the program the agent works for; an agent id is an id on its
	// program's roster, so the same id under two programs is two agents.
	Actor     string `json:"actor"`
	AgentID   string `json:"agent_id"`
	Workspace string `json:"workspace"`
	Story     string `json:"story"`
	Stage     string `json:"stage,omitempty"`
	Try       int    `json:"try,omitempty"`
	Text      string `json:"text"`
	At        string `json:"at"`
	// Piece names the piece of the build the last stage line said was being
	// worked (see PieceWords), empty when it said none.
	Piece string `json:"piece,omitempty"`
	// Ended is true while the agent's last line is a result or a failure
	// (see EndsJob), Failed when that job's end was a failure and Refused
	// when it turned the tests down. Job is
	// what the job is, in plain words; JobStart is when it began, empty
	// when the board cannot know; JobEnd is when it ended.
	Ended    bool   `json:"ended,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
	Refused  bool   `json:"refused,omitempty"`
	Job      string `json:"job,omitempty"`
	JobStart string `json:"job_start,omitempty"`
	JobEnd   string `json:"job_end,omitempty"`
	// seq orders the kept lines across agents: the times are to the second.
	seq uint64
}

// heartbeatKey is one program's agent: the heartbeat is kept per program and
// per agent, so the workspace and the story are fields of it, not the key.
type heartbeatKey struct{ actor, agent string }

// Heartbeats answers every agent's last kept line, ordered by program and
// agent: a board read for the live feed and the pages, so they can tell a
// working agent from a hung one. It answers an empty list until an agent has
// sent a line, and posting lines never changes it beyond that: the board
// itself never moves for a heartbeat.
func (b *Board) Heartbeats() []Heartbeat {
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	out := make([]Heartbeat, 0, len(b.heartbeats))
	for _, h := range b.heartbeats {
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b Heartbeat) int {
		if c := cmp.Compare(a.Actor, b.Actor); c != 0 {
			return c
		}
		return cmp.Compare(a.AgentID, b.AgentID)
	})
	return out
}

// recordHeartbeats keeps every line of a kept batch as its agent's
// heartbeat, in the batch's order, so an agent's last line of the batch is
// the one it keeps. A line about a different story starts the stage and try
// empty; a stage line sets them; the job follows each line (see follow). The
// lines are the ones the board kept, with their secrets already cut. The
// board is never touched: this is all the heartbeat is.
func (b *Board) recordHeartbeats(ws, id, actor string, lines []WorkLine, at string) {
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	for _, l := range lines {
		k := heartbeatKey{actor, l.AgentID}
		h, heard := b.heartbeats[k]
		h.follow(id, l, heard, at)
		b.followSend(&h, actor, id, l, at)
		h.Actor, h.AgentID, h.Workspace, h.Text, h.At = actor, l.AgentID, ws, l.Text, at
		b.heartbeatSeq++
		h.seq = b.heartbeatSeq
		b.heartbeats[k] = h
	}
}

// followSend names the job of a desk whose line is about a try that only sends
// a checked task, which follow reads as planning. The line saying only the send
// is left opens such a try for every agent of the program on the story, though
// not for the one that says it, which sends nothing; the next stage line, or a
// model job, closes it. The caller holds heartbeatsMu.
func (b *Board) followSend(h *Heartbeat, actor, id string, l WorkLine, at string) {
	k := [2]string{actor, id}
	said := (l.Kind == "step" || l.Kind == "result") && sendLine.MatchString(l.Text)
	switch {
	case l.Kind == "stage" || l.Kind == "step" && runningStep.MatchString(l.Text):
		delete(b.sending, k)
	case sendFailed.MatchString(l.Text) && b.sending[k] && h.Job == "checking the tests":
		// The send was said by another desk; this one's check passed.
		h.Failed = false
	case sendFailed.MatchString(l.Text):
		if h.Job != sendJob {
			// The job before it ended well: its times are not the send's.
			h.Job, h.JobStart, h.JobEnd = sendJob, "", at
		}
	case b.sending[k] && h.Job == stageJobs["plan"], said && l.Kind == "step":
		h.Job = sendJob
	}
	if said {
		if b.sending == nil {
			b.sending = map[[2]string]bool{}
		}
		b.sending[k] = true
	}
}

// follow moves the heartbeat on by one line about story id, kept at at, and
// says whether that line started a job. A job starts with the first line after
// an end, with the first line on another story, or with a stage line (a program
// sends one only as it opens a job, so the same stage and try again is a new
// go after a restart); a first line saying a
// program "is running the job" starts it too. Its start is left empty when
// none of those can be told, as for a job first heard part-way. An end after an end changes nothing but that a failure is
// remembered.
func (h *Heartbeat) follow(id string, l WorkLine, heard bool, at string) (began bool) {
	newStory := h.Story != id
	newStage := l.Kind == "stage"
	ends := EndsJob(l.Kind)
	if newStory {
		h.Story, h.Stage, h.Try, h.Piece = id, "", 0, ""
	}
	if began = newStory || (!ends && (h.Ended || newStage)); began {
		h.Ended, h.Failed, h.Refused, h.Job, h.JobStart, h.JobEnd = false, false, false, "", "", ""
		begins := l.Kind == "step" && runningStep.MatchString(l.Text)
		if (heard || newStage || begins) && !ends {
			h.JobStart = at
		}
	}
	if l.Kind == "stage" {
		h.Stage, h.Try = l.Stage, l.Try
		h.Job = stageJobs[l.Stage]
		h.Piece = ""
		if p := l.stepPieces(); p != nil && stageSteps[l.Stage] == BuildStep {
			h.Piece = PieceWords(*p)
		}
	}
	if job := jobNamed(l); job != "" {
		h.Job = job
	}
	if h.Job == "" {
		h.Job = stageJobs[h.Stage]
	}
	if ends {
		if !h.Ended {
			h.Ended, h.JobEnd = true, at
		}
		// A stage failing after a refusal is not the check failing.
		h.Failed = h.Failed || l.Kind == "failure" && !(h.Refused && tryFailed.MatchString(l.Text))
		_, refused := refusal(l)
		h.Refused = h.Refused || refused
	}
	return began
}
