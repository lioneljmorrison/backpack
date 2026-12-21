package board_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// streamBoard is a board with workspace "demo", a files directory, a staff
// roster for "prog" (agents "a1" and "a2") and one story, "S-1", that "prog"
// holds. It answers the board, the files directory and the story's id.
func streamBoard(t *testing.T) (*board.Board, string, string) {
	t.Helper()
	b := newWorkspace(t)
	dir := withFiles(t, b)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}, {ID: "a2", Name: "Bob", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	s := marked(t, b, "Stream")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	return b, dir, s.ID
}

const streamGood = `{"agent_id":"a1","kind":"step","text":"Read the plan"}`

// streamLines answers the kept lines of a story, failing the test on error.
func streamLines(t *testing.T, b *board.Board, id string) []board.WorkLine {
	t.Helper()
	ls, err := b.ReadWorkLines("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func TestAProgramPostsAWholeBatchForAStoryItHolds(t *testing.T) {
	b, _, id := streamBoard(t)
	body := streamGood + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("kept %d lines, want 2", len(ls))
	}
	if l := ls[0]; l.AgentID != "a1" || l.Kind != "step" || l.Text != "Read the plan" ||
		l.Stage != "" || l.Try != 0 || l.Actor != "prog" {
		t.Fatalf("first line %+v", l)
	}
	if _, err := time.Parse(time.RFC3339, ls[0].At); err != nil {
		t.Fatalf("first line at %q: %v", ls[0].At, err)
	}
	if l := ls[1]; l.AgentID != "a2" || l.Kind != "stage" || l.Text != "Running the tests" ||
		l.Stage != "tests" || l.Try != 2 || l.Actor != "prog" {
		t.Fatalf("second line %+v", l)
	}
}

func TestAStoryAProgramSentToReviewStillTakesLines(t *testing.T) {
	b, _, id := streamBoard(t)
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if ls := streamLines(t, b, id); len(ls) != 1 {
		t.Fatalf("kept %d lines, want 1", len(ls))
	}
}

func TestABatchOverTheLimitIsTooLarge(t *testing.T) {
	b, _, id := streamBoard(t)
	err := b.PostWorkLines("demo", "prog", id, []byte(strings.Repeat("a", board.MaxStreamBatch+1)))
	wantKind(t, err, board.TooLarge)
}

func TestABadLineRefusesTheWholeBatchAndKeepsNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want string // what the refusal must name
	}{
		{"a line that is not JSON", streamGood + "\n{oops", "line 2"},
		{"an unknown field", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","extra":1}`, "extra"},
		{"a kind that is not one", streamGood + "\n" + `{"agent_id":"a1","kind":"walk","text":"ok"}`, "kind"},
		{"an empty text", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":""}`, "text"},
		{"a missing text", streamGood + "\n" + `{"agent_id":"a1","kind":"step"}`, "text"},
		{"a text of two lines", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"one\ntwo"}`, "text"},
		{"an agent not on the staff", streamGood + "\n" + `{"agent_id":"nobody","kind":"step","text":"ok"}`, "agent_id"},
		{"an empty agent", streamGood + "\n" + `{"agent_id":"","kind":"step","text":"ok"}`, "agent_id"},
		{"a stage line without a stage", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","try":1}`, "stage"},
		{"a stage line with a stage that is not one", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"napping","try":1}`, "stage"},
		{"a stage line without a try", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"tests"}`, "try"},
		{"a stage line with a try under one", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"tests","try":0}`, "try"},
		{"a stage on another line", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","stage":"tests"}`, "stage"},
		{"a try on another line", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","try":1}`, "try"},
		{"an empty line", streamGood + "\n\n" + streamGood, "line 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			err := b.PostWorkLines("demo", "prog", id, []byte(c.body))
			wantKind(t, err, board.Invalid)
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal %q does not name %q", err, c.want)
			}
			if ls := streamLines(t, b, id); len(ls) != 0 {
				t.Fatalf("kept %d lines from a refused batch, want none", len(ls))
			}
		})
	}
}

