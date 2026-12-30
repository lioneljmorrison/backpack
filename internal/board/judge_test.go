package board

import "testing"

// Everything here is invented: the agents, the models and the lines. They have
// the shapes a program's engine sends when a second model decides whether a
// build can merge: no stage line, under the reviewer. The engine's words
// changed from "Deciding a question" to "Judging the build", and either half
// may be updated first.

var judgeWords = []struct{ name, doing, done string }{
	{"old engine", "Deciding a question", "Decided a question"},
	{"new engine", "Judging the build", "Judged the build"},
}

func TestJudgingTheBuildReadsOldAndNewWords(t *testing.T) {
	for _, w := range judgeWords {
		t.Run(w.name, func(t *testing.T) {
			read := []string{
				"reviewer|step|claude is running the decide job on m9",
				"reviewer|still_running|Still working: " + w.doing + ", about 900 tokens so far",
				"reviewer|result|" + w.done + " in 22 s with m9",
			}
			wantRows(t, WalkRun(runLines(read...), true), "reviewer: judging the build #1 m9 done")

			// With the older lines trimmed away, one line alone names the job.
			for text, c := range map[string]struct{ kind, row string }{
				w.done + " in 22 s with m9":               {"result", "m9 done"},
				w.doing + " failed after 30 s with m9: x": {"failure", "m9 failed"},
				w.doing + " stopped after 5 s with m9":    {"result", "m9 stopped"},
				"Still working: " + w.doing:               {"still_running", " open"},
			} {
				wantRows(t, WalkRun(runLines("reviewer|"+c.kind+"|"+text), false), "reviewer: judging the build #1 "+c.row)
			}
		})
	}
	if got := JobDone("judging the build"); got != "judged the build for" {
		t.Fatalf("done %q", got)
	}
}
