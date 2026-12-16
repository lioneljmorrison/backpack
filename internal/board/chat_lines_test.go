package board_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// chatLineIn is one answer line as the program sends it: the agent that
// answers and what it says.
type chatLineIn struct {
	AgentID string `json:"agent_id"`
	Text    string `json:"text"`
}

// chatBody writes answer lines as the newline-delimited batch the board takes.
func chatBody(t *testing.T, lines ...chatLineIn) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, l := range lines {
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// chatAgent is a roster agent that answers chat.
func chatAgent(id string) board.Agent {
	return board.Agent{ID: id, Name: id, Role: "answerer", Model: "model", Colour: "#abcdef", AnswersChat: true}
}

func TestChatLinesClaimOnFirst(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	got := make(chan board.ChatEntry, 1)
	b.OnChat(func(e board.ChatEntry) { got <- e })

	lines, err := b.PostChatLines("prog-a", 1, chatBody(t,
		chatLineIn{"a1", "Building now"},
		chatLineIn{"a1", "Deployed, watching the logs"}))
	if err != nil {
		t.Fatalf("PostChatLines: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("kept %d lines, want 2", len(lines))
	}
	for i, l := range lines {
		if l.Seq != i+1 {
			t.Errorf("line %d has seq %d, want %d", i, l.Seq, i+1)
		}
		if l.AgentID != "a1" || l.Text == "" {
			t.Errorf("line %d is %+v", i, l)
		}
		if _, err := time.Parse(time.RFC3339, l.At); err != nil {
			t.Errorf("line %d has time %q: %v", i, l.At, err)
		}
	}
	// The first accepted batch claims the message for this program.
	res, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) RETURN m.claimed_by AS holder, m.claimed_at AS held`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Next() {
		t.Fatal("message 1 is gone")
	}
	r := res.Record()
	if v, _ := r.Get("holder"); v != "prog-a" {
		t.Errorf("message 1 is claimed by %v, want prog-a", v)
	}
	if v, _ := r.Get("held"); v == nil || v.(string) == "" {
		t.Errorf("message 1 has no claim time: %v", v)
	}
	// The kept lines read back on the message, in the batch's order.
	es := chatEntries(t, b)
	if len(es) != 1 || len(es[0].Lines) != 2 {
		t.Fatalf("the conversation carries %+v", es)
	}
	if es[0].Lines[0].Text != "Building now" || es[0].Lines[1].Text != "Deployed, watching the logs" {
		t.Errorf("kept lines are %+v", es[0].Lines)
	}
	if es[0].Answered {
		t.Error("an answered line batch marked the message answered")
	}
	// The accepted batch is published on the chat group, whole.
	select {
	case e := <-got:
		if e.Seq != 1 || len(e.Lines) != 2 {
			t.Fatalf("the hook saw %+v", e)
		}
	default:
		t.Fatal("the hook heard nothing")
	}
}

func TestChatLinesRefuseSecondProgram(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-b", []board.Agent{chatAgent("b1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "On it"})); err != nil {
		t.Fatal(err)
	}
	_, err := b.PostChatLines("prog-b", 1, chatBody(t, chatLineIn{"b1", "Mine is better"}))
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "prog-a") {
		t.Errorf("the refusal does not name the claimant: %v", err)
	}
	// The refused batch stored nothing and touched no claim.
	res, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) RETURN m.claimed_by AS holder`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Next() {
		t.Fatal("message 1 is gone")
	}
	if v, _ := res.Record().Get("holder"); v != "prog-a" {
		t.Errorf("the claim moved to %v", v)
	}
	es := chatEntries(t, b)
	if len(es[0].Lines) != 1 || es[0].Lines[0].Text != "On it" {
		t.Fatalf("the refused batch stored lines: %+v", es[0].Lines)
	}
}

func TestChatLinesSelfAlwaysAccepted(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	// A claim ten minutes old is still the program's own; its next line is
	// accepted and refreshes the claim to now.
	old := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	if _, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) SET m.claimed_by = 'prog-a', m.claimed_at = $old`,
		map[string]any{"old": old}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "Still on it"})); err != nil {
		t.Fatalf("the claimant's own line was refused: %v", err)
	}
	// And the claim now reads as taken moments ago.
	res, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) RETURN m.claimed_at AS held`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Next() {
		t.Fatal("message 1 is gone")
	}
	v, _ := res.Record().Get("held")
	held, ok := v.(string)
	if !ok {
		t.Fatalf("claim time is %v", v)
	}
	at, err := time.Parse(time.RFC3339, held)
	if err != nil {
		t.Fatalf("claim time %q: %v", held, err)
	}
	if !at.After(mustParse(t, old)) {
		t.Errorf("the claim was not refreshed: %s is not after %s", held, old)
	}
	// The program's own next batch is accepted again, straight away.
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "Nearly done"})); err != nil {
		t.Fatalf("the claimant's own next batch was refused: %v", err)
	}
}

