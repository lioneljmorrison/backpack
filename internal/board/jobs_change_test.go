package board_test

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The jobs stream looks again only when the board announces a change, so
// every action that alters the list must announce one for its workspace.
func TestEveryActionThatChangesTheJobListAnnouncesAChange(t *testing.T) {
	closed := true
	cases := []struct {
		name  string
		setup func(t *testing.T, b *board.Board)
		act   func(t *testing.T, b *board.Board)
		after []string // build jobs once act has run
	}{
		{"approving a marked proposal",
			func(t *testing.T, b *board.Board) { mark(t, b, propose(t, b, board.NewStory{Title: "P"}).ID) },
			func(t *testing.T, b *board.Board) { setStatus(t, b, "S-1", board.StatusChange{To: board.Backlog}) },
			[]string{"S-1"}},
		{"marking a story",
			func(t *testing.T, b *board.Board) { addStory(t, b, board.NewStory{Title: "A"}) },
			func(t *testing.T, b *board.Board) { mark(t, b, "S-1") },
			[]string{"S-1"}},
		{"merging a dependency",
			func(t *testing.T, b *board.Board) {
				addStory(t, b, board.NewStory{Title: "A"})
				addStory(t, b, board.NewStory{Title: "B"})
				depend(t, b, "S-2", "S-1")
				mark(t, b, "S-2")
				walk(t, b, "S-1", board.InProgress, board.InReview)
			},
			func(t *testing.T, b *board.Board) { setStatus(t, b, "S-1", board.StatusChange{To: board.Merged}) },
			[]string{"S-2"}},
		{"cutting a release",
			func(t *testing.T, b *board.Board) {
				addStory(t, b, board.NewStory{Title: "A"})
				mark(t, b, addStory(t, b, board.NewStory{Title: "B"}).ID)
				depend(t, b, "S-2", "S-1")
				walk(t, b, "S-1", board.InProgress, board.InReview, board.Merged)
			},
			func(t *testing.T, b *board.Board) {
				if _, err := b.CutRelease("demo", actor, v1); err != nil {
					t.Fatal(err)
				}
			},
			[]string{"S-2"}},
		{"removing a dependency",
			func(t *testing.T, b *board.Board) {
				addStory(t, b, board.NewStory{Title: "A"})
				mark(t, b, addStory(t, b, board.NewStory{Title: "B"}).ID)
				depend(t, b, "S-2", "S-1")
			},
			func(t *testing.T, b *board.Board) {
				if err := b.RemoveDependency("demo", actor, "S-2", "S-1"); err != nil {
					t.Fatal(err)
				}
			},
			[]string{"S-2"}},
		{"resuming from hold",
			func(t *testing.T, b *board.Board) {
				mark(t, b, addStory(t, b, board.NewStory{Title: "A"}).ID)
				setStatus(t, b, "S-1", board.StatusChange{To: board.OnHold, Reason: "wait"})
			},
			func(t *testing.T, b *board.Board) { setStatus(t, b, "S-1", board.StatusChange{To: board.Backlog}) },
			[]string{"S-1"}},
		{"answering a question on a marked story",
			func(t *testing.T, b *board.Board) {
				mark(t, b, addStory(t, b, board.NewStory{Title: "A"}).ID)
				if _, err := b.AskQuestion("demo", "tester", "S-1", board.NewQuestion{Text: "Which?", Options: []string{"One", "Two"}}); err != nil {
					t.Fatal(err)
				}
			},
			func(t *testing.T, b *board.Board) {
				one := 0
				if _, err := b.AnswerQuestion("demo", "tester", "S-1", board.Answer{Option: &one, Via: board.ViaPage}); err != nil {
					t.Fatal(err)
				}
			},
			[]string{"S-1"}},
		{"the holder sending a story back",
			func(t *testing.T, b *board.Board) {
				mark(t, b, addStory(t, b, board.NewStory{Title: "A"}).ID)
				if _, err := take(b, "prog", "S-1"); err != nil {
					t.Fatal(err)
				}
			},
			func(t *testing.T, b *board.Board) {
				if _, err := b.SetStatus("demo", "prog", "S-1", board.StatusChange{To: board.Backlog}); err != nil {
					t.Fatal(err)
				}
			},
			[]string{"S-1"}},
		{"closing the current phase, which reorders the list",
			func(t *testing.T, b *board.Board) {
				addPhase(t, b, "One")
				addPhase(t, b, "Two")
				mark(t, b, addStory(t, b, board.NewStory{Title: "one", Phase: 1}).ID)
				mark(t, b, addStory(t, b, board.NewStory{Title: "two", Phase: 2}).ID)
			},
			func(t *testing.T, b *board.Board) {
				if _, err := b.UpdatePhase("demo", actor, 1, board.PhasePatch{Closed: &closed}); err != nil {
					t.Fatal(err)
				}
			},
			[]string{"S-2", "S-1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newWorkspace(t)
			c.setup(t, b)
			var got []board.Change
			b.OnChange(func(ch board.Change) { got = append(got, ch) })
			c.act(t, b)
			if len(got) == 0 {
				t.Fatal("nothing was announced")
			}
			for _, ch := range got {
				if ch.Workspace != "demo" {
					t.Fatalf("announced for %q", ch.Workspace)
				}
			}
			list, err := b.Jobs("demo", "prog")
			if err != nil || len(list.Build) != len(c.after) {
				t.Fatalf("jobs %+v, %v; want %v", list, err, c.after)
			}
			for i, j := range list.Build {
				if j.Story != c.after[i] {
					t.Fatalf("jobs %+v; want %v", list, c.after)
				}
			}
		})
	}
}
