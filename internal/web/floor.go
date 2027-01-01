package web

import (
	"encoding/json"
	"fmt"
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
	// name; empty when the agent's heartbeat names no story. Merged is true when the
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
	// open stories, oldest first — the snapshot a resting desk shows (see
	// onStory). After a restart a desk does not know its workspace (the
	// heartbeat that carries it lives in memory only), so the read covers
	// all of them. Nil when the read refuses or there are none,
	// like Lines.
	Recent []board.WorkLine
	// Instruction is what the held story carries as instructions: the open
	// ones and the latest outcome, for the panel to show. It stays empty
	// when the read refuses or the desk holds no story, like Lines.
	Instruction board.InstructionView
	// On is true while the desk shows its story (see onStory).
	On bool
	// Dot is "live", "silent", "resting" or "never".
	Dot string
	// Chip is the desk's status word: "Waiting for your answer" when the
	// story it shows waits on an open question, "Paused" when it is on hold
	// for another reason, "Working" while lines arrive, "Silent" when a job
	// has gone quiet, "Free" otherwise.
	Chip string
	// Job is what the agent is doing, with the try when over one, and Since
	// when the job began — empty when the board cannot know, or nothing is
	// running — with Elapsed the time on it so far.
	Job     string
	Since   string
	Elapsed string
	// Quiet says how long a silent job has said nothing, and is empty
	// otherwise. LastJob says what a resting agent did last, once its job
	// has ended.
	Quiet   string
	LastJob string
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
		d.On = onStory(st, d.Merged)
		// The panel's first page of lines, read as the API's stream route
		// reads it: newest first, then turned oldest first, newest at the
		// bottom. A read that refuses — a story gone, the board unavailable —
		// leaves the panel saying there are no lines: the page never fails
		// because of a desk's lines.
		if d.On {
			if ls, err := s.board.ReadWorkLinesPage(st.Workspace, st.Story, 0, shoulderLinesPage); err == nil {
				slices.Reverse(ls)
				d.Lines = ls
			}
		} else {
			// A resting desk shows its recent lines across the open stories
			// as a snapshot at load time, oldest first like Lines. A read
			// that refuses leaves it empty; the page never fails because of
			// a desk's lines.
			if ls, err := s.board.RecentLinesByAgent("", st.Actor, st.AgentID, shoulderLinesPage); err == nil {
				slices.Reverse(ls)
				d.Recent = ls
			}
		}
		d.Dot = dotState(st, d.Merged, now)
		d.Chip = chipLabel(st, d.Dot, d.On)
		if d.On {
			d.Job = jobText(st)
			if at, err := time.Parse(time.RFC3339, st.JobStart); err == nil && (d.Dot == "live" || d.Dot == "silent" && st.StoryStatus != board.OnHold) {
				d.Since, d.Elapsed = st.JobStart, spanText(now.Sub(at))
			}
		}
		d.Quiet = quietText(st, d.Dot, now)
		d.LastJob = lastJobText(st, d.On)
		if al, ok := alarmOf[[2]string{st.Actor, st.AgentID}]; ok {
			d.Alarm = al
		}
		dsk = append(dsk, d)
	}
	open, err := s.openWorkspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts, waiting := floorCounts(dsk, open)
	runs, err := s.runs(open, now, actor(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A question a run's panel puts is not said again in the banner, which
	// is told of nothing, not of an empty list, when none is left.
	waiting = slices.DeleteFunc(waiting, func(it waitingItem) bool {
		return slices.ContainsFunc(runs.Panels, func(v runView) bool { return v.WS == it.WS && v.ID == it.StoryID })
	})
	if len(waiting) == 0 {
		waiting = nil
	}
	waitingJSON, err := waitingListJSON(waiting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The idle alarms count too: they are alarms the floor shows, even
	// though they attach to no desk; so do the programs that are paused.
	paused, err := s.paused()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards, err := s.serviceCards(now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attention := 0
	services := map[[2]string]bool{}
	for _, c := range cards {
		services[[2]string{c.Actor, c.Name}] = true
		if c.needsAttention() {
			attention++
		}
	}
	agentNames := make(map[[2]string]string, len(states))
	for _, st := range states {
		agentNames[[2]string{st.Actor, st.AgentID}] = st.Name
	}
	alarms := alarmItems(raised, s.idle.List(), paused, agentNames, func(ws, id string) (board.Story, string, bool) {
		st, err := s.board.Story(ws, id)
		return st, names[ws], err == nil && st.ID != "" // a story that cannot be read is listed without a link
	}, services)
	counts.Alarms = len(alarms)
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
			Paused: paused, Alarms: alarms, Desks: dsk, Attention: attention, ServicesHref: attentionURL(cards), Head: counts, Chat: chat, Runs: runs,
			ChatWaiting: s.chatWaiting(chat), Waiting: waiting,
			WaitingJSON: waitingJSON, ChatJSON: chatJSON, DesksJSON: desksJSON,
		},
	})
}

