package web

import (
	"net/url"
	"strings"
	"testing"
)

// TestChatActionPostsUnderActor: the send action is a company-wide page
// action, like the desk's answer action: it stores the message under the
// poster's actor and the floor shows it.
func TestChatActionPostsUnderActor(t *testing.T) {
	h, b := floorSite(t)
	page := act(t, h, "/chat", url.Values{"text": {"What is next?"}}, "/")
	if !strings.Contains(page, "What is next?") {
		t.Fatalf("the posted message is not shown on the floor:\n%s", page)
	}
	chat, err := b.Chat()
	if err != nil {
		t.Fatal(err)
	}
	if len(chat) != 1 || chat[0].Actor != "tester" || chat[0].Text != "What is next?" {
		t.Fatalf("the message was not stored under the poster: %+v", chat)
	}
}

// TestChatActionShowsRefusal: a message the board refuses stores nothing,
// and the page carries the board's reason.
func TestChatActionShowsRefusal(t *testing.T) {
	h, b := floorSite(t)
	page := act(t, h, "/chat", url.Values{"text": {"   "}}, "/")
	if !strings.Contains(page, `class="error"`) {
		t.Fatalf("the refusal is not shown on the page:\n%s", page)
	}
	chat, err := b.Chat()
	if err != nil {
		t.Fatal(err)
	}
	if len(chat) != 0 {
		t.Fatalf("the refused message was stored: %+v", chat)
	}
}
