package web

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// alarmList is the list the header's alarm count opens, as the page renders
// it.
func alarmList(t *testing.T, page string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, "<ul data-alarm-list>")
	list, _, closed := strings.Cut(rest, "</ul>")
	if !ok || !closed {
		t.Fatalf("the page has no alarm list; body %s", page)
	}
	return list
}

// alarmButton is the header's count as a button, its opening tag only.
func alarmButton(t *testing.T, page string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `<button type="button" class="alarm-toggle"`)
	tag, _, closed := strings.Cut(rest, ">")
	if !ok || !closed {
		t.Fatalf("the header's count is no button; body %s", page)
	}
	return tag
}

// postLoop raises a1's or a2's loop alarm on a story at once: the third try
// at one stage.
func postLoop(t *testing.T, b *board.Board, agent, id string) {
	t.Helper()
	line := strings.Replace(stageLineJSON(3), `"a1"`, `"`+agent+`"`, 1)
	if err := b.PostWorkLines("demo", "prog", id, []byte(line+"\n")); err != nil {
		t.Fatal(err)
	}
}

// With no alarm the count reads "0 alarms", cannot be pressed and lists
// nothing.
func TestTheFloorWithNoAlarmHasAPlainCount(t *testing.T) {
	h, _ := alarmSite(t, time.Hour)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<strong class="n-alarm">0</strong> <span class="alarm-word">alarms</span>`) {
		t.Fatalf("the count does not read 0 alarms; body %s", page)
	}
	if !strings.Contains(alarmButton(t, page), "disabled") {
		t.Fatal("a count of no alarms can be pressed")
	}
	if list := alarmList(t, page); strings.Contains(list, "<li") {
		t.Fatalf("no alarm, but the list holds %s", list)
	}
}

// One alarm reads "1 alarm" and can be pressed; its item says who, what and
// where, with a link to the story.
func TestTheFloorListsOneAlarmWithItsStory(t *testing.T) {
	h, b := alarmSite(t, time.Hour)
	id := heldStoryIn(t, b, "demo", "Looping")
	postLoop(t, b, "a1", id)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<strong class="n-alarm">1</strong> <span class="alarm-word">alarm</span>`) {
		t.Fatalf("the count does not read 1 alarm; body %s", page)
	}
	if strings.Contains(alarmButton(t, page), "disabled") {
		t.Fatal("the count of one alarm cannot be pressed")
	}
	list := alarmList(t, page)
	for _, want := range []string{"Alice", "try 3 at build", `href="/w/demo/stories/` + id + `"`, id + " Looping", "Demo"} {
		if !strings.Contains(list, want) {
			t.Fatalf("the list lacks %q: %s", want, list)
		}
	}
}

// Two alarms read "2 alarms" and both are listed.
func TestTheFloorListsEveryAlarm(t *testing.T) {
	h, b := alarmSite(t, time.Hour)
	first := heldStoryIn(t, b, "demo", "First")
	second := heldStoryIn(t, b, "demo", "Second")
	postLoop(t, b, "a1", first)
	postLoop(t, b, "a2", second)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<strong class="n-alarm">2</strong> <span class="alarm-word">alarms</span>`) {
		t.Fatalf("the count does not read 2 alarms; body %s", page)
	}
	list := alarmList(t, page)
	if n := strings.Count(list, "<li"); n != 2 {
		t.Fatalf("the list holds %d items, want 2: %s", n, list)
	}
	for _, want := range []string{"Alice", "Bob", first + " First", second + " Second"} {
		if !strings.Contains(list, want) {
			t.Fatalf("the list lacks %q: %s", want, list)
		}
	}
}

// A source left idle is listed with a link to the services page.
func TestTheFloorListsAnIdleSourceWithItsService(t *testing.T) {
	h, b := alarmSite(t, alarmSilence)
	if err := b.SetSources("prog", []board.Source{
		{Name: "claude", State: "open", Free: true, Agents: []string{"a1", "a2"}},
	}); err != nil {
		t.Fatal(err)
	}
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Waiting"}))
	time.Sleep(3 * alarmSilence)
	list := alarmList(t, get(h, "/", "bp_good").Body.String())
	for _, want := range []string{"claude", "free for 5 minutes while work waits", `href="/services?runner=prog&amp;service=claude"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the list lacks %q: %s", want, list)
		}
	}
}

