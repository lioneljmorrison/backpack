package board

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// nudgeMax is the longest a nudge may be, counted in characters, as is the
// longest a refusal's reason may be.
const nudgeMax = 1000

// What an instruction can be.
const (
	Nudge    = "nudge"
	Pause    = "pause"
	Resume   = "resume"
	Reassign = "reassign"
)

// Instruction is a word the board carries to the program holding a story: a
// nudge, a pause or resume, or a reassign to another agent of the program.
// Instructions stack in post order, except that a newer pause or resume
// replaces the open one.
type Instruction struct {
	Story string `json:"story"`
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Text  string `json:"text,omitempty"`
	Agent string `json:"agent,omitempty"`
	By    string `json:"by"`
	At    string `json:"at"`
}

// NewInstruction is what Instruct needs.
type NewInstruction struct {
	Kind  string `json:"kind"`
	Text  string `json:"text,omitempty"`
	Agent string `json:"agent,omitempty"`
}

// Outcome is what the program holding a story made of an instruction: done,
// or refused with a reason. The story keeps the latest one.
type Outcome struct {
	Kind   string `json:"kind"`
	Done   bool   `json:"done"`
	Reason string `json:"reason,omitempty"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// InstructionView is what a story's instructions look like from outside: the
// open ones in post order, and the latest outcome, if there was one.
type InstructionView struct {
	Open []Instruction `json:"open"`
	Last *Outcome      `json:"last"`
	// Paused is whether a pause, not a resume, was last asked: an open one
	// says so, else the story keeps the last one its program took.
	Paused bool `json:"paused"`
}

func (n NewInstruction) check() (NewInstruction, error) {
	n.Kind = strings.TrimSpace(n.Kind)
	n.Text = strings.TrimSpace(n.Text)
	n.Agent = strings.TrimSpace(n.Agent)
	switch n.Kind {
	case Nudge:
		switch {
		case n.Text == "":
			return n, refuse(Invalid, "a nudge carries text")
		case utf8.RuneCountInString(n.Text) > nudgeMax:
			return n, refuse(Invalid, "a nudge is at most %d characters", nudgeMax)
		}
		return n, plainText(n.Text)
	case Pause, Resume:
		return n, nil
	case Reassign:
		if n.Agent == "" {
			return n, refuse(Invalid, "a reassign names an agent")
		}
		return n, plainText(n.Agent)
	default:
		return n, refuse(Invalid, "kind is nudge, pause, resume or reassign")
	}
}

func newInstructionID() string {
	var raw [8]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// noteText is the note a posted instruction leaves in the story's log, in the
// poster's name.
func noteText(n NewInstruction) string {
	switch n.Kind {
	case Nudge:
		return "Nudged: " + n.Text
	case Pause:
		return "Paused"
	case Resume:
		return "Resumed"
	default:
		return "Reassigned to " + n.Agent
	}
}

// Instruct posts an instruction on the story a program holds: the note rides
// in the story's log under the poster's name, and the instruction itself is
// for the program to pick up from its job feed. A newer pause or resume
// replaces the open one in the same query; a reassign names an agent of the
// holding program's roster, which lives in the system graph and so is read
// before the one write. One query per post.
func (b *Board) Instruct(ws, actor, id string, n NewInstruction) (_ *Instruction, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	n, err = n.check()
	if err != nil {
		return nil, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	if n.Kind == Reassign {
		st, err := story(g, id)
		if err != nil {
			return nil, err
		}
		if st.TakenBy != "" {
			r, err := b.roster(st.TakenBy)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(r, func(a Agent) bool { return a.ID == n.Agent }) {
				return nil, refuse(Invalid, "%s is not an agent of %s", n.Agent, st.TakenBy)
			}
		}
	}
	at := now()
	iid := newInstructionID()
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, s.status AS from, s.taken_by AS holder,
			coalesce(w.next_log, 1) AS ln, coalesce(w.next_instruction, 1) AS seq,
			CASE
				WHEN s.status <> 'in_progress' THEN 'status'
				WHEN s.taken_by IS NULL THEN 'held'
			END AS violation
		WITH w, s, from, holder, ln, seq, violation,
			CASE WHEN $kind IN ['pause', 'resume']
				THEN [(s)-[:INSTRUCTION]->(i:Instruction) WHERE i.kind IN ['pause', 'resume'] | i]
				ELSE [] END AS superseded
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			FOREACH (old IN superseded | DELETE old)
			SET w.next_log = ln + 1, w.next_instruction = seq + 1
			CREATE (s)-[:INSTRUCTION]->(:Instruction {id: $iid, kind: $kind, text: $text, agent: $agent,
				by: $actor, at: $at, seq: seq})
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(ln), at: $at, actor: $actor, kind: 'note',
				text: $note}))
		RETURN violation, from, holder`,
		map[string]any{"id": id, "actor": actor, "at": at, "iid": iid,
			"kind": n.Kind, "text": n.Text, "agent": n.Agent, "note": noteText(n)}, nil)
	if err != nil {
		return nil, fmt.Errorf("post instruction: %w", err)
	}
	if !res.Next() {
		return nil, refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	switch str(r, "violation") {
	case "":
	case "held":
		return nil, refuse(Conflict, "%s is in progress but held by nobody", id)
	default:
		return nil, refuse(Conflict, "%s is %s; an instruction is posted only on a story in progress",
			id, label(str(r, "from")))
	}
	return &Instruction{Story: id, ID: iid, Kind: n.Kind, Text: n.Text, Agent: n.Agent, By: actor, At: at}, nil
}

