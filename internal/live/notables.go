package live

import (
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Notable is one notable event on the company feed: a story moved to review
// or merged, a question asked or answered, or a decision a program logged.
// It is the closed list the plan keeps — nothing else reaches the feed.
type Notable struct {
	Workspace  string `json:"workspace"`
	Story      string `json:"story"`
	StoryTitle string `json:"story_title,omitempty"`
	Text       string `json:"text"`
	At         string `json:"at"`
	// ID is the log entry's position in its workspace (an L-number): with
	// the workspace it de-duplicates an event a read has already carried.
	ID string `json:"id"`

	// seq is the entry number of ID, parsed for the order's tie-break. It
	// is not part of the wire shape.
	seq int
}

// Notables keeps the company feed's list: the latest notable events across
// the workspaces, newest first, capped at notablesCap, each event worded
// once and de-duplicated by workspace and entry. It is filled from the
// board at start-up and kept live from the board's change hook: a story's
// change re-reads that story, and what is new is published to the hub's
// notable watchers in the order it happened.
//
// The board is reached through injected reads, the alarms tracker's own
// style, so the rules are testable without a database. The lock covers the
// list only; reads and publishes happen without it, and the publishes are
// never called while the lock is held. A read that fails is logged and
// skipped — it happens after a committed write, in the change hook, and can
// never fail or undo that write. A forbidden workspace (being joined, or
// gone) simply contributes nothing.
type Notables struct {
	// workspaces lists the workspaces the refill reads.
	workspaces func() ([]board.Workspace, error)
	// entries reads a workspace's notable candidates, newest first, capped
	// at limit; story "" reads the whole workspace.
	entries func(ws, story string, limit int) ([]board.NotableEntry, error)
	// programs lists the programs, whose logged decisions are notable; a
	// person's decisions are not.
	programs func() ([]board.ProgramStaff, error)
	// publish tells the hub about one event that made the list.
	publish func(Notable)

	mu   sync.Mutex
	list []Notable          // newest first, capped
	seen map[[2]string]bool // workspace, entry id: one event per entry
}

// notablesCap is how many events the list holds; the oldest leaves when it
// is full. An event trimmed away at once is never published.
const notablesCap = 50

// notablesTextMax cuts a worded event's text to one line, as the events
// read cuts its lines.
const notablesTextMax = 100

// NewNotables returns a tracker that refills its list through workspaces
// and entries, tells the hub about new events through publish, and reads the
// programs through programs.
func NewNotables(workspaces func() ([]board.Workspace, error),
	entries func(ws, story string, limit int) ([]board.NotableEntry, error),
	programs func() ([]board.ProgramStaff, error),
	publish func(Notable)) *Notables {
	return &Notables{workspaces: workspaces, entries: entries, programs: programs, publish: publish,
		seen: map[[2]string]bool{}}
}

// Fill reads every workspace's notable candidates and refills the list with
// them: the start-up read, before the pages are served. It publishes
// nothing — the feed's pages read the list as they open — and a workspace
// whose read fails is skipped.
func (n *Notables) Fill() {
	if n == nil {
		return
	}
	wss, err := n.workspaces()
	if err != nil {
		log.Printf("notables: listing workspaces failed: %v", err)
		return
	}
	for _, ws := range wss {
		entries, err := n.entries(ws.Slug, "", notablesCap)
		if err != nil {
			log.Printf("notables: reading %s failed: %v", ws.Slug, err)
			continue
		}
		n.add(ws.Slug, entries, false)
	}
}

// Changed tells the tracker about one committed change: a story's change
// re-reads that story's notable candidates and folds in what is new. Every
// other kind reads nothing. A read that fails is logged and skipped.
func (n *Notables) Changed(c board.Change) {
	if n == nil || c.Kind != board.KindStory {
		return
	}
	entries, err := n.entries(c.Workspace, c.ID, notablesCap)
	if err != nil {
		log.Printf("notables: reading %s/%s failed: %v", c.Workspace, c.ID, err)
		return
	}
	n.add(c.Workspace, entries, true)
}

// List answers the list, newest first, as a copy the caller may keep. A nil
// tracker lists nothing.
func (n *Notables) List() []Notable {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]Notable, len(n.list))
	copy(out, n.list)
	return out
}

