package web

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// deskNowKey carries the clock a floor request reads in its context. Only
// tests put another in; a request without one is read at time.Now.
const deskNowKey contextKey = "desk-now"

type contextKey string

// deskNow is when the page asks "how long ago".
func deskNow(r *http.Request) time.Time {
	if t, ok := r.Context().Value(deskNowKey).(time.Time); ok {
		return t
	}
	return time.Now()
}

// desk is one agent's place on the floor: its state as it stands when the
// page loads, with the dot and the last-heard words the desk shows.
type desk struct {
	board.AgentState
	// WorkspaceName and StoryTitle are the desk's workspace and story by
	// name; empty when the agent holds no story. Merged is true when the
	// story it holds has merged. Taken is true when the story it holds has
	// been taken by its program, so the panel offers to take it back.
	WorkspaceName string
	StoryTitle    string
	Merged        bool
	Taken         bool
	// Lines is the first page of the story's kept work lines, oldest first:
	// the panel shows the newest at the bottom, and earlier lines load when
	// the panel scrolls up. Nil when the read refuses or there are none.
	Lines []board.WorkLine
	// Recent is the agent's newest kept work lines across every workspace's
	// open stories, oldest first — the snapshot a resting desk (one holding
	// no story, as after a restart) shows. A resting desk does not know its
	// workspace (the heartbeat that carries it lives in memory only), so the
	// read covers all of them. Nil when the read refuses or there are none,
	// like Lines.
	Recent []board.WorkLine
	// Instruction is what the held story carries as instructions: the open
	// ones and the latest outcome, for the panel to show. It stays empty
	// when the read refuses or the desk holds no story, like Lines.
	Instruction board.InstructionView
	// Dot is "live", "silent", "resting" or "never".
	Dot string
	// Chip is the desk's status word: "Waiting for your answer" when the
	// story it holds waits on an open question, "Paused" when it is on hold
	// for another reason, "Working" while lines arrive, "Silent" when it has
	// gone quiet on a story in progress, "Resting" otherwise.
	Chip string
	// LastHeard is "last heard …", or "not heard from yet".
	LastHeard string
	// Steps are the desk's stage steps with their outcomes derived from
	// the recent lines, the bar showing each finished stage's check or
	// cross and the stage on its elapsed time.
	Steps []step
	// LineMark is the desk's last line's kind when it is a "result" or
	// "failure" line — the card's last line carries the same check or
	// cross — and empty otherwise.
	LineMark string
	// Alarm is the alarm raised for this agent — an agent that has gone
	// silent on a story in progress — or nil when it has none.
	Alarm *live.Alarm
}

// shoulderLinesPage is the panel's page of lines: the first page the floor
// page embeds, and the page the panel fetches when it scrolls up. The script
// and the page keep the same number.
const shoulderLinesPage = 50

// silentAfter is how long an agent may be without a line before its dot
// goes amber: the line is green while lines arrive, and amber when the agent
// has gone silent for silentAfter.
const silentAfter = 2 * time.Minute

// stageSteps is the desk's steps in order; the last is reached when the
// story merges, not by a stage line.
var stageSteps = []string{"plan", "tests", "build", "check", "review", "pr", "merged"}

