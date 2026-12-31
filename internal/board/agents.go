package board

import (
	"cmp"
	"fmt"
	"slices"
)

// AgentState is one agent as the live feed shows it: the staff details of
// its program's roster, its heartbeat — the story, stage and try it is on,
// its latest line and when that line was kept — and what the story it holds
// says: StoryStatus is the story's status, QuestionOpen says an open
// question waits on it, and HoldReason says why it is on hold. The story
// facts are empty when the agent holds no story, the story is gone, or the
// read of it failed: a card then falls back to the heartbeat's age. Lines
// counts the lines of one accepted batch that were the agent's, and is 0
// for a state that did not come from a batch: the state on connecting, a
// staff change, or a question asked or answered on the story it holds.
type AgentState struct {
	Actor        string `json:"actor"`
	AgentID      string `json:"agent_id"`
	Name         string `json:"name,omitempty"`
	Role         string `json:"role,omitempty"`
	Model        string `json:"model,omitempty"`
	Colour       string `json:"colour,omitempty"`
	AnswersChat  bool   `json:"answers_chat,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	Story        string `json:"story,omitempty"`
	StoryStatus  string `json:"story_status,omitempty"`
	QuestionOpen bool   `json:"question_open,omitempty"`
	HoldReason   string `json:"hold_reason,omitempty"`
	Stage        string `json:"stage,omitempty"`
	Try          int    `json:"try,omitempty"`
	Text         string `json:"text,omitempty"`
	// Piece names the piece of the build being worked, set only while the
	// agent's job is part of the build.
	Piece string `json:"piece,omitempty"`
	At    string `json:"at,omitempty"`
	Lines int    `json:"lines,omitempty"`
	// The agent's job, as its heartbeat keeps it (see Heartbeat). Asked is
	// true when an open question waits on the story and this agent spoke
	// last on it: the one that asked, whose desk says it waits although its
	// job has ended.
	Ended    bool   `json:"ended,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
	Refused  bool   `json:"refused,omitempty"`
	Job      string `json:"job,omitempty"`
	JobStart string `json:"job_start,omitempty"`
	JobEnd   string `json:"job_end,omitempty"`
	Asked    bool   `json:"asked,omitempty"`
}

// carry puts the heartbeat h, and what the story it holds says, on the
// state. kept is every heartbeat, to tell which agent spoke last.
func (st *AgentState) carry(h Heartbeat, facts map[string]map[string]storyFacts, kept map[heartbeatKey]Heartbeat) {
	st.Workspace, st.Story, st.Stage, st.Try = h.Workspace, h.Story, h.Stage, h.Try
	st.Text, st.At = h.Text, h.At
	st.Ended, st.Failed, st.Refused, st.Job = h.Ended, h.Failed, h.Refused, h.Job
	st.JobStart, st.JobEnd = h.JobStart, h.JobEnd
	if IsBuildJob(h.Job) {
		st.Piece = h.Piece
	}
	f, ok := facts[h.Workspace][h.Story]
	if !ok {
		return
	}
	st.StoryStatus, st.QuestionOpen, st.HoldReason = f.status, f.questionOpen, f.holdReason
	if !f.questionOpen {
		return
	}
	st.Asked = true
	for _, o := range kept {
		if o.Actor == h.Actor && o.Workspace == h.Workspace && o.Story == h.Story && o.seq > h.seq {
			st.Asked = false
		}
	}
}

// OnAgents sets the function told about each agent state: one per agent of
// every accepted batch of work lines, in the order the agents first appear
// in it, one per agent of every staff change, in the roster's order, and
// one per agent whose heartbeat holds a story a question is asked or
// answered on, ordered by program then agent.
// Set it before the board is shared; it is not safe to change while writes
// run. It is told while the heartbeat lock is held, so that a watcher sees
// each change whole and batches arrive in the order they were kept: it must
// never call back into the board.
func (b *Board) OnAgents(f func(AgentState)) { b.onAgents = f }

// storyFacts is what a card reads of the story an agent holds: its status,
// whether an open question waits on it, and the reason it is on hold.
type storyFacts struct {
	status       string
	questionOpen bool
	holdReason   string
}

