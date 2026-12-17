package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// chatRig is a real board behind a real server with tokens for two programs.
// Tokens are invented.
type chatRig struct {
	b      *board.Board
	h      http.Handler
	tokens *auth.Store
}

func newChatRig(t *testing.T) *chatRig {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	system := prefix + "system"
	tokens, err := auth.NewStore(db.SelectGraph(system))
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.New(db, system, prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	return &chatRig{b: b, h: New(nil, tokens.ActorFor, b, nil, nil, nil), tokens: tokens}
}

// chatStaff gives the program a roster with one agent that answers chat.
func (r *chatRig) chatStaff(t *testing.T, program string) {
	t.Helper()
	staff := []board.Agent{{ID: "a1", Name: "a1", Role: "answerer", Model: "model", Colour: "#abcdef", AnswersChat: true}}
	if err := r.b.SetStaff(program, staff); err != nil {
		t.Fatal(err)
	}
}

// ask posts one message to the conversation and answers its sequence number.
func (r *chatRig) ask(t *testing.T, text string) int {
	t.Helper()
	e, err := r.b.ChatPost("tester", text)
	if err != nil {
		t.Fatal(err)
	}
	return e.Seq
}

// chatCall sends a request to one of the company conversation routes.
func chatCall(t *testing.T, h http.Handler, token, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// Both conversation routes sit behind the bearer authentication: a request
// without a token is refused before the board sees it.
func TestChatRoutesNeedToken(t *testing.T) {
	r := newChatRig(t)
	for _, path := range []string{"/v1/programs/chat/1/lines", "/v1/programs/chat/1/done"} {
		if w := chatCall(t, r.h, "", path, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s without a token: got %d, want 401", path, w.Code)
		}
	}
}

// The message is referred to by its whole number; anything else is a bad
// request on either route.
func TestChatBadSeqIs400(t *testing.T) {
	r := newChatRig(t)
	tok := staffToken(t, r.tokens, "prog-a")
	for _, path := range []string{"/v1/programs/chat/x/lines", "/v1/programs/chat/0/lines", "/v1/programs/chat/x/done", "/v1/programs/chat/-1/done"} {
		if w := chatCall(t, r.h, tok, path, ""); w.Code != http.StatusBadRequest {
			t.Fatalf("POST %s: got %d, want 400", path, w.Code)
		}
	}
}

// A message that does not exist is a 404 on either route.
func TestChatUnknownMessageIs404(t *testing.T) {
	r := newChatRig(t)
	tok := staffToken(t, r.tokens, "prog-a")
	r.chatStaff(t, "prog-a")
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n"
	if w := chatCall(t, r.h, tok, "/v1/programs/chat/99/lines", body); w.Code != http.StatusNotFound {
		t.Fatalf("POST lines for an unknown message: got %d, want 404 (%s)", w.Code, w.Body.String())
	}
	if w := chatCall(t, r.h, tok, "/v1/programs/chat/99/done", ""); w.Code != http.StatusNotFound {
		t.Fatalf("POST done for an unknown message: got %d, want 404 (%s)", w.Code, w.Body.String())
	}
}

// A program whose staff answers no chat cannot answer, and is refused 409.
func TestChatLinesNoChatRosterIs409(t *testing.T) {
	r := newChatRig(t)
	seq := r.ask(t, "How goes the build?")
	tok := staffToken(t, r.tokens, "prog-b") // no roster at all
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n"
	if w := chatCall(t, r.h, tok, fmt.Sprintf("/v1/programs/chat/%d/lines", seq), body); w.Code != http.StatusConflict {
		t.Fatalf("POST lines from a program with no chat roster: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
}

// A second program's batch is refused while another holds the claim, and the
// refusal names the claimant.
func TestChatLinesClaimedByAnotherIs409(t *testing.T) {
	r := newChatRig(t)
	r.chatStaff(t, "prog-a")
	r.chatStaff(t, "prog-b")
	seq := r.ask(t, "How goes the build?")
	tokA := staffToken(t, r.tokens, "prog-a")
	tokB := staffToken(t, r.tokens, "prog-b")
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n"
	if w := chatCall(t, r.h, tokA, fmt.Sprintf("/v1/programs/chat/%d/lines", seq), body); w.Code != http.StatusOK {
		t.Fatalf("first program's batch: got %d, want 200 (%s)", w.Code, w.Body.String())
	}
	w := chatCall(t, r.h, tokB, fmt.Sprintf("/v1/programs/chat/%d/lines", seq), body)
	if w.Code != http.StatusConflict {
		t.Fatalf("second program's batch: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "prog-a") {
		t.Fatalf("refusal does not name the claimant: %s", w.Body.String())
	}
}

// Done by someone who does not hold the claim is refused 409, naming the
// claimant.
func TestChatDoneStrangerIs409(t *testing.T) {
	r := newChatRig(t)
	r.chatStaff(t, "prog-a")
	r.chatStaff(t, "prog-b")
	seq := r.ask(t, "How goes the build?")
	tokA := staffToken(t, r.tokens, "prog-a")
	tokB := staffToken(t, r.tokens, "prog-b")
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n"
	if w := chatCall(t, r.h, tokA, fmt.Sprintf("/v1/programs/chat/%d/lines", seq), body); w.Code != http.StatusOK {
		t.Fatalf("first program's batch: got %d, want 200 (%s)", w.Code, w.Body.String())
	}
	w := chatCall(t, r.h, tokB, fmt.Sprintf("/v1/programs/chat/%d/done", seq), "")
	if w.Code != http.StatusConflict {
		t.Fatalf("stranger's done: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "prog-a") {
		t.Fatalf("refusal does not name the claimant: %s", w.Body.String())
	}
}

// A message already answered takes no more lines and no second done, both 409.
func TestChatAfterDoneIs409(t *testing.T) {
	r := newChatRig(t)
	r.chatStaff(t, "prog-a")
	seq := r.ask(t, "How goes the build?")
	tok := staffToken(t, r.tokens, "prog-a")
	path := fmt.Sprintf("/v1/programs/chat/%d", seq)
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n"
	if w := chatCall(t, r.h, tok, path+"/lines", body); w.Code != http.StatusOK {
		t.Fatalf("batch: got %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if w := chatCall(t, r.h, tok, path+"/done", ""); w.Code != http.StatusNoContent {
		t.Fatalf("done: got %d, want 204 (%s)", w.Code, w.Body.String())
	}
	if w := chatCall(t, r.h, tok, path+"/lines", body); w.Code != http.StatusConflict {
		t.Fatalf("lines after done: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if w := chatCall(t, r.h, tok, path+"/done", ""); w.Code != http.StatusConflict {
		t.Fatalf("done after done: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
}

// The happy path: a program with a chat-answering agent posts a batch of
// lines, gets the kept lines back with their sequence numbers, and closes the
// message.
func TestChatLinesAndDoneHappyPath(t *testing.T) {
	r := newChatRig(t)
	r.chatStaff(t, "prog-a")
	seq := r.ask(t, "How goes the build?")
	tok := staffToken(t, r.tokens, "prog-a")
	body := "{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n{\"agent_id\":\"a1\",\"text\":\"Half done.\"}\n"
	w := chatCall(t, r.h, tok, fmt.Sprintf("/v1/programs/chat/%d/lines", seq), body)
	if got := want(t, w, http.StatusOK); len(got["lines"].([]any)) != 2 {
		t.Fatalf("kept lines: %v", got["lines"])
	}
	es, err := r.b.Chat()
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || len(es[0].Lines) != 2 {
		t.Fatalf("the board kept %v", es)
	}
	if es[0].Lines[0].Seq != 1 || es[0].Lines[0].Text != "Building it now." ||
		es[0].Lines[1].Seq != 2 || es[0].Lines[1].Text != "Half done." {
		t.Fatalf("kept lines are wrong: %v", es[0].Lines)
	}
	if w := chatCall(t, r.h, tok, fmt.Sprintf("/v1/programs/chat/%d/done", seq), ""); w.Code != http.StatusNoContent {
		t.Fatalf("done: got %d, want 204 (%s)", w.Code, w.Body.String())
	}
	es, err = r.b.Chat()
	if err != nil {
		t.Fatal(err)
	}
	if !es[0].Answered {
		t.Fatalf("the message is not answered: %v", es[0])
	}
}
