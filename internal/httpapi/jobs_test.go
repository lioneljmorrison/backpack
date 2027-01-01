package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/health"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// giveBackWait stands in for the 15 minutes a vanished program is given.
const giveBackWait = 300 * time.Millisecond

// jobsRig is a real board with workspace "demo", a hub fed by its changes,
// and a server with two programs' tokens. Tokens are invented.
type jobsRig struct {
	b   *board.Board
	hub *live.Hub
	srv *httptest.Server

	// gave is told of each program whose stories went back, after giveBackWait.
	gave chan string

	mu     sync.Mutex
	tokens map[string]string
}

func newJobsRig(t *testing.T) *jobsRig {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	b.OnChat(hub.PublishChat)
	b.OnPause(hub.PublishPause)
	rig := &jobsRig{b: b, hub: hub, gave: make(chan string, 16), tokens: map[string]string{"bp_a": "prog-a", "bp_b": "prog-b"}}
	lookup := func(tok string) (string, bool, error) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		a, ok := rig.tokens[tok]
		return a, ok, nil
	}
	programs := live.NewPrograms(func(ws, program string) error {
		_, err := b.GiveBack(ws, program)
		rig.gave <- program
		return err
	}, giveBackWait)
	rig.srv = httptest.NewServer(New(map[string]health.Check{}, lookup, b, nil, hub, programs))
	rig.srv.Config.RegisterOnShutdown(programs.Close)
	rig.srv.Config.RegisterOnShutdown(hub.Close)
	t.Cleanup(rig.srv.Close)  // runs after the streams are closed
	t.Cleanup(programs.Close) // and after this: no wait outlives the test
	return rig
}

func (r *jobsRig) revoke(tok string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tokens, tok)
}

// story adds a story and, when mark is set, marks it for automatic building.
func (r *jobsRig) story(t *testing.T, title string, mark bool) string {
	t.Helper()
	s, err := r.b.AddStory("demo", "tester", board.NewStory{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	if mark {
		yes := true
		if _, err := r.b.UpdateStory("demo", "tester", s.ID, board.StoryPatch{AutoBuild: &yes}); err != nil {
			t.Fatal(err)
		}
	}
	return s.ID
}

// stream is an open jobs connection. Its lines arrive as they are sent; the
// channel closes when the stream ends.
type stream struct {
	lines chan string
	close func()
}

func (r *jobsRig) open(t *testing.T, token string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", r.srv.URL+"/v1/workspaces/demo/jobs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		cancel()
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	s := &stream{lines: make(chan string, 256), close: cancel}
	go func() {
		defer close(s.lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			s.lines <- sc.Text()
		}
		resp.Body.Close()
	}()
	t.Cleanup(cancel)
	return s
}

type jobList struct {
	Build  []struct{ Story, Repo string }
	Taken  []string
	Review []reviewJob
	Chat   []chatJob // the feed gained its chat list with S-156
	// TryAgain is there only while a person waits for a paused program.
	TryAgain bool `json:"try_again"`
}

type reviewJob struct {
	Story        string `json:"story"`
	ChecksFailed string `json:"checks_failed"`
}

func (l jobList) ids() []string {
	out := []string{}
	for _, j := range l.Build {
		out = append(out, j.Story)
	}
	return out
}

// nextList waits for the next jobs event. ok is false when the stream ended
// or nothing came within wait; ended says which.
func (s *stream) nextList(wait time.Duration) (l jobList, raw string, ok, ended bool) {
	deadline := time.After(wait)
	for {
		select {
		case line, open := <-s.lines:
			if !open {
				return l, "", false, true
			}
			if d, found := strings.CutPrefix(line, "data: "); found {
				if err := json.Unmarshal([]byte(d), &l); err != nil {
					panic(fmt.Sprintf("data %q: %v", d, err))
				}
				return l, d, true, false
			}
		case <-deadline:
			return l, "", false, false
		}
	}
}

func (s *stream) mustList(t *testing.T) jobList {
	t.Helper()
	l, _, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	return l
}

func (s *stream) wantNothing(t *testing.T) {
	t.Helper()
	if l, _, ok, _ := s.nextList(300 * time.Millisecond); ok {
		t.Fatalf("an unexpected list arrived: %+v", l)
	}
}

func (s *stream) wantEnd(t *testing.T) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, open := <-s.lines:
			if !open {
				return
			}
		case <-deadline:
			t.Fatal("the stream did not end")
		}
	}
}

func TestJobsNeedAToken(t *testing.T) {
	r := newJobsRig(t)
	resp, err := r.srv.Client().Get(r.srv.URL + "/v1/workspaces/demo/jobs")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", resp.StatusCode)
	}
}

