package live

import (
	"errors"
	"log"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// GiveBackAfter is how long a program may be gone before its stories go back
// to the backlog: the time since its last jobs connection closed, or since a
// story was taken while it had none. It is not configurable.
const GiveBackAfter = 15 * time.Minute

type key struct{ ws, program string }

// entry is one running timer. A timer that fired late, after it was stopped
// or replaced, is told apart by no longer being the one on record.
type entry struct{ t *time.Timer }

// Programs tracks which programs have a jobs connection open, and gives a
// program's stories back when it has been gone for GiveBackAfter. There is
// no polling: a timer is set when a program's last connection in a workspace
// closes (or a story is taken while it has none), and cancelled when it
// connects again.
type Programs struct {
	giveBack func(ws, program string) error
	after    time.Duration

	mu     sync.Mutex
	conns  map[key]int
	timers map[key]*entry
	closed bool
	// change is told of a program whose connections in a workspace opened
	// or all closed.
	change func(program string)
}

// OnChange sets the function told when a program connects to a workspace or
// its last connection there closes. It is called without the tracker's lock,
// so it may ask Connected. Set it before the tracker is shared.
func (p *Programs) OnChange(f func(program string)) { p.change = f }

func (p *Programs) changed(program string) {
	if p.change != nil {
		p.change(program)
	}
}

// NewPrograms returns a tracker that calls giveBack for a program that has
// been gone for after (GiveBackAfter; only tests use another). giveBack
// reports a missing workspace as a board NotFound error; any other failure
// is tried again after another wait.
func NewPrograms(giveBack func(ws, program string) error, after time.Duration) *Programs {
	return &Programs{giveBack: giveBack, after: after, conns: map[key]int{}, timers: map[key]*entry{}}
}

// Connect records an open jobs connection of program in workspace ws and
// cancels its timer. The returned done is called when the connection ends;
// calling it again does nothing. The last done starts the timer.
func (p *Programs) Connect(ws, program string) (done func()) {
	k := key{ws, program}
	p.mu.Lock()
	p.conns[k]++
	first := p.conns[k] == 1
	p.cancel(k)
	p.mu.Unlock()
	if first {
		p.changed(program)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			p.conns[k]--
			gone := p.conns[k] <= 0
			if gone {
				delete(p.conns, k)
				p.arm(k)
			}
			p.mu.Unlock()
			if gone {
				p.changed(program)
			}
		})
	}
}

// Watch starts the timer for a program that holds a story but has no
// connection (after a restart, or after a take made without one). It does
// nothing when the program is connected or its timer is already running.
func (p *Programs) Watch(ws, program string) {
	k := key{ws, program}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conns[k] == 0 {
		p.arm(k)
	}
}

// Connected reports whether program has a jobs connection open in any
// workspace: the pages ask it about the chat, whose question waits for
// whoever can answer, anywhere.
func (p *Programs) Connected(program string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.conns {
		if k.program == program {
			return true
		}
	}
	return false
}

// Serving reports whether any program has a jobs connection open in
// workspace ws: whether there is one to take its queued stories.
func (p *Programs) Serving(ws string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.conns {
		if k.ws == ws {
			return true
		}
	}
	return false
}

// Close is for the server's shutdown: no timer fires after it, so nothing is
// given back because streams ended with the server.
func (p *Programs) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for k := range p.timers {
		p.cancel(k)
	}
}

// cancel stops k's timer, if any. The caller holds the lock.
func (p *Programs) cancel(k key) {
	if e, ok := p.timers[k]; ok {
		e.t.Stop()
		delete(p.timers, k)
	}
}

// arm starts k's timer unless one is running or the tracker is closed. The
// caller holds the lock.
func (p *Programs) arm(k key) {
	if p.closed || p.timers[k] != nil {
		return
	}
	e := &entry{}
	e.t = time.AfterFunc(p.after, func() { p.fire(k, e) })
	p.timers[k] = e
}

// fire gives k's stories back, if e is still k's timer: one that was stopped
// as it fired, or replaced, is stale and does nothing. The board is called
// without the lock.
func (p *Programs) fire(k key, e *entry) {
	p.mu.Lock()
	if p.closed || p.timers[k] != e {
		p.mu.Unlock()
		return
	}
	delete(p.timers, k)
	p.mu.Unlock()

	err := p.giveBack(k.ws, k.program)
	var be *board.Error
	if err == nil || (errors.As(err, &be) && be.Kind == board.NotFound) {
		return // done, or the workspace is gone and so are its stories
	}
	// Otherwise the stories would stay stuck: try again later, unless the
	// program came back meanwhile.
	log.Printf("giving back %s's stories in %s failed, trying again in %s: %v", k.program, k.ws, p.after, err)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conns[k] == 0 {
		p.arm(k)
	}
}