// add folds one read's entries into the list: each candidate worded, each
// entry taken once, inserted newest first, and trimmed to the cap. When
// announce is set — a live change, not the start-up refill — the events that
// survived the trim are published in the order they happened, oldest first;
// an event trimmed away at once is never published. The reads happen without
// the lock; the lock covers the list only.
func (n *Notables) add(ws string, entries []board.NotableEntry, announce bool) {
	rosters := map[string]bool{}
	rostersRead := false
	var fresh []Notable
	for _, e := range entries {
		program := false
		if e.Kind == "decision" && !strings.HasPrefix(e.Reason, "Answered") {
			if !rostersRead {
				rosters, rostersRead = n.rosterSet(), true
			}
			program = rosters[e.Actor]
		}
		text, ok := notableOf(e, program)
		if !ok {
			continue
		}
		key := [2]string{ws, e.ID}
		n.mu.Lock()
		dup := n.seen[key]
		if !dup {
			n.seen[key] = true
		}
		n.mu.Unlock()
		if dup {
			continue
		}
		fresh = append(fresh, Notable{Workspace: ws, Story: e.StoryID, StoryTitle: e.StoryTitle,
			Text: text, At: e.At, ID: e.ID, seq: entrySeq(e.ID)})
	}
	if len(fresh) == 0 {
		return
	}
	n.mu.Lock()
	for _, nt := range fresh {
		n.insert(nt)
	}
	for len(n.list) > notablesCap {
		n.list = n.list[:len(n.list)-1] // the oldest leaves
	}
	if !announce {
		n.mu.Unlock()
		return
	}
	survived := make(map[Notable]bool, len(n.list))
	for _, nt := range n.list {
		survived[nt] = true
	}
	n.mu.Unlock()
	// fresh is newest first, the read's order; published oldest first.
	for i := len(fresh) - 1; i >= 0; i-- {
		if survived[fresh[i]] && n.publish != nil {
			n.publish(fresh[i])
		}
	}
}

// insert puts nt into the list at its ordered place. The caller holds the
// lock. The list runs newest first, so nt goes before the first entry that
// is not newer than it.
func (n *Notables) insert(nt Notable) {
	i := sort.Search(len(n.list), func(i int) bool { return !newerNotable(n.list[i], nt) })
	n.list = slices.Insert(n.list, i, nt)
}

// newerNotable orders the list: newest first, with the deterministic
// tie-break — time, then workspace, then entry number — the desk keeps.
func newerNotable(a, b Notable) bool {
	ta, tb := notableAt(a.At), notableAt(b.At)
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	if a.Workspace != b.Workspace {
		return a.Workspace < b.Workspace
	}
	return a.seq > b.seq
}

// notableAt parses an event's time; one that will not parse sorts as the
// oldest, the desk's rule.
func notableAt(at string) time.Time {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}
	}
	return t
}

// entrySeq is the number of an entry's id (an L-number), for the tie-break.
func entrySeq(id string) int {
	_, n, _ := strings.Cut(id, "-")
	i, _ := strconv.Atoi(n)
	return i
}

// rosterSet lists the actors that own a roster: their logged decisions are
// notable, a person's are not. A failed read is no rosters.
func (n *Notables) rosterSet() map[string]bool {
	out := map[string]bool{}
	if n.programs == nil {
		return out
	}
	ps, err := n.programs()
	if err != nil {
		log.Printf("notables: listing program staff failed: %v", err)
		return out
	}
	for _, p := range ps {
		out[p.Actor] = true
	}
	return out
}

// notableOf words one candidate entry for the feed, and answers whether it
// is notable at all. The candidate read has already excluded the placement
// decisions a new story writes; what remains that is not on the closed list
// — an ordinary hold with no question's text, a person's decision, a
// decision Backpack itself wrote — words to nothing. The text is cut to one
// line, the events read's way.
func notableOf(e board.NotableEntry, program bool) (string, bool) {
	switch e.Kind {
	case "status":
		switch e.To {
		case "in_review":
			return "moved to review", true
		case "merged":
			line := "merged"
			if e.Into != "" {
				line = "merged into " + e.Into
			}
			if c := []rune(e.Commit); len(c) > 0 {
				line += " (" + string(c[:min(len(c), 7)]) + ")"
			}
			return line, true
		case "on_hold":
			if e.Text == "" {
				return "", false // an ordinary hold: no question's offered options
			}
			return "asked: " + cutLine(e.Reason), true // a hold with text is the question asked
		}
	case "decision":
		if strings.HasPrefix(e.Reason, "Answered") {
			return "answered: " + cutLine(e.Text), true // an answer is an answer whatever its actor
		}
		if program {
			return "decision: " + cutLine(e.Text) + " — " + cutLine(e.Reason), true
		}
	}
	return "", false
}

// cutLine keeps one line of at most notablesTextMax characters, cut on a
// rune, the events read's way.
func cutLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > notablesTextMax {
		return string(r[:notablesTextMax-1]) + "…"
	}
	return s
}
