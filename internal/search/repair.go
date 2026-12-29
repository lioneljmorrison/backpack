package search

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Limits are the times Run works by.
type Limits struct {
	// Warm bounds loading the search model, and Rebuild rebuilding one
	// workspace.
	Warm, Rebuild time.Duration
	// Pause is the least time between a repair that left something broken and
	// the next, whatever happens meanwhile. When a whole index is still broken
	// a repair that took long is given more, up to Longest, so a rebuild that
	// keeps failing cannot run back to back.
	Pause time.Duration
	// First is how long that next repair waits when nothing says Typesense
	// answers again. Each one after waits twice as long, up to Longest.
	First, Longest time.Duration
}

// damage is what one workspace's index is missing.
type damage struct {
	whole   bool           // the index itself is missing, or its rebuild failed
	changes []board.Change // items whose entry was not updated
}

// Run rebuilds every workspace's index, then repairs whatever fails until ctx
// ends. A failure is tried again at once, then when Typesense is next seen to
// answer, or after a wait that grows. While nothing is broken it only waits
// to be told: there is no timer. What is broken is kept in memory only, as
// the next start rebuilds everything.
func (x *Index) Run(ctx context.Context, l Limits) {
	x.setAll(true)
	wait := l.First
	for {
		began := time.Now()
		x.repair(ctx, l)
		// The repair's own failures are not news: they wait their turn.
		select {
		case <-x.wake:
		default:
		}
		if ctx.Err() != nil {
			log.Print("search: stopped with the service; the next start rebuilds every index")
			return
		}
		if !x.damaged() {
			wait = l.First
			select {
			case <-x.wake:
			case <-ctx.Done():
			}
			continue
		}
		pause := l.Pause
		if x.wholeDamaged() {
			pause = min(l.Pause+4*time.Since(began), l.Longest)
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			continue
		}
		select {
		case <-x.wake:
		case <-time.After(wait):
		case <-ctx.Done():
		}
		wait = min(2*wait, l.Longest)
	}
}

// repair tries once to put right everything that is broken, and stops at the
// first sign that Typesense is not answering. What fails again is marked
// again.
func (x *Index) repair(ctx context.Context, l Limits) {
	if x.allBroken() {
		x.repairAll(ctx, l)
		return
	}
	for _, ws := range x.brokenWorkspaces() {
		d := x.take(ws)
		if d.whole {
			one, cancel := context.WithTimeout(ctx, l.Rebuild)
			err := x.Rebuild(one, ws)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				log.Printf("search: %s: index rebuilt", ws)
				continue
			}
			log.Printf("search: %s: rebuild failed: %v", ws, err)
			if errors.Is(err, ErrUnavailable) {
				return
			}
			continue
		}
		for i, c := range d.changes {
			if err := x.repairOne(ctx, c); errors.Is(err, ErrUnavailable) {
				for _, rest := range d.changes[i+1:] {
					x.mark(rest, err)
				}
				return
			}
		}
	}
}

// repairOne updates one item's entry. It goes through Sync, which stands aside
// for a rebuild of the workspace.
func (x *Index) repairOne(ctx context.Context, c board.Change) error { return x.replay(ctx, c, x.Sync) }

// repairAll loads the search model and rebuilds every workspace. Those that
// fail are marked one by one, so only a failure to begin leaves everything
// broken.
func (x *Index) repairAll(ctx context.Context, l Limits) {
	warm, cancel := context.WithTimeout(ctx, l.Warm)
	defer cancel()
	if err := x.Warm(warm); err != nil {
		if ctx.Err() == nil {
			log.Printf("search: loading the model failed, it will be tried again: %v", err)
		}
		return
	}
	err := x.RebuildAll(ctx, l.Rebuild)
	if !errors.Is(err, errNotListed) {
		x.setAll(false)
	}
	switch {
	case err == nil:
		log.Print("search: index rebuilt")
	case ctx.Err() == nil:
		log.Printf("search: rebuild failed, it will be tried again: %v", err)
	}
}

// mark remembers an update that failed. One the board itself refused has
// nothing to repair: the workspace was joined into another, or the item does
// not exist.
func (x *Index) mark(c board.Change, err error) {
	if refused(err) {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	first := !x.anyBroken()
	d := x.broken[c.Workspace]
	if d == nil {
		d = &damage{}
		x.broken[c.Workspace] = d
	}
	if c.Kind == board.KindWorkspace || errors.Is(err, errNoCollection) {
		d.whole = true
	} else if !slices.Contains(d.changes, c) {
		d.changes = append(d.changes, c)
	}
	if first {
		x.poke()
	}
}

func refused(err error) bool {
	var be *board.Error
	return errors.As(err, &be)
}

// answered is told that Typesense did what was asked: a good moment to try
// what is broken again.
func (x *Index) answered() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.anyBroken() {
		x.poke()
	}
}

// poke wakes Run, or leaves it a note when it is busy.
func (x *Index) poke() {
	select {
	case x.wake <- struct{}{}:
	default:
	}
}

// anyBroken needs the lock held.
func (x *Index) anyBroken() bool { return x.all || len(x.broken) > 0 }

func (x *Index) damaged() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.anyBroken()
}

// wholeDamaged says whether a whole index is broken, not just items in one.
func (x *Index) wholeDamaged() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.all {
		return true
	}
	for _, d := range x.broken {
		if d.whole {
			return true
		}
	}
	return false
}

func (x *Index) allBroken() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.all
}

func (x *Index) setAll(broken bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.all = broken
}

func (x *Index) brokenWorkspaces() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Collect(maps.Keys(x.broken))
}

// take removes and answers what is broken in a workspace. It is taken before
// the repair, so a failure that comes in meanwhile is not lost with it.
func (x *Index) take(ws string) damage {
	x.mu.Lock()
	defer x.mu.Unlock()
	d := x.broken[ws]
	delete(x.broken, ws)
	if d == nil {
		return damage{} // a rebuild took it in the meantime
	}
	return *d
}
