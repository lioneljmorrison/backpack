package board

import (
	"cmp"
	"slices"
)

// AgentState is one agent as the live feed shows it: the staff details of
// its program's roster, and its heartbeat — the story, stage and try it is
// on, its latest line and when that line was kept. Lines counts the lines
// of one accepted batch that were the agent's, and is 0 for a state that
// did not come from a batch: the state on connecting, or a staff change.
type AgentState struct {
	Actor       string `json:"actor"`
	AgentID     string `json:"agent_id"`
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
	Model       string `json:"model,omitempty"`
	Colour      string `json:"colour,omitempty"`
	AnswersChat bool   `json:"answers_chat,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	Story       string `json:"story,omitempty"`
	Stage       string `json:"stage,omitempty"`
	Try         int    `json:"try,omitempty"`
	Text        string `json:"text,omitempty"`
	At          string `json:"at,omitempty"`
	Lines       int    `json:"lines,omitempty"`
}

// OnAgents sets the function told about each agent state: one per agent of
// every accepted batch of work lines, in the order the agents first appear
// in it, and one per agent of every staff change, in the roster's order.
// Set it before the board is shared; it is not safe to change while writes
// run. It is told while the heartbeat lock is held, so that a watcher sees
// each change whole and batches arrive in the order they were kept: it must
// never call back into the board.
func (b *Board) OnAgents(f func(AgentState)) { b.onAgents = f }

// AgentStates answers every agent's state: each agent of every program's
// roster with its staff details and, when it has sent a line, its
// heartbeat. Ordered by program and agent. Each state is whole: the
// heartbeats are copied in one hold of their lock, so a watcher connecting
// mid-change sees a whole state, never half.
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
	out := make([]AgentState, 0, len(kept))
	for _, p := range programs {
		for _, a := range p.Staff {
			st := AgentState{Actor: p.Actor, AgentID: a.ID, Name: a.Name, Role: a.Role,
				Model: a.Model, Colour: a.Colour, AnswersChat: a.AnswersChat}
			if h, ok := kept[heartbeatKey{p.Actor, a.ID}]; ok {
				st.Workspace, st.Story, st.Stage, st.Try = h.Workspace, h.Story, h.Stage, h.Try
				st.Text, st.At = h.Text, h.At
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
// with the number of the batch's lines that were its and its latest line.
// The heartbeat lock is held while the states are built and told, so a
// watcher sees the batch's change whole and batches arrive in the order
// they were kept.
func (b *Board) announceHeartbeats(actor string, roster []Agent, lines []WorkLine) {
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
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	for _, id := range order {
		st := AgentState{Actor: actor, AgentID: id, Lines: counts[id]}
		if a, ok := byID[id]; ok {
			st.Name, st.Role, st.Model, st.Colour, st.AnswersChat = a.Name, a.Role, a.Model, a.Colour, a.AnswersChat
		}
		if h, ok := b.heartbeats[heartbeatKey{actor, id}]; ok {
			st.Workspace, st.Story, st.Stage, st.Try = h.Workspace, h.Story, h.Stage, h.Try
			st.Text, st.At = h.Text, h.At
		}
		b.onAgents(st)
	}
}

// announceStaff tells the watcher the state of every agent of the new
// roster: one per agent, in the roster's order, each with its heartbeat if
// it has one. The heartbeat lock is held while the states are built and
// told, so a watcher sees the change whole.
func (b *Board) announceStaff(actor string, staff []Agent) {
	if b.onAgents == nil {
		return
	}
	b.heartbeatsMu.Lock()
	defer b.heartbeatsMu.Unlock()
	for _, a := range staff {
		st := AgentState{Actor: actor, AgentID: a.ID, Name: a.Name, Role: a.Role,
			Model: a.Model, Colour: a.Colour, AnswersChat: a.AnswersChat}
		if h, ok := b.heartbeats[heartbeatKey{actor, a.ID}]; ok {
			st.Workspace, st.Story, st.Stage, st.Try = h.Workspace, h.Story, h.Stage, h.Try
			st.Text, st.At = h.Text, h.At
		}
		b.onAgents(st)
	}
}
