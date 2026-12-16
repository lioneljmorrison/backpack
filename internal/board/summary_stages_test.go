package board_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-138: the overrun alarm's history — the stage times of the workspace's
// recent completed stories' work summaries ---

// postStage keeps one batch holding a single stage line for the story.
func postStage(t *testing.T, b *board.Board, id, stage string, try int) {
	t.Helper()
	body := fmt.Sprintf(`{"agent_id":"a1","kind":"stage","text":"Working the stage","stage":%q,"try":%d}`, stage, try)
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

// completedStory marks a story, takes it, keeps one stage line for it and
// merges it, so its work is summarised in its log when it completes.
func completedStory(t *testing.T, b *board.Board, title, stage string) board.Story {
	t.Helper()
	s := marked(t, b, title)
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	postStage(t, b, s.ID, stage, 1)
	mergeStory(t, b, s.ID)
	return s
}

func TestCompletedStageTimesAnswersTheRecentSummaries(t *testing.T) {
	b, _, _ := streamBoard(t)
	// The build stage runs across two batches, a second apart, so its summary
	// names a real duration.
	s1 := marked(t, b, "Build")
	if _, err := take(b, "prog", s1.ID); err != nil {
		t.Fatal(err)
	}
	postStage(t, b, s1.ID, "build", 1)
	time.Sleep(1100 * time.Millisecond)
	postStage(t, b, s1.ID, "build", 2)
	mergeStory(t, b, s1.ID)
	// A tests story, completed after it — a second later, so the two summaries
	// do not tie on the second: its summary is the newer one.
	time.Sleep(1100 * time.Millisecond)
	completedStory(t, b, "Tests", "tests")
	// A story with no stage lines: its summary says "stages: none" and is skipped.
	s3 := marked(t, b, "No stages")
	if _, err := take(b, "prog", s3.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", s3.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, s3.ID)

	got, err := b.CompletedStageTimes("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("the history holds %d summaries, want 2: %v", len(got), got)
	}
	if _, ok := got[0]["tests"]; !ok {
		t.Fatalf("the newest summary is %+v, want the tests story's", got[0])
	}
	build, ok := got[1]["build"]
	if !ok {
		t.Fatalf("the older summary is %+v, want the build story's", got[1])
	}
	if build < time.Second {
		t.Fatalf("the build stage's time is %v, want the span of its two batches", build)
	}
}

func TestCompletedStageTimesKeepsTheLastTwenty(t *testing.T) {
	b, _, _ := streamBoard(t)
	for i := range 21 {
		completedStory(t, b, fmt.Sprintf("Done %d", i), "build")
	}
	got, err := b.CompletedStageTimes("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 20 {
		t.Fatalf("the history holds %d summaries, want the last 20", len(got))
	}
}

func TestCompletedStageTimesRefusesAnUnknownWorkspace(t *testing.T) {
	b, _, _ := streamBoard(t)
	if _, err := b.CompletedStageTimes("nope"); err == nil {
		t.Fatal("an unknown workspace was answered")
	}
}