// storyFactsOf reads the facts of the stories held in kept, mapping
// workspace to the story ids held there: one query per workspace, never one
// per agent. A workspace that is gone or joined into another is simply
// absent from the answer — a card falls back to the heartbeat's age for the
// agents it holds — and only a read that fails is an error.
func (b *Board) storyFactsOf(held map[string][]string) (map[string]map[string]storyFacts, error) {
	out := map[string]map[string]storyFacts{}
	for ws, ids := range held {
		g, err := b.workspace(ws)
		if err != nil {
			continue
		}
		res, err := g.ROQuery(`MATCH (s:Story) WHERE s.id IN $ids
			RETURN s.id AS id, s.status AS status, s.q_state AS q_state, s.hold_reason AS hold_reason`,
			map[string]any{"ids": ids}, nil)
		if err != nil {
			return nil, fmt.Errorf("read the stories held in %s: %w", ws, err)
		}
		facts := map[string]storyFacts{}
		for res.Next() {
			r := res.Record()
			facts[str(r, "id")] = storyFacts{
				status:       str(r, "status"),
				questionOpen: str(r, "q_state") == QuestionOpen,
				holdReason:   str(r, "hold_reason"),
			}
		}
		if len(facts) > 0 {
			out[ws] = facts
		}
	}
	return out, nil
}

// heldStories maps the heartbeats to the stories they hold: workspace to
// the story ids held there.
func heldStories(kept map[heartbeatKey]Heartbeat) map[string][]string {
	held := map[string][]string{}
	for _, h := range kept {
		if h.Story != "" {
			held[h.Workspace] = append(held[h.Workspace], h.Story)
		}
	}
	return held
}

// AgentStates answers every agent's state: each agent of every program's
// roster with its staff details, its heartbeat, and the story it holds'
// status, open question and hold reason. Ordered by program and agent. Each
// state is whole: the heartbeats are copied in one hold of their lock, so a
// watcher connecting mid-change sees a whole state, never half.
func (b *Board) AgentStates() ([]AgentState, error) {
	programs, err := b.ProgramStaff()
	if err != nil {
		return nil, err
	}
	b.heartbeatsMu.Lock()
	kept := make(map[heartbeatKey]Heartbeat, len(b.heartbeats))
	for k, h := range b.heartbeats {
		kept[k] = h
	}
	b.heartbeatsMu.Unlock()
	facts, err := b.storyFactsOf(heldStories(kept))
	if err != nil {
		return nil, err
	}
	out := make([]AgentState, 0, len(kept))
	for _, p := range programs {
		for _, a := range p.Staff {
			st := AgentState{Actor: p.Actor, AgentID: a.ID, Name: a.Name, Role: a.Role,
				Model: a.Model, Colour: a.Colour, AnswersChat: a.AnswersChat}
			if h, ok := kept[heartbeatKey{p.Actor, a.ID}]; ok {
				st.carry(h, facts, kept)
			}
			out = append(out, st)
		}
	}
	slices.SortFunc(out, func(a, b AgentState) int {
		if c := cmp.Compare(a.Actor, b.Actor); c != 0 {
			return c
		}
		return cmp.Compare(a.AgentID, b.AgentID)
	})
	return out, nil
}

