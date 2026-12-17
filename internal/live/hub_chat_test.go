package live_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Chat watchers are not keyed by a workspace: every one of them hears every
// kept message, in the order it was kept, and a stopped one hears nothing
// more.
func TestHubChatGroup(t *testing.T) {
	h := live.New()
	a, stopA := h.SubscribeChats()
	defer stopA()
	b, stopB := h.SubscribeChats()
	defer stopB()

	first := board.ChatEntry{Seq: 1, Actor: "tester", Text: "Where are we?", At: "2026-12-16T00:00:00Z"}
	second := board.ChatEntry{Seq: 2, Actor: "prog", Text: "The build is green", At: "2026-12-16T00:01:00Z"}
	h.PublishChat(first)
	h.PublishChat(second)
	for _, ch := range []<-chan board.ChatEntry{a, b} {
		for _, want := range []board.ChatEntry{first, second} {
			select {
			case got, ok := <-ch:
				// DeepEqual, not ==: ChatEntry carries answer lines, a
				// slice, so the struct is not comparable with ==.
				if !ok || !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v (open %v), want %+v", got, ok, want)
				}
			case <-time.After(time.Second):
				t.Fatal("no chat message arrived")
			}
		}
	}
	stopA()
	stopA() // stopping twice is harmless
	h.PublishChat(second)
	if _, ok := <-a; ok {
		t.Fatal("a stopped watcher got a message")
	}
}

// A chat watcher that falls behind on its one buffer is dropped, as an
// agent watcher is, so a post never waits: the page reconnects and rebuilds
// the panel from the opening.
func TestHubChatWatcherThatFallsBehindIsDropped(t *testing.T) {
	h := live.New()
	slow, stopSlow := h.SubscribeChats()
	defer stopSlow()
	m := board.ChatEntry{Seq: 1, Actor: "tester", Text: "Hello"}
	for range live.Buffer {
		h.PublishChat(m) // nobody reads: the buffer fills
	}
	h.PublishChat(m) // one past the buffer: the watcher is dropped, and the channel closes
	for range live.Buffer {
		if _, ok := <-slow; !ok {
			t.Fatal("the watcher was dropped inside its buffer")
		}
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
}

// Closing ends the chat watchers with the rest, and publishing after it
// does nothing.
func TestHubChatClosingEndsWatchers(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeChats()
	h.Close()
	if _, ok := <-ch; ok {
		t.Fatal("a chat watcher was kept")
	}
	stop() // stopping after closing is harmless
	h.PublishChat(board.ChatEntry{Seq: 1})
}