// floor renders the home page: a desk for every agent as it stands when the
// page loads.
func (s *site) floor(w http.ResponseWriter, r *http.Request) {
	states, err := s.board.AgentStates()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	names := make(map[string]string, len(all))
	for _, ws := range all {
		names[ws.Slug] = ws.Name
	}
	now := deskNow(r)
	// The alarms raised now, by the agent they were raised for.
	raised := s.alarms.List()
	alarmOf := make(map[[2]string]*live.Alarm, len(raised))
	for i := range raised {
		alarmOf[[2]string{raised[i].Actor, raised[i].AgentID}] = &raised[i]
	}
	// A held story is read once per workspace the agents hold stories in.
	stories := map[string]map[string]board.Story{}
	dsk := make([]desk, 0, len(states))
	for _, st := range states {
		d := desk{AgentState: st, WorkspaceName: names[st.Workspace]}
		if st.Story != "" {
			held, ok := stories[st.Workspace][st.Story]
			if !ok {
				if stories[st.Workspace] == nil {
					stories[st.Workspace] = map[string]board.Story{}
				}
				if s, err := s.board.Story(st.Workspace, st.Story); err == nil {
					held = s
				}
				stories[st.Workspace][st.Story] = held
			}
			if held.ID != "" {
				d.StoryTitle = held.Title
				d.Merged = held.Status == board.Merged || held.Status == board.Released
				d.Taken = held.TakenBy != ""
				// A taken story shows its instructions on the panel; a read
				// that refuses leaves the panel showing none.
				if d.Taken {
					if v, err := s.board.InstructionView(st.Workspace, st.Story); err == nil {
						d.Instruction = v
					}
				}
			} else {
				d.StoryTitle = st.Story
			}
		}
		// The panel's first page of lines, read as the API's stream route
		// reads it: newest first, then turned oldest first, newest at the
		// bottom. A read that refuses — a story gone, the board unavailable —
		// leaves the panel saying there are no lines: the page never fails
		// because of a desk's lines. A merged story's panel says it is done
		// and reads nothing.
		if st.Story != "" && !d.Merged {
			if ls, err := s.board.ReadWorkLinesPage(st.Workspace, st.Story, 0, shoulderLinesPage); err == nil {
				slices.Reverse(ls)
				d.Lines = ls
			}
		} else if st.Story == "" {
			// A resting desk shows its recent lines across the open stories
			// as a snapshot at load time, oldest first like Lines. A read
			// that refuses leaves it empty; the page never fails because of
			// a desk's lines.
			if ls, err := s.board.RecentLinesByAgent(st.Workspace, st.Actor, st.AgentID, shoulderLinesPage); err == nil {
				slices.Reverse(ls)
				d.Recent = ls
			}
		}
		d.Steps = stageStepsOf(st, d.Merged, d.Lines, now)
		// The card's last line carries the same check or cross: a result
		// line is a good ending, a failure line a bad one.
		if n := len(d.Lines); n > 0 {
			switch d.Lines[n-1].Kind {
			case "result":
				d.LineMark = "ok"
			case "failure":
				d.LineMark = "bad"
			}
		}
		d.Dot, d.LastHeard = dotState(st, d.Merged, now)
		d.Chip = chipLabel(st, d.Dot)
		if al, ok := alarmOf[[2]string{st.Actor, st.AgentID}]; ok {
			d.Alarm = al
		}
		dsk = append(dsk, d)
	}
	counts, waiting, err := s.floorCounts(dsk, all)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	waitingJSON, err := waitingListJSON(waiting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The idle alarms count too: they are alarms the floor shows, even
	// though they attach to no desk.
	counts.Alarms = len(raised) + len(s.idle.List())
	// The company feed's band: the notable events as the tracker words
	// them, with the workspace by name for the link — the slug when the
	// name is not known.
	listed := s.notables.List()
	feed := make([]feedRow, 0, len(listed))
	for _, nt := range listed {
		name := names[nt.Workspace]
		if name == "" {
			name = nt.Workspace
		}
		feed = append(feed, feedRow{Notable: nt, WorkspaceName: name})
	}
	// The company-wide conversation, as the panel shows it. A read that
	// refuses leaves the panel empty: the page never fails because of the
	// chat.
	chat, chatErr := s.board.Chat()
	if chatErr != nil {
		chat = nil
	}
	chatJSON, err := chatListJSON(chat)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The desks' truth for the page's change-triggered re-read, in the
	// feed's own shape: built from the desks the handler already read, so
	// the re-read never costs a second trip to the board.
	agents := make([]feedAgent, len(dsk))
	for i := range dsk {
		agents[i] = deskFeedAgent(dsk[i])
	}
	desksJSON, err := agentListJSON(agents)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "floor", page{
		Title:    "The floor",
		NavFloor: true,
		Data: floorData{
			Desks: dsk, Head: counts, Feed: feed, Chat: chat,
			ChatWaiting: s.chatWaiting(chat), Waiting: waiting,
			WaitingJSON: waitingJSON, ChatJSON: chatJSON, DesksJSON: desksJSON,
		},
	})
}