func TestAnEmptyBatchIsRefused(t *testing.T) {
	b, _, id := streamBoard(t)
	for _, body := range []string{"", "\n", "\n\n"} {
		err := b.PostWorkLines("demo", "prog", id, []byte(body))
		wantKind(t, err, board.Invalid)
	}
}

func TestARefusalNeverEchoesTheLinesText(t *testing.T) {
	b, _, id := streamBoard(t)
	const marker = "CONFIDENTIAL-MARKER-9f3"
	body := streamGood + "\n" + `{"agent_id":"nobody","kind":"step","text":"` + marker + `"}`
	err := b.PostWorkLines("demo", "prog", id, []byte(body))
	wantKind(t, err, board.Invalid)
	if strings.Contains(err.Error(), marker) {
		t.Fatalf("refusal %q echoes the text", err)
	}
}

func TestTheRefusalsComeInOrder(t *testing.T) {
	b, _, id := streamBoard(t)
	other := addStory(t, b, board.NewStory{Title: "Other"})
	bad := []byte("{oops")
	for _, c := range []struct {
		name      string
		ws, story string
		want      board.Kind
	}{
		{"an unknown workspace comes first", "nope", id, board.NotFound},
		{"an unknown story comes first", "demo", "S-99", board.NotFound},
		{"a story the program does not hold comes before the batch", "demo", other.ID, board.Conflict},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := b.PostWorkLines(c.ws, "prog", c.story, bad)
			wantKind(t, err, c.want)
		})
	}
}

func TestTwoBatchesAtOnceAreBothKeptWhole(t *testing.T) {
	b, _, id := streamBoard(t)
	const workers, each = 8, 5
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var sb strings.Builder
			for j := range each {
				fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"worker-%d line-%d"}`+"\n", i, j)
			}
			errs[i] = b.PostWorkLines("demo", "prog", id, []byte(sb.String()))
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	ls := streamLines(t, b, id)
	if len(ls) != workers*each {
		t.Fatalf("kept %d lines, want %d", len(ls), workers*each)
	}
	for i := range workers {
		first, last := -1, -1
		for k, l := range ls {
			if strings.HasPrefix(l.Text, fmt.Sprintf("worker-%d ", i)) {
				if first < 0 {
					first = k
				}
				last = k
			}
		}
		if first < 0 || last-first != each-1 {
			t.Fatalf("worker %d's %d lines are not kept whole at %d..%d", i, each, first, last)
		}
	}
}

// tornEnd appends bytes that a write left half-written, with no newline, to
// the story's work-lines file (its record beside it is left alone).
func tornEnd(t *testing.T, dir string, data string) {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "stream-") {
			name = e.Name()
		}
	}
	if name == "" {
		t.Fatal("no work-lines file in the files directory")
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }() // test-only: the bytes below are what matter
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
}

func TestATornLastLineIsSkippedWhenLinesAreRead(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n"+streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	tornEnd(t, dir, `{"agent_id": "a1", "kin`)
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("read %d lines, want the 2 whole ones", len(ls))
	}
}