// floorData is what the floor template is given.
type floorData struct {
	// Runs is the panel of every story a program is working.
	Runs runsView
	// Paused is every program that says it cannot work, by name.
	Paused []pausedProgram
	// Alarms is the list the header's alarm count opens, one item per alarm.
	Alarms []alarmItem
	Desks  []desk
	Head   headerCounts
	// Attention is how many services need the person or can't be reached, and
	// ServicesHref the Services page of a runner that has one, if any does.
	Attention    int
	ServicesHref string
	// Chat is the company-wide conversation, oldest first, as the panel
	// shows it. ChatJSON is the same conversation for the panel's open
	// re-read, as JSON safe to place in the page's script tag.
	Chat     []board.ChatEntry
	ChatJSON template.JS
	// ChatWaiting is the panel's honest waiting note: a message waits and
	// no program that can answer the chat is connected. Empty otherwise.
	ChatWaiting string
	// Waiting is every story across the workspaces that waits on an open
	// question, the one holding up the most stories first, then the oldest
	// ask; the banner above the desks shows the count and the first few.
	// WaitingJSON is the same list for the live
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
	// Behind says how many stories wait for this one, empty when none does.
	Behind string `json:"behind"`

	// behind is that number, for the order alone.
	behind int
	// askedAt is when the question was asked, for the order alone. The
	// board keeps it as a string; the floor sorts by it, never shows it.
	askedAt time.Time
}

// waitingShown is how many waiting stories the banner shows; floor.js has the
// same number. The rest are counted and are on the desk.
const waitingShown = 3

func behindText(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 story waits behind it"
	}
	return fmt.Sprintf("%d stories wait behind it", n)
}

// WaitingTop is the waiting stories the banner shows.
func (d floorData) WaitingTop() []waitingItem { return d.Waiting[:min(len(d.Waiting), waitingShown)] }

// WaitingMore is how many more wait than the banner shows.
func (d floorData) WaitingMore() int { return len(d.Waiting) - len(d.WaitingTop()) }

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

// feedRow is one notable event on the activity page's list, with the
// workspace by name for its link.
type feedRow struct {
	live.Notable
	WorkspaceName string
}

// headerCounts are the numbers the floor's header shows: the agents at
// work, the proposals that wait for approval — phases holding proposed
// stories and proposed stories in no phase — and the alarms raised now.
type headerCounts struct {
	AtWork  int
	Waiting int
	Alarms  int
}

