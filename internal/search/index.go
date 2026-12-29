// Package search keeps a Typesense index of each workspace and answers
// searches by keyword and by meaning. The index is only ever rebuilt from the
// board; nothing reads it to make a board decision.
package search

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// ErrUnavailable means Typesense could not answer.
var ErrUnavailable = errors.New("search unavailable")

// ErrRebuilding is the ErrUnavailable of a workspace whose index is being
// rebuilt, or is missing and about to be.
var ErrRebuilding = fmt.Errorf("%w: it is being rebuilt, try again shortly", ErrUnavailable)

// errNotListed means a rebuild of everything never began.
var errNotListed = errors.New("the workspaces could not be listed")

const (
	// model embeds text inside Typesense itself, so tracked content never
	// leaves the host.
	model = "ts/all-MiniLM-L12-v2"
	// maxDistance leaves out matches by meaning weaker than this. Measured on
	// invented fixtures: paraphrases came in under 0.72, unrelated items at
	// 0.83 and above. Keyword matches are kept whatever their distance.
	maxDistance = 0.75
	maxResults  = 10
	// reportTimeout bounds syncing one change, embedding included.
	reportTimeout = 10 * time.Second
	// dropTimeout bounds removing the half-filled index of a failed rebuild.
	dropTimeout = 5 * time.Second
)

// Result is one match.
type Result struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is a story's status or an idea's state; a phase has none. A merged
	// story's reads "merged:main", with the branch it reached; a released
	// story's is plain "released".
	State string `json:"state,omitempty"`
}

// doc is one entry in a workspace's collection. Meaning is read from the
// title and summary only: the model reads just the first few hundred words,
// and a long log would drown out what the item is about. Keywords match
// every text field.
type doc struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
	State   string `json:"state"`
}

// schema is a workspace collection's shape. A rebuild always recreates the
// collection, so a change here applies at the next start or reindex.
func schema(name string) map[string]any {
	text := func(n string) map[string]any { return map[string]any{"name": n, "type": "string"} }
	stored := func(n string) map[string]any {
		return map[string]any{"name": n, "type": "string", "index": false, "optional": true}
	}
	return map[string]any{
		"name": name,
		"fields": []map[string]any{
			stored("kind"), stored("ref"), stored("state"),
			text("title"), text("summary"), text("detail"),
			{"name": "embedding", "type": "float[]", "embed": map[string]any{
				"from": []string{"title", "summary"}, "model_config": map[string]any{"model_name": model},
			}},
		},
	}
}

// Index is every workspace's search index: one collection per workspace,
// named by its slug after a fixed prefix.
type Index struct {
	c      client
	b      *board.Board
	prefix string

	mu sync.Mutex
	// rebuilds holds the workspaces being rebuilt now.
	rebuilds map[string]*rebuild
	// broken is what waits for repair, by workspace; all is set while every
	// index does. wake tells Run there is a reason to look.
	broken map[string]*damage
	all    bool
	wake   chan struct{}
}

// rebuild is one workspace's rebuild while it runs. Its collection is
// incomplete, so searches there are refused and changes wait here.
type rebuild struct {
	pending []board.Change // changes to replay once the collection is filled
	done    chan struct{}  // closed when the rebuild ends
}

// New returns the index of b on the Typesense at baseURL.
func New(baseURL, key, prefix string, b *board.Board) *Index {
	return &Index{c: client{baseURL: baseURL, key: key}, b: b, prefix: prefix,
		rebuilds: map[string]*rebuild{}, broken: map[string]*damage{}, wake: make(chan struct{}, 1)}
}

func (x *Index) collection(ws string) string { return x.prefix + ws }

// Report syncs a change, for the board's OnChange. The board change has
// already been saved, so a failure is logged and kept for Run to repair.
func (x *Index) Report(c board.Change) {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	if err := x.Sync(ctx, c); err != nil {
		x.failed(c, err)
	} else {
		x.answered()
	}
}

// replay syncs a change that waited, as Report would have. The rebuild it
// waited for uses sync; a repair uses Sync, which stands aside for a rebuild.
func (x *Index) replay(ctx context.Context, c board.Change, with func(context.Context, board.Change) error) error {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	err := with(ctx, c)
	if err != nil {
		x.failed(c, err)
	}
	return err
}

