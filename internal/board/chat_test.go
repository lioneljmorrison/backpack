package board_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// chatBoard is a board with direct access to the system graph, the way the
// trim test needs to seed messages the public API cannot answer yet: Part A
// keeps no answers, so those messages are marked answered through the graph.
func chatBoard(t *testing.T) (*board.Board, *falkordb.Graph) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	return b, db.SelectGraph(prefix + "system")
}

// chatEntries answers the whole conversation, failing the test on error.
func chatEntries(t *testing.T, b *board.Board) []board.ChatEntry {
	t.Helper()
	es, err := b.Chat()
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestChatPostStoresAndOrders(t *testing.T) {
	b, _ := chatBoard(t)
	long := strings.Repeat("x", 4000) // at the limit: kept whole
	for _, m := range []struct{ actor, text string }{
		{actor, "Where are we?"},
		{"prog", "The build is green"}, // an invented actor
		{actor, long},
	} {
		if _, err := b.ChatPost(m.actor, m.text); err != nil {
			t.Fatalf("ChatPost(%q): %v", m.actor, err)
		}
	}
	es := chatEntries(t, b)
	if len(es) != 3 {
		t.Fatalf("kept %d messages, want 3", len(es))
	}
	for i, e := range es {
		if e.Seq != i+1 {
			t.Errorf("message %d has seq %d, want %d", i, e.Seq, i+1)
		}
		if _, err := time.Parse(time.RFC3339, e.At); err != nil {
			t.Errorf("message %d has time %q: %v", i, e.At, err)
		}
		if e.Answered || e.Answer != "" {
			t.Errorf("message %d carries answer state in Part A: %+v", i, e)
		}
	}
	if es[0].Actor != actor || es[0].Text != "Where are we?" {
		t.Errorf("first message is %+v", es[0])
	}
	if es[2].Actor != actor || es[2].Text != long {
		t.Error("a message at the limit was not kept whole")
	}
}

func TestChatPostTrimsOnlyAnsweredPastKept(t *testing.T) {
	b, g := chatBoard(t)
	// 205 answered and 5 waiting messages, seeded through the graph: the cap
	// keeps 200 answered, so the post below trims the 5 oldest answered and
	// must never touch a waiting question. The store refuses UNWIND straight
	// after a write, so the count(*) between CREATE and UNWIND is what makes
	// the expansion legal at all, and it collapses the rows to one, so each
	// UNWIND runs over exactly one row — without the collapse the two
	// expansions multiply (205 × 5 messages). See the query-shape notes,
	// rules 1 and 2, in board.go.
	if _, err := g.Query(`
		CREATE (:ChatCounter {key: 'chat', next_seq: 210})
		WITH count(*) AS dummy
		UNWIND range(1, 205) AS seq
		CREATE (:ChatMessage {seq: seq, actor: 'prog', text: 'answered', at: '2026-12-16T00:00:00Z', answered: true})
		WITH count(*) AS dummy
		UNWIND range(206, 210) AS seq
		CREATE (:ChatMessage {seq: seq, actor: 'tester', text: 'waiting', at: '2026-12-16T00:00:00Z'})`,
		nil, nil); err != nil {
		t.Fatalf("seed: %v", err)
	}
	e, err := b.ChatPost(actor, "And now?")
	if err != nil {
		t.Fatalf("ChatPost: %v", err)
	}
	if e.Seq != 211 {
		t.Errorf("new message has seq %d, want 211", e.Seq)
	}
	es := chatEntries(t, b)
	// 200 answered (seq 6..205), 5 waiting (seq 206..210) and the new one.
	if len(es) != 206 {
		t.Fatalf("kept %d messages, want 206", len(es))
	}
	if es[0].Seq != 6 {
		t.Errorf("oldest kept message has seq %d, want 6", es[0].Seq)
	}
	waiting := 0
	for _, e := range es {
		if e.Seq >= 206 && e.Seq <= 210 && !e.Answered {
			waiting++
		}
	}
	if waiting != 5 {
		t.Errorf("kept %d waiting questions, want 5", waiting)
	}
	if last := es[len(es)-1]; last.Text != "And now?" {
		t.Errorf("last message is %+v", last)
	}
}

func TestChatPostCutsSecrets(t *testing.T) {
	b, _ := chatBoard(t)
	b.SetTelegramToken(fakeTelegramToken) // the invented token from stream_test.go
	for _, c := range []struct{ name, text, want string }{
		{"a bearer credential is cut", "call Bearer " + streamKey + " now", "call Bearer  now"},
		{"a bare key is cut", "the key " + streamSkKey + " here", "the key  here"},
		{"a telegram token is cut", "token " + fakeTelegramToken + " end", "token  end"},
		{"plain words are kept", "what is the status?", "what is the status?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, err := b.ChatPost(actor, c.text)
			if err != nil {
				t.Fatalf("ChatPost: %v", err)
			}
			if e.Text != c.want {
				t.Fatalf("kept %q, want %q", e.Text, c.want)
			}
		})
	}
	// The stored text, read back, is what was kept.
	es := chatEntries(t, b)
	if es[len(es)-1].Text != "what is the status?" {
		t.Errorf("last stored message is %+v", es[len(es)-1])
	}
}

func TestChatPostRefusesBadText(t *testing.T) {
	b, _ := chatBoard(t)
	for _, c := range []struct{ name, text string }{
		{"empty", ""},
		{"only spaces", "   \n\t "},
		{"over the limit", strings.Repeat("x", 4001)},
		{"a control character", "fine\x00not"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := b.ChatPost(actor, c.text)
			wantKind(t, err, board.Invalid)
		})
	}
	if es := chatEntries(t, b); len(es) != 0 {
		t.Fatalf("refusals stored %d messages", len(es))
	}
	// A refusal never takes a sequence number: the next message is the first.
	e, err := b.ChatPost(actor, "Hello")
	if err != nil {
		t.Fatalf("ChatPost: %v", err)
	}
	if e.Seq != 1 {
		t.Errorf("first message after refusals has seq %d, want 1", e.Seq)
	}
}

func TestBoardChatHookFires(t *testing.T) {
	b, _ := chatBoard(t)
	got := make(chan board.ChatEntry, 1)
	b.OnChat(func(e board.ChatEntry) { got <- e })
	e, err := b.ChatPost(actor, "Hello")
	if err != nil {
		t.Fatalf("ChatPost: %v", err)
	}
	select {
	case g := <-got:
		if !reflect.DeepEqual(g, *e) {
			t.Fatalf("the hook saw %+v, the post kept %+v", g, *e)
		}
	default:
		t.Fatal("the hook heard nothing")
	}
	// A refused post announces nothing.
	if _, err := b.ChatPost(actor, "   "); err == nil {
		t.Fatal("a blank message was kept")
	}
	select {
	case g := <-got:
		t.Fatalf("a refused post announced %+v", g)
	default:
	}
}