// A paused program counts as an alarm, so it is listed, leading to the
// banner that says what to do.
func TestTheFloorListsAPausedProgram(t *testing.T) {
	h, b := alarmSite(t, time.Hour)
	if err := b.SetPause("prog", []board.PauseProblem{{Text: "The build tool is not signed in", Fix: "Sign it in"}}); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	list := alarmList(t, page)
	for _, want := range []string{"prog", "The build tool is not signed in", `href="#paused"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the list lacks %q: %s", want, list)
		}
	}
	if !strings.Contains(page, `id="paused"`) {
		t.Fatal("nothing on the page answers the list's link to the paused program")
	}
}

// An alarm whose story or service is gone is still listed, without a link.
func TestAnAlarmWithoutItsStoryOrServiceHasNoLink(t *testing.T) {
	items := alarmItems(
		[]live.Alarm{{Kind: live.AlarmKindLoop, Actor: "prog", AgentID: "gone", Workspace: "demo", Story: "S-9", Text: "try 3 at build"}},
		[]live.Alarm{{Kind: live.AlarmKindIdle, Actor: "prog", Source: "dropped", Text: "free for 5 minutes while work waits"}},
		nil, nil,
		func(ws, id string) (board.Story, string, bool) { return board.Story{}, "", false },
		nil,
	)
	if len(items) != 2 {
		t.Fatalf("%d items, want 2: %+v", len(items), items)
	}
	for _, it := range items {
		if it.Href != "" {
			t.Fatalf("an item links to what is gone: %+v", it)
		}
	}
	if items[0].Who != "gone" || items[0].Where != "S-9" || items[0].Text != "is on try 3 at build" {
		t.Fatalf("the story's alarm reads %+v", items[0])
	}
}

// Each agent alarm reads as a sentence that names the agent once: the silence
// alarm's own words name it already, the others are given what they lack.
func TestAnAgentAlarmNamesItsAgentOnce(t *testing.T) {
	for _, tc := range []struct{ kind, text, want string }{
		{live.AlarmKindSilent, "The Alice has gone quiet while working on S-1.", "The Alice has gone quiet while working on S-1."},
		{live.AlarmKindLoop, "try 3 at build", "Alice is on try 3 at build"},
		{live.AlarmKindLoop, "same failure 3 times in a row", "Alice has hit the same failure 3 times in a row"},
		{live.AlarmKindOverrun, "build running more than 3 times its usual length", "Alice — build running more than 3 times its usual length"},
	} {
		items := alarmItems(
			[]live.Alarm{{Kind: tc.kind, Actor: "prog", AgentID: "a1", Text: tc.text}}, nil, nil,
			map[[2]string]string{{"prog", "a1"}: "Alice"},
			func(ws, id string) (board.Story, string, bool) { return board.Story{}, "", false }, nil)
		if got := strings.TrimSpace(items[0].Who + " " + items[0].Text); got != tc.want {
			t.Errorf("%s alarm reads %q, want %q", tc.kind, got, tc.want)
		}
	}
}

// The silence alarm is listed with its own words and a link to the story.
func TestTheFloorListsTheSilenceAlarm(t *testing.T) {
	h, b := alarmSite(t, alarmSilence)
	id := raiseAlarm(t, b)
	list := alarmList(t, get(h, "/", "bp_good").Body.String())
	if strings.Count(list, "Alice") != 1 {
		t.Fatalf("the list does not name the agent once: %s", list)
	}
	for _, want := range []string{"The Alice has gone quiet while working on " + id, `href="/w/demo/stories/` + id + `"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("the list lacks %q: %s", want, list)
		}
	}
}