func (x *Index) failed(c board.Change, err error) {
	what := strings.TrimSpace(c.Workspace + " " + c.ID)
	if refused(err) {
		log.Printf("search: %s: %v", what, err)
		return
	}
	log.Printf("search: %s: %v (waits for repair)", what, err)
	x.mark(c, err)
}

// Sync reads the changed item back from the board and replaces its entry.
// A new workspace gets its collection. While the workspace is being rebuilt
// the change is kept for the end of the rebuild instead, so a board write
// never waits for one.
func (x *Index) Sync(ctx context.Context, c board.Change) error {
	if x.queue(c) {
		return nil
	}
	err := x.sync(ctx, c)
	if c.Kind != board.KindWorkspace && x.queue(c) {
		// A rebuild began meanwhile: this entry may have gone into the
		// collection it dropped, or over a newer one.
		return nil
	}
	return err
}

// queue keeps a change for the end of its workspace's rebuild, and answers
// false when none is running. A change already waiting is kept once: its
// item is read back from the board when it is replayed.
func (x *Index) queue(c board.Change) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	r := x.rebuilds[c.Workspace]
	if r == nil {
		return false
	}
	if !slices.Contains(r.pending, c) {
		r.pending = append(r.pending, c)
	}
	return true
}

func (x *Index) sync(ctx context.Context, c board.Change) error {
	var d doc
	switch c.Kind {
	case board.KindWorkspace:
		return x.Rebuild(ctx, c.Workspace)
	case board.KindBranch:
		return nil // branches are not searched; the stories that moved have their own notices
	case board.KindStory:
		s, err := x.b.Story(c.Workspace, c.ID)
		if err != nil {
			return err
		}
		entries, err := x.b.Log(c.Workspace, c.ID)
		if err != nil {
			return err
		}
		d = storyDoc(s, entries)
	case board.KindIdea:
		i, err := x.b.Idea(c.Workspace, c.ID)
		if err != nil {
			return err
		}
		d = ideaDoc(i)
	case board.KindPhase:
		ps, err := x.b.Phases(c.Workspace)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ps, func(p board.Phase) bool { return strconv.Itoa(p.Number) == c.ID })
		if i < 0 {
			return fmt.Errorf("no phase %s", c.ID)
		}
		d = phaseDoc(ps[i])
	default:
		return fmt.Errorf("unknown change kind %q", c.Kind)
	}
	err := x.c.upsert(ctx, x.collection(c.Workspace), d)
	if errors.Is(err, errNoCollection) {
		return fmt.Errorf("%w: %s: %w", ErrUnavailable, c.Workspace, errNoCollection)
	}
	return err
}

// Rebuild drops a workspace's collection and refills it from the board, then
// replays the changes made meanwhile. Until it ends, searches there are
// unavailable. One that finds another running waits for it first. A rebuild
// that fails part-way leaves no collection, so a search never answers from
// half an index, and is kept for Run to repair.
func (x *Index) Rebuild(ctx context.Context, ws string) error {
	r, err := x.begin(ctx, ws)
	if err != nil {
		return err
	}
	err = x.refill(ctx, ws)
	for {
		cs := x.next(ws, r, err != nil)
		if len(cs) == 0 {
			if err != nil {
				x.mark(board.Change{Workspace: ws, Kind: board.KindWorkspace}, err)
			}
			return err
		}
		if slices.ContainsFunc(cs, func(c board.Change) bool { return c.Kind == board.KindWorkspace }) {
			err = x.refill(ctx, ws) // reads every other change too
			continue
		}
		for _, c := range cs {
			_ = x.replay(ctx, c, x.sync) // kept for repair when it fails
		}
	}
}

