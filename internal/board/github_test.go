package board_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Fixtures are invented: the repository, branches and pull requests below do
// not exist.

const (
	hookRepo = "https://github.example/acme/widgets"
	hookPR   = hookRepo + "/pull/7"
)

// toReview puts story id in review on branch with pull request pr.
func toReview(t *testing.T, b *board.Board, id, branch, pr string) {
	t.Helper()
	setStatus(t, b, id, board.StatusChange{To: board.InProgress, Branch: branch})
	setStatus(t, b, id, board.StatusChange{To: board.InReview, PRURL: pr})
}

// inReviewOnGitHub is a workspace whose one repository has a URL, with story
// S-1 in review on branch feature/x with pull request hookPR.
func inReviewOnGitHub(t *testing.T, repoURL string) *board.Board {
	t.Helper()
	b := newBoard(t)
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo", RepoURL: repoURL}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddStory("demo", actor, board.NewStory{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	toReview(t, b, "S-1", "feature/x", hookPR)
	return b
}

// twoOnOnePR adds S-2, in review on the same branch and pull request as S-1,
// and S-3, in review on the same branch name in another repository.
func twoOnOnePR(t *testing.T, repoURL string) *board.Board {
	t.Helper()
	b := inReviewOnGitHub(t, repoURL)
	if _, err := b.AddRepo("demo", actor, board.Repo{Name: "other", URL: "https://github.example/acme/other"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []board.NewStory{{Title: "Two", Repo: "demo"}, {Title: "Three", Repo: "other"}} {
		if _, err := b.AddStory("demo", actor, s); err != nil {
			t.Fatal(err)
		}
	}
	toReview(t, b, "S-2", "feature/x", hookPR)
	toReview(t, b, "S-3", "feature/x", "https://github.example/acme/other/pull/3")
	return b
}

func TestAMergedPullRequestMergesItsInReviewStoryAsBackpack(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	ids, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || !slices.Equal(ids, []string{"S-1"}) || len(skipped) != 0 {
		t.Fatalf("got %q, %q, %v", ids, skipped, err)
	}
	s := wantStatus(t, b, "S-1", board.Merged)
	if s.Into != "main" {
		t.Fatalf("merged into %q", s.Into)
	}
	l := readLog(t, b, "S-1")
	last := l[len(l)-1]
	if last.Kind != "status" || last.Actor != board.BackpackActor || last.Commit != "abc123" || last.Into != "main" {
		t.Fatalf("last entry %+v", last)
	}
	if len(got) != 1 || got[0] != (board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"}) {
		t.Fatalf("announced %v", got)
	}
}

func TestEveryStoryOfAPullRequestMergesAndOnlyThose(t *testing.T) {
	b := twoOnOnePR(t, hookRepo)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	ids, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || !slices.Equal(ids, []string{"S-1", "S-2"}) || len(skipped) != 0 {
		t.Fatalf("got %q, %q, %v", ids, skipped, err)
	}
	wantStatus(t, b, "S-1", board.Merged)
	wantStatus(t, b, "S-2", board.Merged)
	wantStatus(t, b, "S-3", board.InReview)
	if len(got) != 2 || got[0].ID != "S-1" || got[1].ID != "S-2" {
		t.Fatalf("announced %v", got)
	}
}

func TestOneStoryAlreadyMergedDoesNotStopTheOther(t *testing.T) {
	b := twoOnOnePR(t, hookRepo)
	setStatus(t, b, "S-1", board.StatusChange{To: board.Merged, Commit: "c0", Into: "main"})
	ids, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || !slices.Equal(ids, []string{"S-2"}) || len(skipped) != 1 || !strings.Contains(skipped[0], "S-1 is merged") {
		t.Fatalf("got %q, %q, %v", ids, skipped, err)
	}
	wantStatus(t, b, "S-2", board.Merged)
}

func TestAStoryTheRulesRefuseIsReportedAndTheRestOfThePullRequestMerges(t *testing.T) {
	b := newBoard(t)
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo", RepoURL: hookRepo}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Blocker", "Blocked", "Free"} {
		if _, err := b.AddStory("demo", actor, board.NewStory{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	toReview(t, b, "S-2", "feature/x", hookPR)
	toReview(t, b, "S-3", "feature/x", hookPR)
	if _, err := b.AddDependency("demo", actor, "S-2", "S-1"); err != nil { // S-1 is still in the backlog
		t.Fatal(err)
	}
	ids, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || !slices.Equal(ids, []string{"S-3"}) || len(skipped) != 1 || !strings.Contains(skipped[0], "S-2") {
		t.Fatalf("got %q, %q, %v", ids, skipped, err)
	}
	wantStatus(t, b, "S-2", board.InReview)
	wantStatus(t, b, "S-3", board.Merged)
}

func TestAMergeThatCannotBeRecordedChangesNothingAndSaysWhy(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })
	before := len(readLog(t, b, "S-1"))

	for name, c := range map[string]struct{ pr, into, why string }{
		"unknown pull request": {hookRepo + "/pull/99", "main", "no story"},
		"unknown branch":       {hookPR, "no-such-branch", "no-such-branch"},
		"unstorable text":      {hookPR, "ma\x00in", "cannot contain"},
	} {
		ids, skipped, err := b.MergePullRequest("demo", c.pr, "abc123", c.into)
		if err != nil || len(ids) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0], c.why) {
			t.Fatalf("%s: %q, %q, %v", name, ids, skipped, err)
		}
	}
	wantStatus(t, b, "S-1", board.InReview)
	if after := len(readLog(t, b, "S-1")); after != before || len(got) != 0 {
		t.Fatalf("log %d -> %d, announced %v", before, after, got)
	}
}

