package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// feedEvent is all the company feed tells a page about a change: which
// workspace it came from, what kind of thing changed and its ID, never its
// content. The page fetches itself again to see it.
type feedEvent struct {
	Workspace string `json:"workspace"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
}

// companyFeed streams the board's changes from every workspace to a page as
// Server-Sent Events, so one connection carries the whole company until the
// page goes away, its token is revoked, or it falls behind. It watches the
// workspaces the board lists when the page connects: one created later is
// carried after reconnecting, and a workspace the token may not use sends
// nothing, it never being among them. It also watches the agents (S-129):
// the first message is every agent's state, then one update per agent per
// accepted batch of work lines, per staff change, and per question asked or
// answered on the story it holds, carrying only each agent's latest line.
// The alarms (S-136): after the agents, the first message carries the
// alarms raised now, and then one event per alarm
// raised or cleared, carrying the alarm whole — an alarm lives in memory,
// with no page to fetch, so the event is all there is to tell. And the
// notables (S-142): after the alarms, the first message carries the whole
// list of notable events, and then one event per new one, carrying it
// whole — the list lives in memory too, but the page reads it as it opens,
// so a reconnect carries it again. And the company conversation (S-115):
// after the agents, the opening carries the whole conversation with the
// answer lines kept for each message, so a reconnect rebuilds the panel, and
// then one event per new message (chat-message) and one per accepted batch
// of answer lines (chat-line), each carrying its content. And the programs
// that say they cannot work (pauses, S-170): the opening ends with them when
// there are any, and then the whole list goes each time it changes. A slow
// watcher is dropped by the hub and reconnects, as a workspace's feed does.
func (s *site) companyFeed(w http.ResponseWriter, r *http.Request) {
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slugs := make([]string, len(all))
	for i := range all {
		slugs[i] = all[i].Slug
	}
	// All six subscriptions come before the opening state is read, so no
	// change, agent update, alarm, notable, message or pause falls into a gap
	// between them.
	changes, stop := s.live.SubscribeAll(slugs)
	agents, stopAgents := s.live.SubscribeAgents()
	alarmCh, stopAlarms := s.live.SubscribeAlarms()
	notableCh, stopNotables := s.live.SubscribeNotables()
	chats, stopChats := s.live.SubscribeChats()
	pauseCh, stopPauses := s.live.SubscribePauses()
	defer stop()
	defer stopAgents()
	defer stopAlarms()
	defer stopNotables()
	defer stopChats()
	defer stopPauses()
	states, err := s.board.AgentStates()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	names := make(map[string]string, len(all))
	for _, ws := range all {
		names[ws.Slug] = ws.Name
	}
	feedOf := func(st board.AgentState) feedAgent {
		f := feedAgent{AgentState: st, WorkspaceName: names[st.Workspace]}
		if st.Story != "" {
			// The held story is read as it stands, never cached: the desk's
			// dot turns grey when the story has merged, and an update sent
			// after the merge must say so.
			if s, err := s.board.Story(st.Workspace, st.Story); err == nil && s.ID != "" {
				f.StoryTitle = s.Title
				f.Merged = s.Status == board.Merged || s.Status == board.Released
			} else {
				f.StoryTitle = st.Story
			}
			// The stage bar's outcomes come from the story's recent lines,
			// as the floor page derives them — the same window and the same
			// derivation, so a desk rebuilt from an event matches the page.
			// A read that refuses leaves the bar without outcomes.
			if !f.Merged {
				if ls, err := s.board.ReadWorkLinesPage(st.Workspace, st.Story, 0, shoulderLinesPage); err == nil {
					slices.Reverse(ls)
					f.Steps = stageStepsOf(st, f.Merged, ls, time.Now())
					if n := len(ls); n > 0 {
						switch ls[n-1].Kind {
						case "result":
							f.LineKind = "ok"
						case "failure":
							f.LineKind = "bad"
						}
					}
				}
			}
		}
		return f
	}
	tok, _ := r.Cookie(cookieName) // there is one: the page is signed in

	rc := http.NewResponseController(w)
	// The server's write timeout would cut the stream; this response has none.
	rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	rc.Flush()

	opening := make([]feedAgent, len(states))
	for i := range states {
		opening[i] = feedOf(carried(states[i], slugs))
	}
	openingData, _ := agentListJSON(opening)
	fmt.Fprintf(w, "event: agents\ndata: %s\n\n", openingData)
	var data []byte
	// The opening carries the whole conversation with the answer lines kept
	// for each message, read as it stands: a page that reconnects rebuilds
	// its panel from this. A read that fails leaves the panel as the page
	// rendered it.
	if kept, err := s.board.Chat(); err == nil {
		if kept == nil {
			kept = []board.ChatEntry{}
		}
		data, _ = json.Marshal(kept)
		fmt.Fprintf(w, "event: chat\ndata: %s\n\n", data)
	}
	for _, al := range append(s.alarms.List(), s.idle.List()...) {
		data, _ = json.Marshal(al)
		fmt.Fprintf(w, "event: alarm\ndata: %s\n\n", data)
	}
	// With no tracker the pages stay as they are: no opening list.
	if s.notables != nil {
		listed := s.notables.List()
		if listed == nil {
			listed = []live.Notable{}
		}
		rows := make([]feedNotable, len(listed))
		for i, nt := range listed {
			rows[i] = feedNotable{Notable: nt, WorkspaceName: names[nt.Workspace]}
		}
		data, _ = json.Marshal(rows)
		fmt.Fprintf(w, "event: notables\ndata: %s\n\n", data)
	}
	// The page takes the opening's agents as the start of a fresh state with no
	// paused program, so an empty list needs no event. A read that fails ends
	// the stream: the page reconnects and reads again, rather than going on
	// without an alert it should show.
	sent := "[]"
	sendPauses := func() bool {
		ps, err := s.paused()
		if err != nil {
			return false
		}
		if data, _ := json.Marshal(ps); string(data) != sent {
			sent = string(data)
			fmt.Fprintf(w, "event: pauses\ndata: %s\n\n", data)
		}
		return true
	}
	if !sendPauses() {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case c, ok := <-changes:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ := json.Marshal(feedEvent{Workspace: c.Workspace, Kind: c.Kind, ID: c.ID})
			fmt.Fprintf(w, "event: change\ndata: %s\n\n", data)
		case _, ok := <-pauseCh:
			if !ok || !sendPauses() {
				return // the page reconnects
			}
		case st, ok := <-agents:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ := json.Marshal(feedOf(carried(st, slugs)))
			fmt.Fprintf(w, "event: agent\ndata: %s\n\n", data)
		case al, ok := <-alarmCh:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ = json.Marshal(al)
			fmt.Fprintf(w, "event: alarm\ndata: %s\n\n", data)
		case nt, ok := <-notableCh:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ = json.Marshal(feedNotable{Notable: nt, WorkspaceName: names[nt.Workspace]})
			fmt.Fprintf(w, "event: notable\ndata: %s\n\n", data)
		case e, ok := <-chats:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ := json.Marshal(e)
			// A batch of answer lines is its own kind, so the page tells an
			// answer from a new question; a close carries no text of its own.
			name := "chat-message"
			if len(e.Lines) > 0 {
				name = "chat-line"
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
		case <-ping.C:
			if _, ok, err := s.lookup(tok.Value); err != nil || !ok {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// feedNotable is one notable event with the workspace's name beside it: the
// activity page shows the workspace by name. A workspace the connection
// does not know — one created after the page connected — sends no name, and
// the page falls back to the slug.
type feedNotable struct {
	live.Notable
	WorkspaceName string `json:"workspace_name,omitempty"`
}

// feedAgent is an agent's state with the names a floor desk shows beside
// it: the workspace by name and the story it holds by title, and whether
// that story has merged. The floor's script builds its desks from these;
// other watchers ignore the fields they do not know.
type feedAgent struct {
	board.AgentState
	WorkspaceName string `json:"workspace_name,omitempty"`
	StoryTitle    string `json:"story_title,omitempty"`
	Merged        bool   `json:"merged,omitempty"`
	// Steps are the stage bar's steps with their outcomes derived from the
	// story's recent lines, as the floor page derives them. LineKind is the
	// last line's kind when it is a result or a failure — the card's last
	// line carries the same check or cross — and empty otherwise.
	Steps    []step `json:"steps,omitempty"`
	LineKind string `json:"line_kind,omitempty"`
}

// deskFeedAgent is a floor desk as the feed's agent updates carry it: the
// state whole, with the names and the derived bar beside it. The conditions
// mirror the desk's own derivation — a desk holding no story, or one whose
// story has merged, carries no steps and no line mark, exactly as the
// feed's carry does — so the page's desks block and the feed's events are
// one shape, and a desk rebuilt from either matches the other.
func deskFeedAgent(d desk) feedAgent {
	f := feedAgent{AgentState: d.AgentState, WorkspaceName: d.WorkspaceName, StoryTitle: d.StoryTitle, Merged: d.Merged}
	if d.AgentState.Story != "" && !d.Merged {
		f.Steps = d.Steps
		f.LineKind = d.LineMark
	}
	return f
}

// agentListJSON is the agent list as JSON in the feed's own shape, for a
// floor page to embed in its desks block: one builder serves the page's
// block and the feed's opening, so the two cannot drift. Go's json.Marshal
// already escapes <, > and & to \u003c and friends; the replace is
// belt-and-braces, waitingListJSON's, so a stored "<" can never close the
// payload's own script tag.
func agentListJSON(list []feedAgent) (template.JS, error) {
	b, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return template.JS(strings.ReplaceAll(string(b), "<", "\\u003c")), nil
}

// carried is the agent's state as this connection may show it. An agent
// whose story is in a workspace the connection does not carry — one created
// after the page connected, its changes never arriving on this stream — is
// shown without naming the story. Tokens are not scoped to workspaces
// today, so this is the closest real case of a workspace the page may not
// use.
func carried(st board.AgentState, slugs []string) board.AgentState {
	if !slices.Contains(slugs, st.Workspace) {
		st.Story = ""
	}
	return st
}