func TestChatLinesStaleClaimTakeable(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-b", []board.Agent{chatAgent("b1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "Started"})); err != nil {
		t.Fatal(err)
	}
	// A program that died mid-answer: its claim goes stale after fifteen
	// minutes of silence.
	stale := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339)
	if _, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) SET m.claimed_at = $stale`,
		map[string]any{"stale": stale}, nil); err != nil {
		t.Fatal(err)
	}
	lines, err := b.PostChatLines("prog-b", 1, chatBody(t, chatLineIn{"b1", "Taking over"}))
	if err != nil {
		t.Fatalf("a stale claim was not takeable: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("kept %d lines, want 1", len(lines))
	}
	res, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) RETURN m.claimed_by AS holder`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Next() {
		t.Fatal("message 1 is gone")
	}
	if v, _ := res.Record().Get("holder"); v != "prog-b" {
		t.Errorf("the claim now reads %v, want prog-b", v)
	}
	// The dead program's partial lines stay.
	es := chatEntries(t, b)
	if len(es[0].Lines) != 2 || es[0].Lines[0].Text != "Started" || es[0].Lines[1].Text != "Taking over" {
		t.Fatalf("the lines are %+v", es[0].Lines)
	}
}

func TestChatLinesCapsAndSecrets(t *testing.T) {
	b, _ := chatBoard(t)
	b.SetTelegramToken(fakeTelegramToken) // the invented token from stream_test.go
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	// Secret shapes are cut from kept lines, as from work lines.
	lines, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1",
		"the key " + streamKey + " and Bearer " + streamSkKey + " and " + fakeTelegramToken + " end"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "the key  and Bearer  and  end"; lines[0].Text != want {
		t.Errorf("kept %q, want %q", lines[0].Text, want)
	}
	// A line over the limit is cut at a character boundary.
	kept, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", strings.Repeat("é", 2500)}))
	if err != nil {
		t.Fatal(err)
	}
	if got := kept[0].Text; len([]rune(got)) != board.MaxStreamLineText {
		t.Errorf("kept %d characters, want %d", len([]rune(got)), board.MaxStreamLineText)
	}
	// A batch over the limit is refused whole.
	var big []chatLineIn
	for range 140 {
		big = append(big, chatLineIn{"a1", strings.Repeat("x", 1900)})
	}
	_, err = b.PostChatLines("prog-a", 1, chatBody(t, big...))
	wantKind(t, err, board.TooLarge)
	// Bad shapes are refused, naming the line.
	for _, c := range []struct {
		name string
		body []byte
	}{
		{"an empty batch", chatBody(t)},
		{"a blank line", []byte("\n")},
		{"an unknown field", []byte(`{"agent_id":"a1","text":"hi","kind":"step"}` + "\n")},
		{"an empty agent_id", chatBody(t, chatLineIn{"", "hi"})},
		{"an agent off the roster", chatBody(t, chatLineIn{"nobody", "hi"})},
		{"empty text", chatBody(t, chatLineIn{"a1", ""})},
		{"two lines of text", chatBody(t, chatLineIn{"a1", "line\rbreak"})},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := b.PostChatLines("prog-a", 1, c.body)
			wantKind(t, err, board.Invalid)
		})
	}
	// None of the refusals stored a line or moved the claim.
	es := chatEntries(t, b)
	if len(es[0].Lines) != 2 {
		t.Fatalf("refusals stored lines: %+v", es[0].Lines)
	}
}

