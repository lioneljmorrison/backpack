package board_test

import (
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
	setStatus(t, b, "S-1", board.StatusChange{To: board.InProgress, Branch: "feature/x"})
	setStatus(t, b, "S-1", board.StatusChange{To: board.InReview, PRURL: hookPR})
	return b
}

func TestAMergedPullRequestMergesItsInReviewStoryAsBackpack(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	id, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || id != "S-1" || skipped != "" {
		t.Fatalf("got %q, %q, %v", id, skipped, err)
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

func TestAMergeThatCannotBeRecordedChangesNothingAndSaysWhy(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })
	before := len(readLog(t, b, "S-1"))

	id, skipped, err := b.MergePullRequest("demo", hookRepo+"/pull/99", "abc123", "main")
	if err != nil || id != "" || !strings.Contains(skipped, "no story") {
		t.Fatalf("unknown pull request: %q, %q, %v", id, skipped, err)
	}
	_, _, err = b.MergePullRequest("demo", hookPR, "abc123", "no-such-branch")
	wantKind(t, err, board.Conflict) // the board does not know that branch
	_, _, err = b.MergePullRequest("demo", hookPR, "abc123", "ma\x00in")
	wantKind(t, err, board.Invalid)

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
	id, skipped, err := b.MergePullRequest("demo", hookPR, "abc123", "main")
	if err != nil || id != "" || !strings.Contains(skipped, "merged") {
		t.Fatalf("repeat: %q, %q, %v", id, skipped, err)
	}
	if len(readLog(t, b, "S-1")) != n {
		t.Fatal("the repeat wrote a log entry")
	}

	// A story that is not in review yet is left alone too.
	c := inReviewOnGitHub(t, hookRepo)
	setStatus(t, c, "S-1", board.StatusChange{To: board.InProgress})
	if id, skipped, err := c.MergePullRequest("demo", hookPR, "abc123", "main"); err != nil || id != "" || !strings.Contains(skipped, "in progress") {
		t.Fatalf("not in review: %q, %q, %v", id, skipped, err)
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

			id, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, text)
			if err != nil || id != "S-1" || skipped != "" {
				t.Fatalf("got %q, %q, %v", id, skipped, err)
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

			id, skipped, err = b.NoteFailedRun("demo", "feature/x", hookRepo, text)
			if err != nil || id != "" || skipped == "" || len(readLog(t, b, "S-1")) != len(l) || len(got) != 1 {
				t.Fatalf("redelivery: %q, %q, %v, log %d", id, skipped, err, len(readLog(t, b, "S-1")))
			}
		})
	}
}

func TestAFailedRunOfAnotherBranchRepositoryOrStatusNotesNothing(t *testing.T) {
	b := inReviewOnGitHub(t, hookRepo)
	n := len(readLog(t, b, "S-1"))
	for name, c := range map[string][2]string{
		"another branch":     {"feature/y", hookRepo},
		"another repository": {"feature/x", "https://github.example/acme/other"},
	} {
		if id, skipped, err := b.NoteFailedRun("demo", c[0], c[1], "failed: "+name); err != nil || id != "" || skipped == "" {
			t.Fatalf("%s: %q, %q, %v", name, id, skipped, err)
		}
	}
	setStatus(t, b, "S-1", board.StatusChange{To: board.InProgress})
	n++
	if id, skipped, err := b.NoteFailedRun("demo", "feature/x", hookRepo, "failed"); err != nil || id != "" || skipped == "" {
		t.Fatalf("not in review: %q, %q, %v", id, skipped, err)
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