// floorCounts counts the header's numbers: at work from the desks as they
// stand, the rest from every workspace the page can read. It returns the
// counts and the waiting list — the stories that wait on an open question —
// built from the same reads, the one holding up the most stories first.
func floorCounts(desks []desk, open []openWorkspace) (headerCounts, []waitingItem) {
	c := headerCounts{}
	for _, d := range desks {
		if d.Dot == "live" {
			c.AtWork++
		}
	}
	var waiting []waitingItem
	inPhase := map[int]bool{}
	for _, ws := range open {
		w := ws.where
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
				Behind:     behindText(w.Behind[st.ID]),
				behind:     w.Behind[st.ID],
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
	// The question holding up the most stories comes first, then the desk's
	// own order: oldest first, ties by workspace then story id, so the order
	// never depends on the one the board read the workspaces in.
	slices.SortStableFunc(waiting, func(a, b waitingItem) int {
		if a.behind != b.behind {
			return b.behind - a.behind
		}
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
	return c, waiting
}

// onStory says whether the desk shows the agent's story: only while it is
// working on it. A desk lets go of a story that has merged, released or
// closed, or gone back to where no program can post for it, and of one whose
// job has ended — except the desk of the agent that asked the question the
// story waits on.
func onStory(st board.AgentState, merged bool) bool {
	if st.At == "" || st.Story == "" || merged {
		return false
	}
	switch st.StoryStatus {
	case board.Backlog, board.Proposed, board.Closed:
		return false
	}
	return !st.Ended || st.Asked && st.StoryStatus == board.OnHold
}

// dotState is the desk's dot: green while lines arrive, amber when a running
// job has said nothing for silentAfter, grey while the desk shows no story,
// and "never" until the agent's first line since a restart. The held story's
// state rules over the age: on hold for an open question it is amber —
// waiting for the answer, not silent — and on hold for another reason it is
// grey — paused; neither depends on the clock. A story gone leaves the joined
// facts out, and the dot falls back to the heartbeat's age.
func dotState(st board.AgentState, merged bool, now time.Time) string {
	at, err := time.Parse(time.RFC3339, st.At)
	switch {
	case err != nil:
		return "never"
	case !onStory(st, merged):
		return "resting"
	case st.StoryStatus == board.OnHold && st.QuestionOpen:
		return "silent"
	case st.StoryStatus == board.OnHold:
		return "resting"
	case now.Sub(at) < silentAfter:
		return "live"
	}
	return "silent"
}

// jobText is the job a desk shows, as it stands: what the agent is doing,
// or the piece of the build, and the try when it is not the first.
func jobText(st board.AgentState) string {
	job := st.Job
	if job == "" {
		job = "working on the story"
	}
	text := strings.ToUpper(job[:1]) + job[1:]
	if st.Piece != "" {
		text = st.Piece
	}
	if st.Try > 1 {
		text += " · try " + strconv.Itoa(st.Try)
	}
	return text
}

// quietText says how long a silent job has said nothing: empty while lines
// arrive, and on a story on hold, which is waiting, not quiet.
func quietText(st board.AgentState, dot string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, st.At)
	if err != nil || dot != "silent" || st.StoryStatus == board.OnHold {
		return ""
	}
	return "Nothing heard for " + spanText(now.Sub(at))
}

// lastJobText is the small line a resting desk keeps once its job has ended:
// what it did, on which story, how it ended, how long it took and when (UTC,
// as the pages' other times). A start the board does not know leaves the
// length out.
func lastJobText(st board.AgentState, on bool) string {
	end, err := time.Parse(time.RFC3339, st.JobEnd)
	if on || !st.Ended || st.Story == "" || err != nil {
		return ""
	}
	text := "Last: " + board.JobDone(st.Job) + " " + st.Story
	if st.Refused {
		text = "Last: refused the tests for " + st.Story
	}
	if st.Failed {
		job := st.Job
		if job == "" {
			job = "working"
		}
		text = "Last: failed while " + job + " on " + st.Story
	}
	if start, err := time.Parse(time.RFC3339, st.JobStart); err == nil {
		text += ", " + spanText(end.Sub(start))
	}
	text += ", at " + end.UTC().Format("15:04")
	if st.Failed {
		text += ". The reason is on the story"
	}
	return text
}

// lastJobParts is a desk's last-job line cut around the time it names, so the
// page can carry that instant: Before, Ended and After read as LastJob does.
type lastJobParts struct {
	Before, After string
	Ended         *stamp
}

func (d desk) LastJobParts() lastJobParts {
	if end, err := time.Parse(time.RFC3339, d.JobEnd); err == nil {
		ended := hmStamp(end)
		if i := strings.LastIndex(d.LastJob, ", at "+ended.Text); i >= 0 {
			i += len(", at ")
			return lastJobParts{Before: d.LastJob[:i], Ended: ended, After: d.LastJob[i+len(ended.Text):]}
		}
	}
	return lastJobParts{Before: d.LastJob}
}

// spanText is how long, as a desk says it: seconds under a minute, minutes
// under an hour, hours and minutes over it.
func spanText(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + " s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " min"
	}
	return strconv.Itoa(int(d.Hours())) + " h " + strconv.Itoa(int(d.Minutes())%60) + " min"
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

// chipLabel is the desk's status chip: waiting for your answer when the
// story it shows waits on an open question, paused when it is on hold for
// another reason — neither of them the clock's doing — then working while
// lines arrive, silent when a job has gone quiet, and free — the grey dot
// — otherwise.
func chipLabel(st board.AgentState, dot string, on bool) string {
	switch {
	case on && st.StoryStatus == board.OnHold && st.QuestionOpen:
		return "Waiting for your answer"
	case on && st.StoryStatus == board.OnHold:
		return "Paused"
	case dot == "live":
		return "Working"
	case dot == "silent":
		return "Silent"
	default:
		return "Free"
	}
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