// Ack is the holding program's answer to one of its open instructions: done,
// or refused with a reason.
type Ack struct {
	ID     string `json:"id"`
	Done   bool   `json:"done"`
	Reason string `json:"reason,omitempty"`
}

// AckInstruction answers the instruction the story carries under id, in the
// holder's name: the instruction is cleared, the answer rides in the story's
// log, and the story keeps the latest outcome. Only the program holding the
// story may answer, and only while it is in progress; an id that is not the
// story's open one is refused by name. One query per answer.
func (b *Board) AckInstruction(ws, actor, id string, a Ack) (err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	a.ID = strings.TrimSpace(a.ID)
	a.Reason = strings.TrimSpace(a.Reason)
	if !a.Done {
		switch {
		case a.Reason == "":
			return refuse(Invalid, "a refusal carries a reason")
		case utf8.RuneCountInString(a.Reason) > nudgeMax:
			return refuse(Invalid, "a refusal's reason is at most %d characters", nudgeMax)
		}
		if err := plainText(a.Reason); err != nil {
			return err
		}
	}
	at := now()
	g, err := b.workspace(ws)
	if err != nil {
		return err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, s.status AS status, s.taken_by AS holder, coalesce(w.next_log, 1) AS ln,
			CASE
				WHEN s.status <> 'in_progress' THEN 'status'
				WHEN s.taken_by IS NULL OR s.taken_by <> $actor THEN 'held'
			END AS violation,
			[(s)-[:INSTRUCTION]->(i:Instruction {id: $iid}) | i] AS found
		WITH w, s, status, holder, ln, violation, found[0] AS i
		WITH w, s, status, holder, ln, violation, i, i IS NOT NULL AS known,
			CASE WHEN i IS NULL THEN ''
				ELSE 'Instruction ' + i.kind + CASE WHEN $done THEN ' done'
					ELSE ' refused: ' + $reason END END AS note,
			CASE WHEN i IS NULL THEN '' ELSE i.kind END AS kind
		FOREACH (_ IN CASE WHEN violation IS NULL AND known THEN [1] ELSE [] END |
			SET s.instr_last_kind = kind,
				s.instr_last_done = $done,
				s.instr_last_reason = CASE WHEN $done THEN null ELSE $reason END,
				s.instr_last_by = $actor,
				s.instr_last_at = $at,
				s.instr_paused = CASE WHEN NOT $done THEN s.instr_paused
					WHEN kind = 'pause' THEN true WHEN kind = 'resume' THEN null ELSE s.instr_paused END,
				w.next_log = ln + 1
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(ln), at: $at, actor: $actor,
				kind: 'note', text: note})
			DELETE i)
		RETURN violation, known, holder`,
		map[string]any{"id": id, "actor": actor, "iid": a.ID, "done": a.Done, "reason": a.Reason, "at": at}, nil)
	if err != nil {
		return fmt.Errorf("acknowledge instruction: %w", err)
	}
	if !res.Next() {
		return refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	switch str(r, "violation") {
	case "":
	case "held":
		if h := str(r, "holder"); h == "" {
			return refuse(Conflict, "%s is in progress but held by nobody", id)
		} else {
			return refuse(Conflict, "%s is held by %s, which alone answers its instructions", id, h)
		}
	case "status":
		return refuse(Conflict, "%s is %s; its instructions are answered only on a story in progress",
			id, label(str(r, "status")))
	}
	if !flag(r, "known") {
		return refuse(Conflict, "%s carries no open instruction %q", id, a.ID)
	}
	return nil
}

// InstructionView shows a story's open instructions in post order, with the
// latest outcome. A story with none has an empty view.
func (b *Board) InstructionView(ws, id string) (_ InstructionView, err error) {
	g, err := b.workspace(ws)
	if err != nil {
		return InstructionView{}, err
	}
	res, err := g.ROQuery(`
		MATCH (s:Story {id: $id})
		OPTIONAL MATCH (s)-[:INSTRUCTION]->(i:Instruction)
		WITH s, i ORDER BY i.seq
		RETURN s.instr_last_kind AS last_kind, s.instr_last_done AS last_done,
			s.instr_last_reason AS last_reason, s.instr_paused AS paused, s.instr_last_by AS last_by, s.instr_last_at AS last_at,
			i.id AS id, i.kind AS kind, i.text AS text, i.agent AS agent, i.by AS by, i.at AS at`,
		map[string]any{"id": id}, nil)
	if err != nil {
		return InstructionView{}, fmt.Errorf("read instructions: %w", err)
	}
	out := InstructionView{}
	found := false
	asked := "" // the open pause or resume, of which there is at most one
	for res.Next() {
		found = true
		r := res.Record()
		out.Paused = flag(r, "paused")
		if k := str(r, "kind"); k != "" {
			if k == Pause || k == Resume {
				asked = k
			}
			out.Open = append(out.Open, Instruction{
				Story: id, ID: str(r, "id"), Kind: k, Text: str(r, "text"), Agent: str(r, "agent"),
				By: str(r, "by"), At: str(r, "at"),
			})
		}
		if k := str(r, "last_kind"); k != "" {
			out.Last = &Outcome{Kind: k, Done: flag(r, "last_done"), Reason: str(r, "last_reason"),
				By: str(r, "last_by"), At: str(r, "last_at")}
		}
	}
	if asked != "" {
		out.Paused = asked == Pause
	}
	if !found {
		return InstructionView{}, refuse(NotFound, "no story %q", id)
	}
	return out, nil
}