func TestABatchAfterATornLineIsKeptWhole(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	tornEnd(t, dir, `{"agent_id": "a1", "kin`)
	after := `{"agent_id":"a1","kind":"result","text":"Done"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(after)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("read %d lines, want 2: the torn one skipped and the new batch whole", len(ls))
	}
	if ls[1].Text != "Done" {
		t.Fatalf("second line %+v", ls[1])
	}
}

func TestAPostFailsWhenTheLinesCannotBeWritten(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err == nil {
		t.Fatal("a write that failed was answered as kept")
	}
}

// --- S-123: secrets are cut from work lines before they are kept ---

// fakeTelegramToken is an invented token in the shape of a real one (it has
// the colon a Telegram bot token has). It is never a real secret.
const fakeTelegramToken = "123456789:AAFakeTokenForTestsOnlyNotReal"

// streamKey, streamSkKey, streamGhpKey and streamPatKey are invented key-shaped
// strings: a known prefix followed by 20 letters, over the 16 the shape needs.
const (
	streamKey    = "bp_abcdefghijklmnopqrst"
	streamSkKey  = "sk-abcdefghijklmnopqrst"
	streamGhpKey = "ghp_abcdefghijklmnopqrst"
	streamPatKey = "github_pat_abcdefghijklmnopqrst"
)

// postText keeps one step line of text on the story "prog" holds and answers
// the text Backpack kept.
func postText(t *testing.T, b *board.Board, id, text string) string {
	t.Helper()
	quoted, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"agent_id":"a1","kind":"step","text":` + string(quoted) + "}\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	if len(ls) != 1 {
		t.Fatalf("kept %d lines, want 1", len(ls))
	}
	return ls[0].Text
}

func TestAKnownSecretShapeIsCutAndTheTextAroundItSurvives(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"a bearer credential is cut, any case", "call Bearer " + streamKey + " now", "call Bearer  now"},
		{"a lowercase bearer credential is cut", "call bearer " + streamKey + " now", "call bearer  now"},
		{"a bearer credential at the start", "Bearer " + streamKey + " is the scheme", "Bearer  is the scheme"},
		{"a backpack key is cut", "key " + streamKey + " here", "key  here"},
		{"an sk- key is cut", "key " + streamSkKey + " here", "key  here"},
		{"a ghp_ key is cut", "key " + streamGhpKey + " here", "key  here"},
		{"a github_pat_ key is cut", "key " + streamPatKey + " here", "key  here"},
		{"a key at the end of the line", "the key is " + streamKey, "the key is "},
		{"a key of fifteen characters is not a shape", "key bp_abcdefghijklmno here", "key bp_abcdefghijklmno here"},
		{"a key with no word boundary is not a shape", "the word mysk-abcdefghijklmnopqrst stays", "the word mysk-abcdefghijklmnopqrst stays"},
		{"an ordinary hyphenated word is kept", "risk-assessment and sk-atement stay", "risk-assessment and sk-atement stay"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			if got := postText(t, b, id, c.text); got != c.want {
				t.Fatalf("kept %q, want %q", got, c.want)
			}
		})
	}
}

func TestAConfiguredTelegramTokenIsCutWhereverItAppears(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"in the middle", "the token " + fakeTelegramToken + " is here", "the token  is here"},
		{"at the start", fakeTelegramToken + " starts the line", " starts the line"},
		{"after a bearer", "Bearer " + fakeTelegramToken + " x", "Bearer  x"},
		{"twice on one line", fakeTelegramToken + " and " + fakeTelegramToken, " and "},
		{"inside other characters", "x" + fakeTelegramToken + "y", "xy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			b.SetTelegramToken(fakeTelegramToken)
			if got := postText(t, b, id, c.text); got != c.want {
				t.Fatalf("kept %q, want %q", got, c.want)
			}
		})
	}
}

func TestAnUnconfiguredTelegramTokenNeverMatches(t *testing.T) {
	b, _, id := streamBoard(t)
	text := "the token " + fakeTelegramToken + " stays"
	if got := postText(t, b, id, text); got != text {
		t.Fatalf("kept %q, want the text unchanged with no token configured", got)
	}
}