func TestAPullRequestMergedTwiceOrOutsideReviewChangesNothing(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	if _, _, err := b.MergePullRequest("demo", hookPR, "abc123", "main"); err != nil {
		t.Fatal(err)
	}
	n := len(readLog(t, b, "S-1"))
	ids, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || len(ids) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0], "merged") {
		t.Fatalf("repeat: %q, %q, %v", ids, skipped, err)
	}
	if len(readLog(t, b, "S-1")) != n {
		t.Fatal("the repeat wrote a log entry")
	}

	// A story that is not in review yet is left alone too.
	c := inReviewOnGitHub(t, hookRepo)
	setStatus(t, c, "S-1", board.StatusChange{To: board.InProgress})
	if ids, skipped, err := c.MergePullRequest("demo", hookPR, "abc123", "main"); err != nil || len(ids) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0], "in progress") {
		t.Fatalf("not in review: %q, %q, %v", ids, skipped, err)
	}
}

func TestMergingInAWorkspaceThatDoesNotExistIsNotFound(t *testing.T) {
	b := newBoard(t)
	_, _, err := b.MergePullRequest("nowhere", hookPR, "abc", "main")
	wantKind(t, err, board.NotFound)
}

func TestAFailedRunIsNotedOnceOnTheInReviewStoryOfItsBranchAndRepository(t *testing.T) {
	for name, repoURL := range map[string]string{"by the repository URL": hookRepo, "by the pull request link": ""} {
		t.Run(name, func(t *testing.T) {
			b := inReviewOnGitHub(t, repoURL)
			var got []board.Change
			b.OnChange(func(c board.Change) { got = append(got, c) })
			text := `Workflow "CI" ended with failure: ` + hookRepo + "/actions/runs/5"

			ids, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, text)
			if err != nil || !slices.Equal(ids, []string{"S-1"}) || skipped != "" {
				t.Fatalf("got %q, %q, %v", ids, skipped, err)
			}
			wantStatus(t, b, "S-1", board.InReview)
			l := readLog(t, b, "S-1")
			last := l[len(l)-1]
			if last.Kind != "note" || last.Actor != board.BackpackActor || last.Text != text {
				t.Fatalf("last entry %+v", last)
			}
			if len(got) != 1 || got[0].ID != "S-1" {
				t.Fatalf("announced %v", got)
			}

			ids, skipped, err = b.NoteFailedRun("demo", "feature/x", hookRepo, text)
			if err != nil || len(ids) != 0 || skipped == "" || len(readLog(t, b, "S-1")) != len(l) || len(got) != 1 {
				t.Fatalf("redelivery: %q, %q, %v, log %d", ids, skipped, err, len(readLog(t, b, "S-1")))
			}
		})
	}
}

func TestStoryJSONShowsTheFailureOnlyDuringThatReview(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	const failure = "CI failed"
	checks := func(want string) {
		t.Helper()
		s, err := b.Story("demo", "S-1")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		got, present := fields["checks_failed"]
		if want == "" && present || want != "" && string(got) != `"`+want+`"` {
			t.Fatalf("story in %s: checks_failed = %s (present %v), want %q", s.Status, got, present, want)
		}
	}

	checks("")
	if ids, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, failure); err != nil || !slices.Equal(ids, []string{"S-1"}) || skipped != "" {
		t.Fatalf("note: ids %v, skipped %q, error %v", ids, skipped, err)
	}
	checks(failure)
	setStatus(t, b, "S-1", board.StatusChange{To: board.InProgress})
	checks("")
	setStatus(t, b, "S-1", board.StatusChange{To: board.InReview})
	checks("")
}

