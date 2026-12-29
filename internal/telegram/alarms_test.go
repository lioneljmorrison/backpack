package telegram

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Everything here is invented: the alarm is not a real agent's.

// silentWords is a silence alarm's words: they name the agent themselves.
const silentWords = "The Test Checker has gone quiet while checking the tests: nothing for over 2 minutes. Nothing for you to do unless it lasts."

// alarmOn adds a story and answers the alarm an agent's silence raises on it.
func alarmOn(t *testing.T, r *rig, title string) live.Alarm {
	t.Helper()
	st, err := r.b.AddStory("demo", "tester", board.NewStory{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return live.Alarm{Kind: live.AlarmKindSilent, Actor: "prog-a", AgentID: "agent-1",
		Workspace: "demo", Story: st.ID, Since: "2026-12-16T10:00:00Z",
		Text: silentWords}
}

func TestARaisedAlarmIsSentToTelegramOnce(t *testing.T) {
	r := newRig(t)
	al := alarmOn(t, r, "Fix the deploy script")
	r.s.AlarmRaised(al)
	eventually(t, "the alarm to be sent", func() bool { return len(r.f.of("sendMessage")) == 1 })
	b := r.f.of("sendMessage")[0].Body
	if b["chat_id"] != float64(testUser) ||
		b["text"] != "Fix the deploy script\n\n"+silentWords {
		t.Fatalf("message %v", b)
	}
	never(t, "sent twice", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

func TestAClearedAlarmEditsItsMessageToShowItCleared(t *testing.T) {
	r := newRig(t)
	al := alarmOn(t, r, "Fix the deploy script")
	r.s.AlarmRaised(al)
	eventually(t, "the alarm to be sent", func() bool { return len(r.f.of("sendMessage")) == 1 })
	r.s.AlarmCleared(al)
	eventually(t, "the message to be edited", func() bool { return len(r.f.of("editMessageText")) == 1 })
	e := r.f.of("editMessageText")[0].Body
	if e["chat_id"] != float64(testUser) || e["message_id"] == nil ||
		e["text"] != "Fix the deploy script\n\n"+silentWords+"\n\nCleared." {
		t.Fatalf("edit %v", e)
	}
	never(t, "edited twice", func() bool { return len(r.f.of("editMessageText")) > 1 })
}

func TestATelegramDownAlarmIsRetriedWithAGrowingWaitAndThePageIsNotHeldUp(t *testing.T) {
	r := newRig(t)
	r.s.firstWait, r.s.maxWait = 20*time.Millisecond, 200*time.Millisecond
	r.f.failNext("sendMessage", reply{500, "down"}, reply{502, "down"})
	al := alarmOn(t, r, "Fix the deploy script")
	start := time.Now()
	r.s.AlarmRaised(al)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("AlarmRaised held up the page for %v", elapsed)
	}
	eventually(t, "the alarm to be sent after retries", func() bool { return len(r.f.of("sendMessage")) == 3 })
	log := r.log.String()
	if !strings.Contains(log, "trying again in 20ms") || !strings.Contains(log, "trying again in 40ms") {
		t.Fatalf("log %q", log)
	}
	never(t, "sent again", func() bool { return len(r.f.of("sendMessage")) > 3 })
}

func TestAnAlarmClearedBeforeItWasSentIsNotSent(t *testing.T) {
	r := newRig(t)
	gate, release := make(chan struct{}), make(chan struct{})
	r.s.beforeSend = func() { close(gate); <-release }
	al := alarmOn(t, r, "Fix the deploy script")
	r.s.AlarmRaised(al)
	<-gate // the send is under way
	r.s.AlarmCleared(al)
	close(release)
	never(t, "sent after it cleared", func() bool { return len(r.f.of("sendMessage")) > 0 })
}

func TestWithTelegramOffAlarmsRaiseAndClearWithoutAWord(t *testing.T) {
	var s *Service // Telegram is switched off: the nil service does nothing
	s.AlarmRaised(live.Alarm{Kind: live.AlarmKindLoop, Actor: "prog-a", AgentID: "agent-1"})
	s.AlarmCleared(live.Alarm{Kind: live.AlarmKindLoop, Actor: "prog-a", AgentID: "agent-1"})
}

// idleOn answers the alarm a free source left idle raises: no story and no
// agent — the program and its source are all it has.
func idleOn(source string) live.Alarm {
	return live.Alarm{Kind: live.AlarmKindIdle, Actor: "prog-a", Source: source,
		Since: "2026-12-16T10:00:00Z", Text: "free for 5 minutes while work waits"}
}

// An idle alarm has no story, so its message is the program, its source and
// what is wrong — no title, and no story is read for one.
func TestAnIdleAlarmIsSentWithItsSourceAndNoTitle(t *testing.T) {
	r := newRig(t)
	r.s.AlarmRaised(idleOn("claude"))
	eventually(t, "the alarm to be sent", func() bool { return len(r.f.of("sendMessage")) == 1 })
	b := r.f.of("sendMessage")[0].Body
	if b["text"] != "prog-a/claude: free for 5 minutes while work waits" {
		t.Fatalf("message %v", b)
	}
	never(t, "sent twice", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

// Two idle sources of one program are two alarms: both messages are sent,
// and clearing one edits its own message alone. The two sends race — each
// alarm's send runs in its own goroutine — and the fake stamps message ids
// by arrival order, so which alarm carries which id is not decided here:
// the test reads claude's alarm's own id from the service and asserts its
// message is the one edited.
func TestTwoIdleSourcesOfOneProgramAreTwoAlarms(t *testing.T) {
	r := newRig(t)
	r.s.AlarmRaised(idleOn("claude"))
	r.s.AlarmRaised(idleOn("codex"))
	eventually(t, "both alarms to be sent", func() bool { return len(r.f.of("sendMessage")) == 2 })
	// Claude's message number, as the service recorded it once the send
	// landed — whichever number the fake gave it.
	claudeID := int64(0)
	eventually(t, "claude's alarm to carry its message number", func() bool {
		r.s.mu.Lock()
		defer r.s.mu.Unlock()
		st, ok := r.s.alarms[alarmKey{live.AlarmKindIdle, "prog-a", "", "claude"}]
		if !ok || st.msgID == 0 {
			return false
		}
		claudeID = st.msgID
		return true
	})
	r.s.AlarmCleared(idleOn("claude"))
	eventually(t, "claude's message to be edited", func() bool { return len(r.f.of("editMessageText")) == 1 })
	e := r.f.of("editMessageText")[0].Body
	if e["message_id"] != float64(claudeID) {
		t.Fatalf("edited message_id %v, want claude's own message %d", e["message_id"], claudeID)
	}
	never(t, "codex's message edited", func() bool { return len(r.f.of("editMessageText")) > 1 })
}

// The other alarms' words do not name the agent, so their message does.
func TestAnAlarmThatDoesNotNameItsAgentIsSentWithIt(t *testing.T) {
	r := newRig(t)
	al := alarmOn(t, r, "Fix the deploy script")
	al.Kind, al.Text = live.AlarmKindLoop, "try 3 at build"
	r.s.AlarmRaised(al)
	eventually(t, "the alarm to be sent", func() bool { return len(r.f.of("sendMessage")) == 1 })
	if text := r.f.of("sendMessage")[0].Body["text"]; text != "Fix the deploy script\n\nprog-a/agent-1: try 3 at build" {
		t.Fatalf("message %v", text)
	}
}