// floorData is what the floor template is given.
type floorData struct {
	Desks []desk
	Head  headerCounts
	// Feed is the company feed's band: the latest notable events across
	// the workspaces, newest first, as the tracker words them.
	Feed []feedRow
	// Chat is the company-wide conversation, oldest first, as the panel
	// shows it. ChatJSON is the same conversation for the panel's open
	// re-read, as JSON safe to place in the page's script tag.
	Chat     []board.ChatEntry
	ChatJSON template.JS
	// ChatWaiting is the panel's honest waiting note: a message waits and
	// no program that can answer the chat is connected. Empty otherwise.
	ChatWaiting string
	// Waiting is every story across the workspaces that waits on an open
	// question, oldest ask first; the banner above the desks shows the
	// count and the first. WaitingJSON is the same list for the live
	// re-read, as JSON safe to place in the page's script tag.
	Waiting     []waitingItem
	WaitingJSON template.JS
	// DesksJSON is every desk in the feed's agent shape, for the page's
	// change-triggered re-read: the script lifts it beside the header
	// counts and applies it to the desks only.
	DesksJSON template.JS
}

// waitingItem is one story that waits on you on the floor: the story by id
// and title, the workspace it waits in, the agent that asked, and the
// question with its options.
type waitingItem struct {
	WS         string   `json:"ws"`
	WSName     string   `json:"ws_name"`
	StoryID    string   `json:"story_id"`
	StoryTitle string   `json:"story_title"`
	AskedBy    string   `json:"asked_by"`
	QuestionID string   `json:"question_id"`
	Text       string   `json:"text"`
	Options    []string `json:"options"`

	// askedAt is when the question was asked, for the order alone. The
	// board keeps it as a string; the floor sorts by it, never shows it.
	askedAt time.Time
}