func TestChatLinesRequireChatRoster(t *testing.T) {
	b, _ := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	// A program with no roster at all cannot answer chat.
	_, err := b.PostChatLines("prog-none", 1, chatBody(t, chatLineIn{"x", "hi"}))
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "prog-none") {
		t.Errorf("the refusal does not name the program: %v", err)
	}
	// Neither can one whose roster answers no chat.
	if err := b.SetStaff("prog-b", []board.Agent{{ID: "b1", Name: "b1", Role: "r", Model: "m", Colour: "#abcdef"}}); err != nil {
		t.Fatal(err)
	}
	_, err = b.PostChatLines("prog-b", 1, chatBody(t, chatLineIn{"b1", "hi"}))
	wantKind(t, err, board.Conflict)
	if es := chatEntries(t, b); len(es[0].Lines) != 0 {
		t.Fatalf("a refused roster stored lines: %+v", es[0].Lines)
	}
}

func TestChatLinesAfterDoneRefused(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	// A message that is done can receive no more lines, whoever asks.
	if _, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) SET m.answered = true`, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "One more thing"}))
	wantKind(t, err, board.Conflict)
	// A message that never was is not found.
	_, err = b.PostChatLines("prog-a", 99, chatBody(t, chatLineIn{"a1", "hello?"}))
	wantKind(t, err, board.NotFound)
	if es := chatEntries(t, b); len(es[0].Lines) != 0 {
		t.Fatalf("a refused batch stored lines: %+v", es[0].Lines)
	}
}

// TestChatLinesTrimmedMessageTakesItsLines checks the conversation's cap: when
// an answered message with kept lines is trimmed past chatKeep, the lines go
// with it and no orphan is left in the graph.
func TestChatLinesTrimmedMessageTakesItsLines(t *testing.T) {
	b, g := chatBoard(t)
	// 201 answered messages, the three oldest carrying one line each. The
	// count(*) between the UNWINDs keeps each UNWIND running once.
	if _, err := g.Query(`
		CREATE (:ChatCounter {key: 'chat', next_seq: 202})
		WITH count(*) AS dummy
		UNWIND range(1, 201) AS seq
		CREATE (:ChatMessage {seq: seq, actor: 'prog', text: 'done', at: '2026-12-16T00:00:00Z', answered: true})
		WITH count(*) AS dummy
		UNWIND range(1, 3) AS seq
		MATCH (m:ChatMessage {seq: seq})
		CREATE (:ChatLine {seq: seq, msg: seq, agent_id: 'a1', text: 'answered', at: '2026-12-16T00:00:01Z'})-[:ANSWERS]->(m)`,
		nil, nil); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := b.ChatPost(actor, "And now?"); err != nil {
		t.Fatalf("ChatPost: %v", err)
	}
	// The post trims the oldest answered message (seq 1); its line goes too.
	res, err := g.Query(`MATCH (l:ChatLine) RETURN l.msg AS msg ORDER BY l.seq`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []int64
	for res.Next() {
		v, _ := res.Record().Get("msg")
		msgs = append(msgs, v.(int64))
	}
	if len(msgs) != 2 || msgs[0] != 2 || msgs[1] != 3 {
		t.Fatalf("kept lines of messages %v, want [2 3]", msgs)
	}
}

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