func TestAFailedRunIsNotedOnEveryMatchingStoryWithItsOwnLogIdAndNotTwice(t *testing.T) {
	b := twoOnOnePR(t, hookRepo)
	n1, n2, n3 := len(readLog(t, b, "S-1")), len(readLog(t, b, "S-2")), len(readLog(t, b, "S-3"))
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	ids, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, "CI failed")
	if err != nil || !slices.Equal(ids, []string{"S-1", "S-2"}) || skipped != "" {
		t.Fatalf("got %q, %q, %v", ids, skipped, err)
	}
	l1, l2 := readLog(t, b, "S-1"), readLog(t, b, "S-2")
	if len(l1) != n1+1 || len(l2) != n2+1 || len(readLog(t, b, "S-3")) != n3 {
		t.Fatalf("log lengths %d %d %d", len(l1), len(l2), len(readLog(t, b, "S-3")))
	}
	if a, c := l1[n1], l2[n2]; a.ID == c.ID || a.Text != "CI failed" || c.Text != "CI failed" {
		t.Fatalf("entries %+v %+v", a, c)
	}
	if len(got) != 2 || got[0].ID != "S-1" || got[1].ID != "S-2" {
		t.Fatalf("announced %v", got)
	}
	ids, skipped, err = b.NoteFailedRun("demo", "feature/x", hookRepo, "CI failed")
	if err != nil || len(ids) != 0 || skipped == "" || len(readLog(t, b, "S-1")) != n1+1 || len(readLog(t, b, "S-2")) != n2+1 || len(got) != 2 {
		t.Fatalf("redelivery: %q, %q, %v", ids, skipped, err)
	}
	// Ids stay unique later too.
	if _, err := b.AddLogEntry("demo", actor, "S-3", board.NewLogEntry{Kind: "note", Text: "later"}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, id := range []string{"S-1", "S-2", "S-3"} {
		for _, e := range readLog(t, b, id) {
			if seen[e.ID] {
				t.Fatalf("log id %s used twice", e.ID)
			}
			seen[e.ID] = true
		}
	}
}

func TestAFailedRunOfAnotherBranchRepositoryOrStatusNotesNothing(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	n := len(readLog(t, b, "S-1"))
	for name, c := range map[string][2]string{
		"another branch":     {"feature/y", hookRepo},
		"another repository": {"feature/x", "https://github.example/acme/other"},
	} {
		if ids, skipped, err := b.NoteFailedRun("demo", c[0], c[1], "failed: "+name); err != nil || len(ids) != 0 || skipped == "" {
			t.Fatalf("%s: %q, %q, %v", name, ids, skipped, err)
		}
	}
	setStatus(t, b, "S-1", board.StatusChange{To: board.InProgress})
	n++
	if ids, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, "failed"); err != nil || len(ids) != 0 || skipped == "" {
		t.Fatalf("not in review: %q, %q, %v", ids, skipped, err)
	}
	if len(readLog(t, b, "S-1")) != n {
		t.Fatal("a note was written")
	}
}

func TestAFailedRunsTextFollowsThePlainTextRule(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	_, _, err := b.NoteFailedRun("demo", "feature/x", hookRepo, "bad\x00name")
	wantKind(t, err, board.Invalid)
}

func TestARepositoryAddressMatchesWhateverItsCaseSlashOrDotGit(t *testing.T) {
	for _, stored := range []string{hookRepo + "/", hookRepo + ".git", "HTTPS://GitHub.example/Acme/Widgets", hookRepo + ".git/"} {
		for _, sent := range []string{hookRepo, hookRepo + "/", hookRepo + ".git"} {
			b := inReviewOnGitHub(t, stored)
			// The story has no pull request link to fall back on.
			setStatus(t, b, "S-1", board.StatusChange{To: board.InProgress})
			p := "https://elsewhere.example/other/pull/1"
			if _, err := b.UpdateStory("demo", actor, "S-1", board.StoryPatch{PRURL: &p}); err != nil {
				t.Fatal(err)
			}
			setStatus(t, b, "S-1", board.StatusChange{To: board.InReview})
			ids, skipped, err := b.NoteFailedRun("demo", "feature/x", sent, "CI failed")
			if err != nil || !slices.Equal(ids, []string{"S-1"}) {
				t.Fatalf("stored %q, sent %q: %q, %q, %v", stored, sent, ids, skipped, err)
			}
		}
	}
}
