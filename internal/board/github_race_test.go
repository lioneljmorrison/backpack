package board

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// Fixtures are invented.
func TestAMergeForAPullRequestTheStoryNoLongerCarriesIsRefused(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace("tester", Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddStory("demo", "tester", NewStory{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []StatusChange{{To: InProgress, Branch: "feature/x"}, {To: InReview, PRURL: "https://github.example/acme/widgets/pull/1"}} {
		if _, err := b.SetStatus("demo", "tester", "S-1", c); err != nil {
			t.Fatal(err)
		}
	}
	// The lookup saw pull request 1; then the story was pointed at pull request 2.
	newer := "https://github.example/acme/widgets/pull/2"
	if _, err := b.UpdateStory("demo", "tester", "S-1", StoryPatch{PRURL: &newer}); err != nil {
		t.Fatal(err)
	}
	_, err = b.SetStatus("demo", BackpackActor, "S-1", StatusChange{To: Merged, Into: "main", expectPR: "https://github.example/acme/widgets/pull/1"})
	var be *Error
	if !asError(err, &be) || be.Kind != Conflict {
		t.Fatalf("err %v, want a conflict", err)
	}
	if s, _ := b.Story("demo", "S-1"); s.Status != InReview {
		t.Fatalf("status %s", s.Status)
	}
	// With the link it still carries, the same write goes through.
	if _, err := b.SetStatus("demo", BackpackActor, "S-1", StatusChange{To: Merged, Into: "main", expectPR: newer}); err != nil {
		t.Fatal(err)
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	*target = e
	return ok
}