// waitingListJSON is the waiting list as JSON for the floor's live
// re-read: null when nothing waits. Go's json.Marshal already escapes <, >
// and & to \u003c and friends; the replace is belt-and-braces so a stored
// "<" can never close the payload's own script tag.
func waitingListJSON(list []waitingItem) (template.JS, error) {
	if list == nil {
		return "null", nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return template.JS(strings.ReplaceAll(string(b), "<", "\\u003c")), nil
}

// chatListJSON is the conversation as JSON for the panel's open re-read:
// null when nothing is kept. The escaping is waitingListJSON's, for the
// same reason: a stored "<" can never close the payload's own script tag.
func chatListJSON(list []board.ChatEntry) (template.JS, error) {
	if list == nil {
		return "null", nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return template.JS(strings.ReplaceAll(string(b), "<", "\\u003c")), nil
}

// cutOneLine is text as one line, cut to n characters with an ellipsis:
// runs of whitespace collapse to a single space, and a longer text keeps
// its first n characters and a "…".
func cutOneLine(s string, n int) string {
	fields := strings.Fields(s)
	one := strings.Join(fields, " ")
	runes := []rune(one)
	if len(runes) <= n {
		return one
	}
	return string(runes[:n]) + "…"
}

// chatWaitingNote is what the panel says while a message waits and no
// chat-capable program is connected.
const chatWaitingNote = "Nobody who answers the chat is connected — your message waits."

// chatWaiting is the panel's waiting note, computed when the page renders:
// the conversation holds a message no one has answered, and no program
// whose staff includes a chat-answering agent has a jobs connection open.
// A roster read that refuses leaves no program connected, so the note
// shows — the honest answer when the board cannot say otherwise.
func (s *site) chatWaiting(chat []board.ChatEntry) string {
	waiting := false
	for _, e := range chat {
		if !e.Answered {
			waiting = true
			break
		}
	}
	if !waiting {
		return ""
	}
	if staff, err := s.board.ProgramStaff(); err == nil {
		for _, p := range staff {
			for _, a := range p.Staff {
				if a.AnswersChat && s.programs != nil && s.programs.Connected(p.Actor) {
					return ""
				}
			}
		}
	}
	return chatWaitingNote
}

// feedRow is one notable event on the home page's band, with the workspace
// by name for its link.
type feedRow struct {
	live.Notable
	WorkspaceName string
}

// headerCounts are the numbers the floor's header shows: the agents at
// work, the stories in flight — in progress and in review — across the
// workspaces the page can read, what waits for the owner: open questions,
// phases holding proposed stories and proposed stories in no phase, and
// the alarms raised now.
type headerCounts struct {
	AtWork   int
	InFlight int
	Waiting  int
	Alarms   int
}

// floorCounts reads the header's counts from the board: at work from the
// desks as they stand, the rest from every workspace the page can read. A
// workspace whose reads refuse — one being joined into another — is left
// out of every count, and never fails the page. It returns the counts and
// the waiting list — the stories that wait on an open question — built
// from the same reads, oldest ask first.
func (s *site) floorCounts(desks []desk, all []board.Workspace) (headerCounts, []waitingItem, error) {
	c := headerCounts{}
	for _, d := range desks {
		if d.Dot == "live" {
			c.AtWork++
		}
	}
	var waiting []waitingItem
	inPhase := map[int]bool{}
	for _, ws := range all {
		w, err := s.board.Where(ws.Slug)
		var be *board.Error
		if errors.As(err, &be) && (be.Kind == board.NotFound || be.Kind == board.Conflict) {
			continue
		}
		if err != nil {
			return c, nil, err
		}
		c.InFlight += len(w.InProgress) + len(w.InReview)
		c.Waiting += len(w.Questions)
		for _, st := range w.Questions {
			waiting = append(waiting, waitingItem{
				WS:         ws.Slug,
				WSName:     ws.Name,
				StoryID:    st.ID,
				StoryTitle: st.Title,
				AskedBy:    st.Question.AskedBy,
				QuestionID: st.Question.ID,
				Text:       st.Question.Text,
				Options:    st.Question.Options,
				askedAt:    waitOf(st.Question.AskedAt),
			})
		}
		for _, st := range w.Proposed {
			if st.Phase > 0 {
				inPhase[st.Phase] = true
			} else {
				// A proposed story in no phase waits on its own.
				c.Waiting++
			}
		}
	}
	c.Waiting += len(inPhase)
	// The banner shows the first: the oldest ask, the desk's own order —
	// oldest first, ties by workspace then story id, so the first never
	// depends on the order the board read the workspaces in.
	slices.SortStableFunc(waiting, func(a, b waitingItem) int {
		if !a.askedAt.Equal(b.askedAt) {
			if a.askedAt.Before(b.askedAt) {
				return -1
			}
			return 1
		}
		if a.WS != b.WS {
			return strings.Compare(a.WS, b.WS)
		}
		return strings.Compare(a.StoryID, b.StoryID)
	})
	return c, waiting, nil
}

// dotState is the desk's dot and its last-heard words: the dot is green
// while lines arrive, amber when the agent has been silent for silentAfter,
// grey while it holds no story — none, or one that has finished — and
// "not heard from yet" until its first line since a restart. The held
// story's state rules over the age: on hold for an open question it is
// amber — waiting for the answer, not silent — and on hold for another
// reason it is grey — paused; neither depends on the clock. The age-based
// amber is for a story that is not on hold. A heartbeat's story is never
// empty once a line is kept, so "holds no story" is the finished story: the
// agent's last line is about a story that has merged or released. A story
// gone leaves the joined facts out, and the dot falls back to the
// heartbeat's age.
func dotState(st board.AgentState, merged bool, now time.Time) (string, string) {
	if st.At == "" {
		return "never", "Not heard from yet"
	}
	at, err := time.Parse(time.RFC3339, st.At)
	if err != nil {
		return "never", "Not heard from yet"
	}
	heard := "last heard " + heardAgo(now.Sub(at))
	if st.Story == "" || merged {
		return "resting", heard
	}
	if st.StoryStatus == board.OnHold {
		if st.QuestionOpen {
			return "silent", heard
		}
		return "resting", heard
	}
	if now.Sub(at) < silentAfter {
		return "live", heard
	}
	return "silent", heard
}

// heardAgo is how long ago, to the second.
func heardAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s ago"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	default:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	}
}

// stageStepsOf names the desk's seven steps and where the agent stands,
// and derives each finished stage's outcome from the story's recent work
// lines: "ok" with how long the stage took for a stage that ended with a
// result line, "bad" with the failure's reason for one that failed. A
// retried stage shows its latest outcome — an earlier try's outcome is
// history, and a later stage line for the same stage starts a new try
// whose outcome overwrites the earlier one. Lines naming a stage the bar
// does not know, and result or failure lines with no stage line before
// them, land nowhere. The stage the agent is on counts up from its own
// stage line when one is in the window.
func stageStepsOf(st board.AgentState, merged bool, lines []board.WorkLine, now time.Time) []step {
	cur := -1
	for i, name := range stageSteps {
		if name == st.Stage {
			cur = i
			break
		}
	}
	out := make([]step, len(stageSteps))
	for i, name := range stageSteps {
		s := step{Label: stepLabel(name)}
		switch {
		case name == "merged" && merged:
			s.State = "merged"
		case cur >= 0 && i < cur:
			s.State = "done"
		case name == st.Stage:
			s.State = "now"
		case name == "merged":
			// Reached with the story, never by a stage line.
		default:
			s.State = "todo"
		}
		out[i] = s
	}

	// The outcomes, from the recent lines: the latest stage line names the
	// stage the next result or failure belongs to.
	known := func(name string) bool {
		for _, n := range stageSteps {
			if n == name {
				return true
			}
		}
		return false
	}
	on := ""
	stageAt := map[string]time.Time{}
	hasAt := map[string]bool{}
	byLabel := make(map[string]step, len(out))
	for _, s := range out {
		byLabel[s.Label] = s
	}
	for _, l := range lines {
		at, atErr := time.Parse(time.RFC3339, l.At)
		switch l.Kind {
		case "stage":
			if known(l.Stage) {
				on = l.Stage
				// A new try of the stage: its outcome is history.
				delete(stageAt, l.Stage)
				delete(hasAt, l.Stage)
				if atErr == nil {
					stageAt[l.Stage], hasAt[l.Stage] = at, true
				}
				s := byLabel[stepLabel(l.Stage)]
				s.Outcome, s.Duration, s.Reason = "", "", ""
				byLabel[stepLabel(l.Stage)] = s
			}
		case "result", "failure":
			if on == "" || !known(on) {
				continue
			}
			s := byLabel[stepLabel(on)]
			if l.Kind == "result" {
				s.Outcome = "ok"
				s.Reason = ""
				if t, ok := stageAt[on]; ok && hasAt[on] {
					d := at.Sub(t)
					if d < 0 {
						d = 0
					}
					s.Duration = durText(d)
				} else {
					s.Duration = ""
				}
			} else {
				s.Outcome = "bad"
				s.Duration = ""
				s.Reason = l.Text
			}
			byLabel[stepLabel(on)] = s
		}
	}
	// The outcomes map keys steps by label; put them back in order, with
	// each outcome's hover: how long it took, or the failure's reason.
	for i := range out {
		s := byLabel[out[i].Label]
		switch s.Outcome {
		case "ok":
			if s.Duration != "" {
				s.Title = s.Label + " · done in " + s.Duration
			} else {
				s.Title = s.Label + " · done"
			}
		case "bad":
			s.Title = s.Label + " · " + s.Reason
		}
		out[i] = s
	}

	// The stage on counts up from its own stage line, when one is in the
	// window; the bar never fakes a start time.
	if st.Stage != "" {
		for i := range out {
			if out[i].State == "now" && stepLabel(st.Stage) == out[i].Label {
				if t, ok := stageAt[st.Stage]; ok && hasAt[st.Stage] && !t.After(now) {
					out[i].Since = t.Format(time.RFC3339)
					out[i].Elapsed = durText(now.Sub(t))
				}
			}
		}
	}
	return out
}

// durText is how long, in heardAgo's voice without the "ago".
func durText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	default:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
}