func TestOverlappingSecretMatchesAreAllCut(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"a bearer before the telegram token cuts it once", "call Bearer " + fakeTelegramToken + " now", "call Bearer  now"},
		{"a bearer before a key cuts it once", "call Bearer " + streamKey + " now", "call Bearer  now"},
		{"two keys on one line", "first " + streamKey + " then " + streamSkKey + " last", "first  then  last"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			b.SetTelegramToken(fakeTelegramToken)
			if got := postText(t, b, id, c.text); got != c.want {
				t.Fatalf("kept %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheLengthCutHappensAfterTheSecrets(t *testing.T) {
	b, _, id := streamBoard(t)
	// A key straddling character 2000, with spaces either side so the word
	// boundary rule sees it as a key and the key shape does not run into the
	// text after it. Cutting secrets first removes the whole key, so the
	// length cut never leaves half of it behind.
	text := strings.Repeat("a", 1990) + " " + streamKey + " " + strings.Repeat("z", 100)
	got := postText(t, b, id, text)
	if strings.Contains(got, "bp_") {
		t.Fatalf("a half key survived the cut: %q", got)
	}
	if want := strings.Repeat("a", 1990) + "  " + strings.Repeat("z", 8); got != want {
		t.Fatalf("kept %q, want %q", got, want)
	}
}

func TestTheLengthCutIsAtACCharacterBoundary(t *testing.T) {
	b, _, id := streamBoard(t)
	got := postText(t, b, id, strings.Repeat("é", 2500))
	if len([]rune(got)) != 2000 {
		t.Fatalf("kept %d characters, want 2000", len([]rune(got)))
	}
	if got != strings.Repeat("é", 2000) {
		t.Fatal("the cut did not land on a character boundary")
	}
}

func TestALineOfExactlyTheLimitIsKeptWhole(t *testing.T) {
	b, _, id := streamBoard(t)
	text := strings.Repeat("a", 2000)
	if got := postText(t, b, id, text); got != text {
		t.Fatal("a line of exactly the limit was changed")
	}
}

// --- S-124: a story keeps only its latest 1 MiB of work lines ---

func TestALongBuildKeepsOnlyTheLatestMiBOfALineStory(t *testing.T) {
	b, dir, id := streamBoard(t)
	const batches, per = 15, 100 // 1500 lines of about 1 KiB each pass 1 MiB
	for i := 0; i < batches; i++ {
		var sb strings.Builder
		for j := range per {
			n := i*per + j
			fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"line-%04d-%s"}`+"\n", n, strings.Repeat("x", 900))
		}
		if err := b.PostWorkLines("demo", "prog", id, []byte(sb.String())); err != nil {
			t.Fatal(err)
		}
	}
	ls := streamLines(t, b, id)
	if len(ls) == 0 || len(ls) >= batches*per {
		t.Fatalf("kept %d lines, want some, and fewer than the %d posted", len(ls), batches*per)
	}
	if last := ls[len(ls)-1].Text; !strings.HasPrefix(last, "line-1499-") {
		t.Fatalf("the newest kept line is %q, want the line just posted", last)
	}
	// The directory holds the story's two files — its lines and the record
	// beside them — so the trim left no temporary copy behind.
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("%d files in the files directory, want the story's lines and its record", len(es))
	}
	var name string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "stream-") {
			name = e.Name()
		}
	}
	st, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > 1<<20 {
		t.Fatalf("the story's file holds %d bytes, want at most 1 MiB", st.Size())
	}
}

// --- S-125: a story's work lines can be read back, newest first ---

func TestAReadPageIsNewestFirstWithEveryField(t *testing.T) {
	b, _, id := streamBoard(t)
	body := streamGood + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ls, err := b.ReadWorkLinesPage("demo", id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 {
		t.Fatalf("read %d lines, want 2", len(ls))
	}
	if l := ls[0]; l.AgentID != "a2" || l.Kind != "stage" || l.Text != "Running the tests" ||
		l.Stage != "tests" || l.Try != 2 || l.Actor != "prog" {
		t.Fatalf("the newest line is %+v", l)
	}
	if _, err := time.Parse(time.RFC3339, ls[0].At); err != nil {
		t.Fatalf("the newest line at %q: %v", ls[0].At, err)
	}
	if l := ls[1]; l.AgentID != "a1" || l.Kind != "step" || l.Text != "Read the plan" ||
		l.Stage != "" || l.Try != 0 {
		t.Fatalf("the second line is %+v", l)
	}
}

func TestAReadPagePagesTheNewestFirstOrder(t *testing.T) {
	b, _, id := streamBoard(t)
	quiet := addStory(t, b, board.NewStory{Title: "Quiet"}) // a story no lines are ever posted to
	var sb strings.Builder
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"line-%d"}`+"\n", i)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name          string
		sid           string
		offset, limit int
		want          []string // the texts, newest first
	}{
		{"the first page", id, 0, 2, []string{"line-5", "line-4"}},
		{"the second page", id, 2, 2, []string{"line-3", "line-2"}},
		{"the last page is short", id, 4, 2, []string{"line-1"}},
		{"a page past the end is empty", id, 9, 2, nil},
		{"a limit past the end keeps the rest", id, 3, 100, []string{"line-2", "line-1"}},
		{"a story with no lines has none", quiet.ID, 0, 100, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ls, err := b.ReadWorkLinesPage("demo", c.sid, c.offset, c.limit)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, l := range ls {
				got = append(got, l.Text)
			}
			if len(got) != len(c.want) {
				t.Fatalf("read %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("read %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestACompletedStoryReadsNoLinesBack(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged}); err != nil {
		t.Fatal(err)
	}
	ls, err := b.ReadWorkLinesPage("demo", id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 0 {
		t.Fatalf("a completed story read %d lines, want none", len(ls))
	}
}

func TestAReadPageRefusesAnUnknownWorkspaceOrStory(t *testing.T) {
	b, _, id := streamBoard(t)
	for _, c := range []struct{ name, ws, sid string }{
		{"an unknown workspace", "nope", id},
		{"an unknown story", "demo", "S-99"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := b.ReadWorkLinesPage(c.ws, c.sid, 0, 100)
			wantKind(t, err, board.NotFound)
		})
	}
}

func TestAReadPageSkipsATornLastLine(t *testing.T) {
	b, dir, id := streamBoard(t)
	body := `{"agent_id":"a1","kind":"step","text":"first"}` + "\n" +
		`{"agent_id":"a1","kind":"result","text":"second"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	tornEnd(t, dir, `{"agent_id": "a1", "kin`)
	ls, err := b.ReadWorkLinesPage("demo", id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].Text != "second" || ls[1].Text != "first" {
		t.Fatalf("read %+v, want the 2 whole ones newest first", ls)
	}
}

// --- S-126: every work line is a heartbeat ---

// heartbeatOf answers the heartbeat of one of streamBoard's agents, failing
// the test when the agent has none.
func heartbeatOf(t *testing.T, b *board.Board, agent string) board.Heartbeat {
	t.Helper()
	for _, h := range b.Heartbeats() {
		if h.AgentID == agent {
			return h
		}
	}
	t.Fatalf("agent %q has no heartbeat", agent)
	return board.Heartbeat{}
}

func TestEveryKeptLineIsThatAgentsHeartbeat(t *testing.T) {
	b, _, id := streamBoard(t)
	body := streamGood + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	hs := b.Heartbeats()
	if len(hs) != 2 {
		t.Fatalf("kept %d heartbeats, want 2", len(hs))
	}
	if hs[0].Actor != "prog" || hs[0].AgentID != "a1" || hs[0].Workspace != "demo" || hs[0].Story != id ||
		hs[0].Text != "Read the plan" || hs[0].Stage != "" || hs[0].Try != 0 {
		t.Fatalf("a1's heartbeat is %+v", hs[0])
	}
	if _, err := time.Parse(time.RFC3339, hs[0].At); err != nil {
		t.Fatalf("a1's heartbeat at %q: %v", hs[0].At, err)
	}
	if h := heartbeatOf(t, b, "a2"); h.Story != id || h.Text != "Running the tests" ||
		h.Stage != "tests" || h.Try != 2 {
		t.Fatalf("a2's heartbeat is %+v", h)
	}
	// The board never moves: posting lines leaves the story where it was.
	s, err := b.Story("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != board.InProgress || s.TakenBy != "prog" {
		t.Fatalf("posting lines moved the story: status %q, holder %q", s.Status, s.TakenBy)
	}
}

func TestAHeartbeatKeepsItsStageUntilTheStoryChanges(t *testing.T) {
	b, _, id := streamBoard(t)
	other := marked(t, b, "Other")
	if _, err := take(b, "prog", other.ID); err != nil {
		t.Fatal(err)
	}
	stage := `{"agent_id":"a1","kind":"stage","text":"Writing the tests","stage":"tests","try":2}` + "\n"
	step := `{"agent_id":"a1","kind":"step","text":"Running them"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(stage)); err != nil {
		t.Fatal(err)
	}
	// still_running counts as a line and changes nothing else.
	running := `{"agent_id":"a1","kind":"still_running","text":"Still building"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(running)); err != nil {
		t.Fatal(err)
	}
	if h := heartbeatOf(t, b, "a1"); h.Story != id || h.Stage != "tests" || h.Try != 2 ||
		h.Text != "Still building" {
		t.Fatalf("after still_running the heartbeat is %+v, want the stage and try kept", h)
	}
	// A line about a different story starts the stage and try empty.
	if err := b.PostWorkLines("demo", "prog", other.ID, []byte(step)); err != nil {
		t.Fatal(err)
	}
	if h := heartbeatOf(t, b, "a1"); h.Story != other.ID || h.Stage != "" || h.Try != 0 ||
		h.Text != "Running them" {
		t.Fatalf("after moving to another story the heartbeat is %+v", h)
	}
	// A stage line on the new story sets them again.
	again := `{"agent_id":"a1","kind":"stage","text":"Writing the build","stage":"build","try":1}` + "\n"
	if err := b.PostWorkLines("demo", "prog", other.ID, []byte(again)); err != nil {
		t.Fatal(err)
	}
	if h := heartbeatOf(t, b, "a1"); h.Story != other.ID || h.Stage != "build" || h.Try != 1 {
		t.Fatalf("after a stage line on the new story the heartbeat is %+v", h)
	}
}

func TestARefusedBatchChangesNoHeartbeat(t *testing.T) {
	b, _, id := streamBoard(t)
	other := addStory(t, b, board.NewStory{Title: "Other"}) // a story prog does not hold
	stage := `{"agent_id":"a1","kind":"stage","text":"Writing the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(stage)); err != nil {
		t.Fatal(err)
	}
	before := b.Heartbeats()
	for _, c := range []struct {
		name, ws, story, body string
		want                  board.Kind
	}{
		{"a batch with a bad line", "demo", id, streamGood + "\n{oops", board.Invalid},
		{"a story the program does not hold", "demo", other.ID, streamGood + "\n", board.Conflict},
		{"an unknown workspace", "nope", id, streamGood + "\n", board.NotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := b.PostWorkLines(c.ws, "prog", c.story, []byte(c.body))
			wantKind(t, err, c.want)
			if after := b.Heartbeats(); !reflect.DeepEqual(before, after) {
				t.Fatalf("a refused batch changed the heartbeats:\nbefore %+v\nafter %+v", before, after)
			}
		})
	}
}

func TestHeartbeatsAreEmptyAfterARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		t.Helper()
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	if hs := b.Heartbeats(); len(hs) != 0 {
		t.Fatalf("a board that never saw a line kept %d heartbeats, want none", len(hs))
	}
	withFiles(t, b)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	s := marked(t, b, "Stream")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", s.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if len(b.Heartbeats()) != 1 {
		t.Fatal("the line was not kept as a heartbeat")
	}
	// A second board over the same database, as a restart would give: the
	// heartbeats live in memory only, so they are empty until the next line.
	if hs := open().Heartbeats(); len(hs) != 0 {
		t.Fatalf("a restarted board kept %d heartbeats, want none until the next line", len(hs))
	}
}

// An accepted batch is announced to the work-lines watcher: the workspace,
// the story and the kept lines in the batch's order, with their secrets
// already cut and the program and the time added.
func TestAnAcceptedBatchAnnouncesItsKeptLines(t *testing.T) {
	b, _, id := streamBoard(t)
	var ws, story string
	var got []board.WorkLine
	b.OnWorkLines(func(w, s string, lines []board.WorkLine) {
		ws, story, got = w, s, lines
	})
	body := streamGood + "\n" +
		`{"agent_id":"a1","kind":"step","text":"call Bearer ` + streamKey + ` now"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if ws != "demo" || story != id {
		t.Fatalf("announced %q %q, want demo %s", ws, story, id)
	}
	if len(got) != 2 || got[0].Text != "Read the plan" || got[1].Text != "call Bearer  now" {
		t.Fatalf("announced %+v", got)
	}
	if got[0].Actor != "prog" || got[0].At == "" || got[1].Actor != "prog" || got[1].At == "" {
		t.Fatalf("the announced lines lack the program or the time: %+v", got)
	}
}

// A refused batch keeps nothing and announces nothing.
func TestARefusedBatchAnnouncesNoLines(t *testing.T) {
	b, _, id := streamBoard(t)
	announced := false
	b.OnWorkLines(func(string, string, []board.WorkLine) { announced = true })
	body := `{"agent_id":"a1","kind":"nonsense","text":"x"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err == nil {
		t.Fatal("a bad kind was accepted")
	}
	if announced {
		t.Fatal("a refused batch announced its lines")
	}
}

// --- S-166: a resting agent's recent lines come from its open stories ---

// recentTexts answers the texts of an agent's recent lines on the demo
// workspace, newest first, failing the test when the read errors. The lines
// are kept by the program named by actor: a desk's identity is the
// {actor, agentID} pair, so the read is for that program's agent.
func recentTexts(t *testing.T, b *board.Board, actor, agent string, limit int) []string {
	t.Helper()
	ls, err := b.RecentLinesByAgent("demo", actor, agent, limit)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range ls {
		got = append(got, l.Text)
	}
	return got
}

func TestRecentLinesAreFilteredPerAgentAndNewestFirst(t *testing.T) {
	b, _, id := streamBoard(t)
	body := `{"agent_id":"a1","kind":"step","text":"one"}` + "\n" +
		`{"agent_id":"a2","kind":"step","text":"two"}` + "\n" +
		`{"agent_id":"a1","kind":"step","text":"three"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if got := recentTexts(t, b, "prog", "a1", 10); len(got) != 2 || got[0] != "three" || got[1] != "one" {
		t.Fatalf("a1 read %v, want its own two lines newest first", got)
	}
	if got := recentTexts(t, b, "prog", "a2", 10); len(got) != 1 || got[0] != "two" {
		t.Fatalf("a2 read %v, want only its own line", got)
	}
}

func TestRecentLinesComeFromEveryOpenStory(t *testing.T) {
	b, _, id := streamBoard(t)
	other := marked(t, b, "Other")
	if _, err := take(b, "prog", other.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(`{"agent_id":"a1","kind":"step","text":"on the first"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", other.ID, []byte(`{"agent_id":"a1","kind":"step","text":"on the second"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	got := recentTexts(t, b, "prog", "a1", 10)
	if len(got) != 2 || got[0] != "on the second" || got[1] != "on the first" {
		t.Fatalf("read %v, want both stories' lines newest first", got)
	}
}

func TestRecentLinesSkipCompletedStories(t *testing.T) {
	b, _, id := streamBoard(t)
	done := marked(t, b, "Done")
	if _, err := take(b, "prog", done.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(`{"agent_id":"a1","kind":"step","text":"still open"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", done.ID, []byte(`{"agent_id":"a1","kind":"step","text":"now done"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", done.ID, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", done.ID, board.StatusChange{To: board.Merged}); err != nil {
		t.Fatal(err)
	}
	if got := recentTexts(t, b, "prog", "a1", 10); len(got) != 1 || got[0] != "still open" {
		t.Fatalf("read %v, want only the open story's line", got)
	}
}

func TestRecentLinesHonourTheLimit(t *testing.T) {
	b, _, id := streamBoard(t)
	var sb strings.Builder
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"line-%d"}`+"\n", i)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	if got := recentTexts(t, b, "prog", "a1", 2); len(got) != 2 || got[0] != "line-5" || got[1] != "line-4" {
		t.Fatalf("read %v, want the newest 2", got)
	}
	if got := recentTexts(t, b, "prog", "a1", 100); len(got) != 5 || got[0] != "line-5" || got[4] != "line-1" {
		t.Fatalf("read %v, want all 5 newest first", got)
	}
	if got := recentTexts(t, b, "prog", "a1", 0); len(got) != 0 {
		t.Fatalf("read %v with a limit of 0, want none", got)
	}
}

func TestRecentLinesOfAnAgentWithNoLinesAreEmpty(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	// a2 is on the staff but has no lines on any open story.
	if got := recentTexts(t, b, "prog", "a2", 10); len(got) != 0 {
		t.Fatalf("read %v, want none", got)
	}
}

func TestRecentLinesRefuseAnUnknownWorkspace(t *testing.T) {
	b, _, _ := streamBoard(t)
	_, err := b.RecentLinesByAgent("nope", "prog", "a1", 10)
	wantKind(t, err, board.NotFound)
}

func TestRecentLinesFailWithoutAFilesDirectory(t *testing.T) {
	b := newWorkspace(t) // no files directory
	if _, err := b.RecentLinesByAgent("demo", "prog", "a1", 10); err == nil ||
		!strings.Contains(err.Error(), "no files directory") {
		t.Fatalf("err = %v, want the no-files-directory error", err)
	}
}

func TestRecentLinesWithNoWorkspaceReadEveryWorkspace(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(`{"agent_id":"a1","kind":"step","text":"In demo"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	// A second workspace with a story of its own, taken and kept lines on.
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "other", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	o, err := b.AddStory("other", actor, board.NewStory{Title: "Theirs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.UpdateStory("other", actor, o.ID, board.StoryPatch{AutoBuild: yes(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("other", "prog", o.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("other", "prog", o.ID, []byte(`{"agent_id":"a1","kind":"step","text":"In other"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	// No workspace names every one: a resting desk does not know its
	// agent's workspace — the heartbeat that carries it lives in memory only
	// — so the read covers every workspace's open stories.
	ls, err := b.RecentLinesByAgent("", "prog", "a1", 50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range ls {
		got = append(got, l.Text)
	}
	if len(got) != 2 {
		t.Fatalf("read %v, want the lines from both workspaces", got)
	}
}

func TestRecentLinesKeepOneProgramsLinesNotAnotherProgramsSameAgent(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(`{"agent_id":"a1","kind":"step","text":"prog's own"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	// A second program whose agent carries the same id posts under it too.
	// A desk's identity is the {actor, agentID} pair, so the two are
	// different desks even though their agents share a name.
	if err := b.SetStaff("prog2", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "other", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	o, err := b.AddStory("other", actor, board.NewStory{Title: "Theirs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.UpdateStory("other", actor, o.ID, board.StoryPatch{AutoBuild: yes(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("other", "prog2", o.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("other", "prog2", o.ID, []byte(`{"agent_id":"a1","kind":"step","text":"prog2's own"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	// The resting desk's read covers every workspace, so it must keep only
	// the program the desk belongs to's lines — not another program's
	// same-named agent's.
	ls, err := b.RecentLinesByAgent("", "prog", "a1", 50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range ls {
		got = append(got, l.Text)
	}
	if len(got) != 1 || got[0] != "prog's own" {
		t.Fatalf("read %v, want only prog's own line", got)
	}
}