func TestJobsForAnUnknownWorkspaceAreAJSONNotFoundBeforeAnyStream(t *testing.T) {
	r := newJobsRig(t)
	req, _ := http.NewRequest("GET", r.srv.URL+"/v1/workspaces/nowhere/jobs", nil)
	req.Header.Set("Authorization", "Bearer bp_a")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestConnectingGivesTheWholeListAtOnceWithEmptyListsNotNull(t *testing.T) {
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	_, raw, ok, _ := s.nextList(3 * time.Second)
	// The feed gained its instructions list with S-114 and its chat list with
	// S-156: both always present and empty when there is nothing to carry.
	if !ok || raw != `{"build":[],"taken":[],"review":[],"instructions":[],"chat":[],"refresh_models":[],"source_limits":[],"add_sources":[],"models_off":[],"models_on":[],"models_off_jobs":[]}` {
		t.Fatalf("empty board: %q", raw)
	}

	one, two := r.story(t, "one", true), r.story(t, "two", true)
	r.story(t, "unmarked", false)
	l := r.open(t, "bp_a").mustList(t)
	if !slices.Equal(l.ids(), []string{one, two}) || len(l.Taken) != 0 || l.Build[0].Repo == "" {
		t.Fatalf("list %+v", l)
	}
}

const (
	jobsReviewRepo   = "https://github.example/acme/widgets"
	jobsReviewPR     = jobsReviewRepo + "/pull/7"
	jobsReviewBranch = "feature/x"
)

func (r *jobsRig) sendToReview(t *testing.T, actor, title string) string {
	t.Helper()
	id := r.story(t, title, false)
	for _, move := range []board.StatusChange{
		{To: board.InProgress, Branch: jobsReviewBranch},
		{To: board.InReview, PRURL: jobsReviewPR},
	} {
		if _, err := r.b.SetStatus("demo", actor, id, move); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestJobsStreamListsEachProgramsOwnReviewsInRankOrder(t *testing.T) {
	r := newJobsRig(t)
	one := r.sendToReview(t, "prog-a", "One")
	other := r.sendToReview(t, "prog-b", "Other")
	two := r.sendToReview(t, "prog-a", "Two")
	if _, err := r.b.MoveStory("demo", "tester", two, board.Position{Before: one}); err != nil {
		t.Fatal(err)
	}
	a := r.open(t, "bp_a")
	l, raw, ok, _ := a.nextList(3 * time.Second)
	if !ok || !slices.Equal(l.Review, []reviewJob{{Story: two}, {Story: one}}) || strings.Contains(raw, `"checks_failed"`) {
		t.Fatalf("prog-a review list: %q", raw)
	}
	if got := r.open(t, "bp_b").mustList(t); !slices.Equal(got.Review, []reviewJob{{Story: other}}) {
		t.Fatalf("prog-b review list: %+v", got)
	}
}

func TestMergingAPullRequestPushesAJobsListWithoutTheReview(t *testing.T) {
	r := newJobsRig(t)
	id := r.sendToReview(t, "prog-a", "To merge")
	s := r.open(t, "bp_a")
	before := s.mustList(t)
	ids, skipped, err := r.b.MergePullRequest("demo", jobsReviewPR, "abc123", "main")
	if err != nil || !slices.Equal(ids, []string{id}) || len(skipped) != 0 {
		t.Fatalf("merge: ids %v, skipped %v, error %v", ids, skipped, err)
	}
	after, raw, ok, _ := s.nextList(3 * time.Second)
	if !ok || !slices.Equal(before.Review, []reviewJob{{Story: id}}) || after.Review == nil || len(after.Review) != 0 ||
		!slices.Equal(before.Build, after.Build) || !slices.Equal(before.Taken, after.Taken) {
		t.Fatalf("review after merge: before %+v, next list %q", before, raw)
	}
}

func TestFailedRunsPushNewReviewTextAndRedeliveryPushesNothing(t *testing.T) {
	r := newJobsRig(t)
	id := r.sendToReview(t, "prog-a", "To check")
	s := r.open(t, "bp_a")
	s.mustList(t)
	const first, second = `Workflow "CI" ended with failure`, `Workflow "CI" timed out`
	for _, failure := range []string{first, second} {
		ids, skipped, err := r.b.NoteFailedRun("demo", jobsReviewBranch, jobsReviewRepo, failure)
		if err != nil || !slices.Equal(ids, []string{id}) || skipped != "" {
			t.Fatalf("note: ids %v, skipped %q, error %v", ids, skipped, err)
		}
		if got := s.mustList(t); !slices.Equal(got.Review, []reviewJob{{Story: id, ChecksFailed: failure}}) {
			t.Fatalf("review list for %q: %+v", failure, got)
		}
	}
	// Redeliver the older failure so an accidental overwrite would change the list.
	ids, skipped, err := r.b.NoteFailedRun("demo", jobsReviewBranch, jobsReviewRepo, first)
	if err != nil || len(ids) != 0 || skipped == "" {
		t.Fatalf("repeat: ids %v, skipped %q, error %v", ids, skipped, err)
	}
	s.wantNothing(t)
}

func TestAChangePushesANewListAndAnUnrelatedOneSendsNothing(t *testing.T) {
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	s.mustList(t)

	r.story(t, "plain", false)
	s.wantNothing(t)
	id := r.story(t, "marked", true)
	if l := s.mustList(t); !slices.Equal(l.ids(), []string{id}) {
		t.Fatalf("list %+v", l)
	}
	s.wantNothing(t)
}

func TestChangesMadeWhileDisconnectedAppearOnReconnect(t *testing.T) {
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	s.mustList(t)
	s.close()
	s.wantEnd(t)

	id := r.story(t, "meanwhile", true)
	if l := r.open(t, "bp_a").mustList(t); !slices.Equal(l.ids(), []string{id}) {
		t.Fatalf("list %+v", l)
	}
}

func TestABurstOfChangesLeavesTheClientHoldingTheRightFinalList(t *testing.T) {
	r := newJobsRig(t)
	open := func() (*stream, jobList) { s := r.open(t, "bp_a"); return s, s.mustList(t) }
	s, held := open()
	for i := range 20 { // 40 changes: an add and a mark each, more than the hub buffers
		r.story(t, fmt.Sprintf("job %d", i), true)
	}
	final, err := r.b.Jobs("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Equal(held.ids(), idsOf(final)) {
		if time.Now().After(deadline) {
			t.Fatalf("client holds %v, board has %v", held.ids(), idsOf(final))
		}
		l, _, ok, ended := s.nextList(2 * time.Second)
		switch {
		case ok:
			held = l
		case ended: // dropped: reconnect and take the whole list
			s, held = open()
		}
	}
}

func idsOf(l board.JobList) []string {
	out := []string{}
	for _, j := range l.Build {
		out = append(out, j.Story)
	}
	return out
}

func TestWhenOneProgramTakesAJobItLeavesBothListsAndIsTakenOnlyForTheWinner(t *testing.T) {
	r := newJobsRig(t)
	id := r.story(t, "contested", true)
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if l := a.mustList(t); !slices.Equal(l.ids(), []string{id}) {
		t.Fatalf("a: %+v", l)
	}
	b.mustList(t)

	if _, err := r.b.SetStatus("demo", "prog-a", id, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	la, lb := a.mustList(t), b.mustList(t)
	if len(la.Build) != 0 || !slices.Equal(la.Taken, []string{id}) {
		t.Fatalf("winner: %+v", la)
	}
	if len(lb.Build) != 0 || len(lb.Taken) != 0 {
		t.Fatalf("loser: %+v", lb)
	}
}

func TestAStreamPingsAndEndsWhenItsTokenIsRevoked(t *testing.T) {
	old := jobsPingEvery
	jobsPingEvery = 30 * time.Millisecond
	t.Cleanup(func() { jobsPingEvery = old })
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	s.mustList(t)
	deadline := time.After(3 * time.Second)
	for pinged := false; !pinged; {
		select {
		case line := <-s.lines:
			pinged = line == ": ping"
		case <-deadline:
			t.Fatal("no ping")
		}
	}
	r.revoke("bp_a")
	s.wantEnd(t)
}

func TestShuttingTheServerDownEndsTheStream(t *testing.T) {
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	s.mustList(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go r.srv.Config.Shutdown(ctx)
	s.wantEnd(t)
}

// A flood of changes far past the hub's buffer drops the watcher whatever the
// handler is doing, so the stream must end, and a reconnect must give the
// whole, right list.
func TestAStreamTheHubDropsEndsAndReconnectingGivesTheFullList(t *testing.T) {
	r := newJobsRig(t)
	s := r.open(t, "bp_a")
	s.mustList(t)
	want := []string{r.story(t, "one", true), r.story(t, "two", true)}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				for range 10 * live.Buffer {
					r.hub.Publish(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
				}
			}
		}
	}()
	s.wantEnd(t) // fails after its deadline if the stream is never dropped
	close(stop)
	<-done

	if l := r.open(t, "bp_a").mustList(t); !slices.Equal(l.ids(), want) {
		t.Fatalf("after reconnecting %v, want %v", l.ids(), want)
	}
}

func TestApprovingAPhaseAndAFollowUpReachTheJobStream(t *testing.T) {
	r := newJobsRig(t)
	if _, err := r.b.AddPhase("demo", "tester", "One", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.b.AddStory("demo", "agent", board.NewStory{Title: "Build", Phase: 1, Proposed: true, Reasoning: "needed"}); err != nil {
		t.Fatal(err)
	}
	s := r.open(t, "bp_a")
	if l := s.mustList(t); len(l.Build) != 0 {
		t.Fatalf("first list %+v", l)
	}
	if _, err := r.b.ApprovePhase("demo", "tester", 1, []string{"S-1"}, nil); err != nil {
		t.Fatal(err)
	}
	var got jobList
	for len(got.Build) == 0 {
		got = s.mustList(t)
	}
	if !slices.Equal(got.ids(), []string{"S-1"}) {
		t.Fatalf("after approval %+v", got)
	}
	if _, err := r.b.AddStory("demo", "agent", board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "a gap"}); err != nil {
		t.Fatal(err)
	}
	for len(got.Build) < 2 {
		got = s.mustList(t)
	}
	if !slices.Equal(got.ids(), []string{"S-1", "S-2"}) {
		t.Fatalf("after follow-up %+v", got)
	}
}