// announceHeartbeats tells the watcher the state of every agent the batch
// touched: one per agent, in the order the agents first appear in it, each
// with the number of the batch's lines that were its, its latest line, and
// the facts of the story ws:id the batch was kept on. The heartbeat lock is
// held while the states are built and told, so a watcher sees the batch's
// change whole and batches arrive in the order they were kept.
func (b *Board) announceHeartbeats(ws, id, actor string, roster []Agent, lines []WorkLine) {
	if b.onAgents == nil {
		return
	}
	counts := map[string]int{}
	order := []string{}
	for _, l := range lines {
		if counts[l.AgentID] == 0 {
			order = append(order, l.AgentID)
		}
		counts[l.AgentID]++
	}
	byID := make(map[string]Agent, len(roster))
	for _, a := range roster {
		byID[a.ID] = a
	}
	// The batch's story's facts are read before the lock: the read does not
	// touch the heartbeats, and the batch is already kept whatever the read
	// makes of it — a failed read announces without the story's facts, and
	// the card falls back to the heartbeat's age.
	facts, err := b.storyFactsOf(map[string][]string{ws: {id}})
	if err != nil {
		facts = nil
	}
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	for _, aid := range order {
		st := AgentState{Actor: actor, AgentID: aid, Lines: counts[aid]}
		if a, ok := byID[aid]; ok {
			st.Name, st.Role, st.Model, st.Colour, st.AnswersChat = a.Name, a.Role, a.Model, a.Colour, a.AnswersChat
		}
		if h, ok := b.heartbeats[heartbeatKey{actor, aid}]; ok {
			st.carry(h, facts, b.heartbeats)
		}
		b.onAgents(st)
	}
}

// announceQuestion tells the watcher the state of every agent whose
// heartbeat holds the story ws:id: one per holder, ordered by program then
// agent, each with its staff details, the heartbeat kept unchanged, and the
// facts of the read-back story — its status, its open question and its hold
// reason — counting no lines. It is best-effort: an agent whose roster
// cannot be read, or that the roster has dropped, is skipped, and the
// committed question stands whatever happens here. The heartbeat lock is
// held while the states are built and told, so a watcher sees the change
// whole; the roster read touches the system graph and never the heartbeats,
// so holding the lock across it cannot deadlock, as in announceStaff.
func (b *Board) announceQuestion(ws string, s Story) {
	if b.onAgents == nil {
		return
	}
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	kept := map[heartbeatKey]Heartbeat{}
	for k, h := range b.heartbeats {
		if h.Workspace == ws && h.Story == s.ID {
			kept[k] = h
		}
	}
	if len(kept) == 0 {
		return
	}
	out := make([]AgentState, 0, len(kept))
	for k, h := range kept {
		staff, err := b.roster(k.actor)
		if err != nil {
			continue
		}
		var a Agent
		found := false
		for _, m := range staff {
			if m.ID == k.agent {
				a, found = m, true
				break
			}
		}
		if !found {
			continue
		}
		st := AgentState{Actor: k.actor, AgentID: k.agent,
			Name: a.Name, Role: a.Role, Model: a.Model, Colour: a.Colour, AnswersChat: a.AnswersChat}
		st.carry(h, map[string]map[string]storyFacts{ws: {s.ID: {status: s.Status,
			questionOpen: s.Question != nil && s.Question.State == QuestionOpen, holdReason: s.HoldReason}}}, b.heartbeats)
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b AgentState) int {
		if c := cmp.Compare(a.Actor, b.Actor); c != 0 {
			return c
		}
		return cmp.Compare(a.AgentID, b.AgentID)
	})
	for _, st := range out {
		b.onAgents(st)
	}
}

// announceStaff tells the watcher the state of every agent of the new
// roster: one per agent, in the roster's order, each with its heartbeat if
// it has one, and the facts of the stories those heartbeats hold. The
// heartbeat lock is held while the states are built and told, so a watcher
// sees the change whole; the facts read does not touch the heartbeats, so
// holding the lock across it cannot deadlock, and a read that fails leaves
// the story's facts out — a card falls back to the heartbeat's age.
func (b *Board) announceStaff(actor string, staff []Agent) {
	if b.onAgents == nil {
		return
	}
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	kept := map[heartbeatKey]Heartbeat{}
	for k, h := range b.heartbeats {
		if k.actor == actor {
			kept[k] = h
		}
	}
	facts, err := b.storyFactsOf(heldStories(kept))
	if err != nil {
		facts = nil
	}
	for _, a := range staff {
		st := AgentState{Actor: actor, AgentID: a.ID, Name: a.Name, Role: a.Role,
			Model: a.Model, Colour: a.Colour, AnswersChat: a.AnswersChat}
		if h, ok := kept[heartbeatKey{actor, a.ID}]; ok {
			st.carry(h, facts, b.heartbeats)
		}
		b.onAgents(st)
	}
}
