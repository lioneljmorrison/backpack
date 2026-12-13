package live

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// giveBacks records each give-back and answers err, if one is set. Programs
// and workspaces are invented.
type giveBacks struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (g *giveBacks) fn(ws, program string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, ws+"/"+program)
	return g.err
}

func (g *giveBacks) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

func (g *giveBacks) setErr(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.err = err
}

func wantCalls(t *testing.T, g *giveBacks, want int) {
	t.Helper()
	synctest.Wait()
	if got := g.count(); got != want {
		t.Fatalf("%d give-backs, want %d (%v)", got, want, g.calls)
	}
}

func TestAProgramIsGivenUpOnExactlyFifteenMinutesAfterItsLastConnectionCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		done := p.Connect("demo", "prog-a")
		time.Sleep(time.Hour) // connected: nothing happens
		wantCalls(t, g, 0)
		done()
		time.Sleep(GiveBackAfter - time.Nanosecond)
		wantCalls(t, g, 0)
		time.Sleep(time.Nanosecond)
		wantCalls(t, g, 1)
		if g.calls[0] != "demo/prog-a" {
			t.Fatalf("gave back %v", g.calls)
		}
		time.Sleep(time.Hour)
		wantCalls(t, g, 1) // once
	})
}

func TestReconnectingJustBeforeTheTimerCancelsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		p.Connect("demo", "prog-a")()
		time.Sleep(14*time.Minute + 59*time.Second)
		done := p.Connect("demo", "prog-a")
		time.Sleep(time.Hour)
		wantCalls(t, g, 0)
		done() // a fresh fifteen minutes
		time.Sleep(GiveBackAfter - time.Second)
		wantCalls(t, g, 0)
		time.Sleep(time.Second)
		wantCalls(t, g, 1)
	})
}

func TestOneOfTwoConnectionsClosingStartsNoTimerAndDoneTwiceCountsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		d1 := p.Connect("demo", "prog-a")
		d2 := p.Connect("demo", "prog-a")
		d1()
		d1() // a second call must not close the other connection
		time.Sleep(time.Hour)
		wantCalls(t, g, 0)
		d2()
		d2()
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 1)
	})
}

func TestWatchStartsATimerOnlyWhenThereIsNoConnectionAndNoTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		done := p.Connect("demo", "prog-a")
		p.Watch("demo", "prog-a") // connected: no timer
		time.Sleep(time.Hour)
		wantCalls(t, g, 0)
		done()
		time.Sleep(10 * time.Minute)
		p.Watch("demo", "prog-a") // already running: not restarted
		time.Sleep(5 * time.Minute)
		wantCalls(t, g, 1)

		p.Watch("demo", "prog-b") // nobody connected: starts
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 2)
	})
}

func TestConnectingCancelsATimerStartedByWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		p.Watch("demo", "prog-a")
		time.Sleep(time.Minute)
		p.Connect("demo", "prog-a")
		time.Sleep(time.Hour)
		wantCalls(t, g, 0)
	})
}

func TestATimerThatIsNoLongerCurrentNeverGivesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		k := key{"demo", "prog-a"}
		p.Watch("demo", "prog-a")
		old := p.timers[k]

		// The program reconnects as the timer fires: the late callback finds
		// the timer gone.
		done := p.Connect("demo", "prog-a")
		p.fire(k, old)
		wantCalls(t, g, 0)

		// Another timer is running by now: the old one is still not current.
		done()
		p.fire(k, old)
		wantCalls(t, g, 0)

		// The current one gives back.
		p.fire(k, p.timers[k])
		wantCalls(t, g, 1)
	})
}

func TestAFailedGiveBackIsTriedAgainAndAMissingWorkspaceIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{err: errors.New("the board is away")}
		p := NewPrograms(g.fn, GiveBackAfter)
		p.Watch("demo", "prog-a")
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 1)
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 2)
		g.setErr(nil)
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 3)
		time.Sleep(time.Hour)
		wantCalls(t, g, 3) // it worked: done

		g2 := &giveBacks{err: fmt.Errorf("give back: %w", &board.Error{Kind: board.NotFound, Msg: "no workspace"})}
		p2 := NewPrograms(g2.fn, GiveBackAfter)
		p2.Watch("gone", "prog-a")
		time.Sleep(time.Hour)
		wantCalls(t, g2, 1)
	})
}

func TestAReconnectWhileAGiveBackIsFailingWinsOverTheRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{err: errors.New("the board is away")}
		p := NewPrograms(g.fn, GiveBackAfter)
		p.Watch("demo", "prog-a")
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 1)
		p.Connect("demo", "prog-a") // cancels the retry
		time.Sleep(time.Hour)
		wantCalls(t, g, 1)
	})
}

func TestWorkspacesAndProgramsAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		p.Connect("one", "prog-a") // stays connected
		p.Watch("two", "prog-a")
		p.Watch("one", "prog-b")
		time.Sleep(GiveBackAfter)
		wantCalls(t, g, 2)
		got := map[string]bool{g.calls[0]: true, g.calls[1]: true}
		if !got["two/prog-a"] || !got["one/prog-b"] {
			t.Fatalf("gave back %v", g.calls)
		}
	})
}

func TestNothingIsGivenBackOnceTheServerIsShuttingDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &giveBacks{}
		p := NewPrograms(g.fn, GiveBackAfter)
		done := p.Connect("demo", "prog-a")
		p.Watch("demo", "prog-b")
		p.Close()
		done() // the streams end as the server stops
		p.Watch("demo", "prog-c")
		time.Sleep(time.Hour)
		wantCalls(t, g, 0)
	})
}