// begin marks a workspace as being rebuilt, once no other rebuild of it runs.
// The rebuild reads everything, so it covers what was broken there until now.
func (x *Index) begin(ctx context.Context, ws string) (*rebuild, error) {
	for {
		x.mu.Lock()
		running := x.rebuilds[ws]
		if running == nil {
			r := &rebuild{done: make(chan struct{})}
			x.rebuilds[ws] = r
			delete(x.broken, ws)
			x.mu.Unlock()
			return r, nil
		}
		x.mu.Unlock()
		select {
		case <-running.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// next takes the changes waiting on a rebuild. With none, or when the
// rebuild failed, it ends the rebuild under the same lock, so no change can
// be queued after the last look.
func (x *Index) next(ws string, r *rebuild, failed bool) []board.Change {
	x.mu.Lock()
	defer x.mu.Unlock()
	cs := r.pending
	r.pending = nil
	if failed || len(cs) == 0 {
		delete(x.rebuilds, ws)
		close(r.done)
		return nil
	}
	return cs
}

func (x *Index) rebuilding(ws string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.rebuilds[ws] != nil
}

// refill replaces a workspace's collection with one filled from the board.
func (x *Index) refill(ctx context.Context, ws string) error {
	ds, err := x.docs(ws)
	if err != nil {
		return err
	}
	name := x.collection(ws)
	if err := x.c.drop(ctx, name); err != nil {
		return err
	}
	err = x.c.create(ctx, schema(name))
	if err == nil {
		err = x.c.importDocs(ctx, name, ds)
	}
	if err != nil {
		// The rebuild's own time may be what ran out.
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), dropTimeout)
		defer cancel()
		if derr := x.c.drop(clean, name); derr != nil {
			err = errors.Join(err, fmt.Errorf("the half-filled index was not dropped: %w", derr))
		}
	}
	return err
}

// slugShape is what a workspace slug looks like; Drop accepts nothing else, so
// it can only ever reach a collection a workspace's name gives.
var slugShape = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Drop removes a workspace's collection, for a workspace that no longer has
// an index of its own (one joined into another). A collection that is not
// there is already dropped. It takes only a workspace slug, never a bare
// collection name, so the one collection it can reach is prefix + slug.
func (x *Index) Drop(ctx context.Context, ws string) error {
	if len(ws) > 64 || !slugShape.MatchString(ws) {
		return fmt.Errorf("search: %q is not a workspace slug", ws)
	}
	return x.c.drop(ctx, x.collection(ws))
}

// Warm makes sure Typesense has the embedding model, by creating and
// dropping a collection that uses it. On a new Typesense volume this
// downloads the model, which can take longer than syncing one change is
// allowed; done at start, before the rebuild lists the workspaces, it means
// one created meanwhile is still indexed. The name starts with an underscore,
// which no workspace slug can. A collection left by a start that was cut
// short is dropped first.
func (x *Index) Warm(ctx context.Context) error {
	name := x.prefix + "_warm"
	if err := x.c.drop(ctx, name); err != nil {
		return err
	}
	if err := x.c.create(ctx, schema(name)); err != nil {
		return err
	}
	return x.c.drop(ctx, name)
}

// RebuildAll rebuilds every workspace, giving each its own time limit and
// going on past one that fails. It stops when ctx ends.
func (x *Index) RebuildAll(ctx context.Context, each time.Duration) error {
	ws, err := x.b.Workspaces()
	if err != nil {
		return fmt.Errorf("%w: %w", errNotListed, err)
	}
	var errs []error
	for _, w := range ws {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		one, cancel := context.WithTimeout(ctx, each)
		err := x.Rebuild(one, w.Slug)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", w.Slug, err))
		}
	}
	return errors.Join(errs...)
}

// docs is every entry a workspace's collection holds.
func (x *Index) docs(ws string) ([]doc, error) {
	stories, err := x.b.Stories(ws)
	if err != nil {
		return nil, err
	}
	var ds []doc
	for _, s := range stories {
		entries, err := x.b.Log(ws, s.ID)
		if err != nil {
			return nil, err
		}
		ds = append(ds, storyDoc(s, entries))
	}
	ideas, err := x.b.Ideas(ws)
	if err != nil {
		return nil, err
	}
	for _, i := range ideas {
		ds = append(ds, ideaDoc(i))
	}
	phases, err := x.b.Phases(ws)
	if err != nil {
		return nil, err
	}
	for _, p := range phases {
		ds = append(ds, phaseDoc(p))
	}
	return ds, nil
}

// Search finds a workspace's stories, ideas and phases by keyword and by
// meaning, best first.
func (x *Index) Search(ctx context.Context, ws, q string) ([]Result, error) {
	return x.search(ctx, ws, q, "")
}

// Scopes name where SearchNear looked.
const (
	ScopeStory     = "story"
	ScopeWorkspace = "workspace"
)