// step is one stage step on a desk.
type step struct {
	Label string `json:"label"`
	// State is "done", "now", "todo" or "merged".
	State string `json:"state"`
	// Outcome is "ok" or "bad" once the stage's lines say how it ended,
	// empty while the stage has no outcome in the recent window.
	Outcome string `json:"outcome,omitempty"`
	// Duration is how long an ok stage took; Reason is a bad stage's
	// failure text; Title is what the step shows on hover.
	Duration string `json:"duration,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Title    string `json:"title,omitempty"`
	// Since is the stage the agent is on's first line's time, and Elapsed
	// how long it has been on; both empty when no stage line is in the
	// window.
	Since   string `json:"since,omitempty"`
	Elapsed string `json:"elapsed,omitempty"`
}

func stepLabel(name string) string {
	if name == "pr" {
		return "PR"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// chipLabel is the desk's status chip: waiting for your answer when the
// story it holds waits on an open question, paused when it is on hold for
// another reason — neither of them the clock's doing — then working while
// lines arrive, silent when it has gone quiet on a story that is not on
// hold, and resting — the grey dot — otherwise.
func chipLabel(st board.AgentState, dot string) string {
	switch {
	case st.StoryStatus == board.OnHold && st.QuestionOpen:
		return "Waiting for your answer"
	case st.StoryStatus == board.OnHold:
		return "Paused"
	case dot == "live":
		return "Working"
	case dot == "silent":
		return "Silent"
	default:
		return "Resting"
	}
}

// stageTextOf is the desk's stage line: the stage it stands on, with the
// try it is on.
func stageTextOf(st board.AgentState, try int) string {
	var parts []string
	for _, name := range stageSteps {
		if name == st.Stage {
			parts = append(parts, stepLabel(name))
			break
		}
	}
	if try > 0 {
		parts = append(parts, "try "+strconv.Itoa(try))
	}
	return strings.Join(parts, " · ")
}

var colourHex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// agentColour is the agent's own colour as a CSS value, or "" when the
// roster gives none or one that is not a hex colour, so it can never reach
// the style attribute as anything else.
func agentColour(c string) string {
	if colourHex.MatchString(c) {
		return c
	}
	return ""
}

// initials are two letters for a desk: the first letters of an agent's
// first two name words, or, for a single-word name, its first two letters.
func initials(name string) string {
	words := strings.Fields(name)
	if len(words) == 0 {
		return ""
	}
	if len(words) == 1 {
		r := []rune(words[0])
		if len(r) > 2 {
			r = r[:2]
		}
		return strings.ToUpper(string(r))
	}
	if len(words) > 2 {
		words = words[:2]
	}
	var b strings.Builder
	for _, w := range words {
		if r := []rune(w); len(r) > 0 {
			b.WriteRune(r[0])
		}
	}
	return strings.ToUpper(b.String())
}