// SearchNear searches a story's neighbourhood first, as the board works it
// out (Board.Near): the index only ranks inside it. When nothing matches
// there it searches the whole workspace. The scope it used comes back. An
// unknown story is NotFound.
func (x *Index) SearchNear(ctx context.Context, ws, q, story string) ([]Result, string, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, "", &board.Error{Kind: board.Invalid, Msg: "a search needs a query"}
	}
	if err := x.workspaceExists(ws); err != nil {
		return nil, "", err
	}
	n, err := x.b.Near(ws, story)
	if err != nil {
		return nil, "", err
	}
	ids := slices.Clone(n.Stories)
	ids = append(ids, n.Ideas...)
	if n.Phase != 0 {
		ids = append(ids, "P-"+strconv.Itoa(n.Phase))
	}
	// Backticks let Typesense read the hyphen in an id as part of it.
	for i, id := range ids {
		ids[i] = "`" + id + "`"
	}
	rs, err := x.search(ctx, ws, q, "id:["+strings.Join(ids, ",")+"]")
	if err != nil || len(rs) > 0 {
		return rs, ScopeStory, err
	}
	rs, err = x.search(ctx, ws, q, "")
	return rs, ScopeWorkspace, err
}

func (x *Index) workspaceExists(ws string) error {
	// The board's own lookup, so a joined workspace gets its pointer.
	_, err := x.b.Repos(ws)
	return err
}

// search runs one query, narrowed by filter when it is not empty.
func (x *Index) search(ctx context.Context, ws, q, filter string) ([]Result, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, &board.Error{Kind: board.Invalid, Msg: "a search needs a query"}
	}
	if err := x.workspaceExists(ws); err != nil {
		return nil, err
	}
	if x.rebuilding(ws) {
		return nil, ErrRebuilding
	}
	params := url.Values{
		"q":              {q},
		"query_by":       {"title,summary,detail,embedding"},
		"vector_query":   {fmt.Sprintf("embedding:([], distance_threshold:%v)", maxDistance)},
		"exclude_fields": {"embedding"},
		"per_page":       {strconv.Itoa(maxResults)},
	}
	if filter != "" {
		params.Set("filter_by", filter)
	}
	var res struct {
		Hits []struct {
			Document doc `json:"document"`
		} `json:"hits"`
	}
	err := x.c.search(ctx, x.collection(ws), params, &res)
	if x.rebuilding(ws) {
		return nil, ErrRebuilding // it began while the query ran
	}
	if errors.Is(err, errNoCollection) {
		x.mark(board.Change{Workspace: ws, Kind: board.KindWorkspace}, err)
		x.answered()
		return nil, ErrRebuilding
	}
	if err != nil {
		return nil, err
	}
	x.answered()
	out := make([]Result, 0, len(res.Hits))
	for _, h := range res.Hits {
		d := h.Document
		out = append(out, Result{Kind: d.Kind, ID: d.Ref, Title: d.Title, State: d.State})
	}
	return out, nil
}

func storyDoc(s board.Story, entries []board.LogEntry) doc {
	detail := []string{s.Kind, s.Plan, s.HoldReason, s.Workaround}
	for _, e := range entries {
		detail = append(detail, e.Text, e.Reason)
	}
	state := board.Move{To: s.Status}
	if s.Status == board.Merged {
		state.Into = s.Into // only a merged story is in a branch's column
	}
	return doc{ID: s.ID, Kind: board.KindStory, Ref: s.ID, Title: s.Title,
		Summary: join(s.Description, s.Goal), Detail: join(detail...),
		State: state.String()}
}

func ideaDoc(i board.Idea) doc {
	return doc{ID: i.ID, Kind: board.KindIdea, Ref: i.ID, Title: i.Title,
		Summary: i.Context, Detail: i.DropReason, State: i.State}
}

func phaseDoc(p board.Phase) doc {
	goals := []string{p.Description}
	for _, g := range p.Goals {
		goals = append(goals, g.Text)
	}
	n := strconv.Itoa(p.Number)
	return doc{ID: "P-" + n, Kind: board.KindPhase, Ref: n, Title: p.Title, Summary: join(goals...)}
}

// join keeps the non-empty parts, one per line.
func join(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n")
}
