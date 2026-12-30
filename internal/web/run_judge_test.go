package web

import "testing"

// The second model's decision on a build is a row that says it is judging the
// build, whichever words the engine sent: nobody asked a question. The desk's
// list of lines still quotes them as sent. The lines are invented.
func TestTheRunSaysTheBuildIsBeingJudged(t *testing.T) {
	for name, w := range map[string]struct{ doing, done string }{
		"old engine": {"Deciding a question", "Decided a question"},
		"new engine": {"Judging the build", "Judged the build"},
	} {
		t.Run(name, func(t *testing.T) {
			f := runSite(t)
			id := heldStoryIn(t, f.b, "demo", "Export a board")
			f.post(t, id,
				"checker|step|claude is running the decide job on m9",
				"checker|still_running|Still working: "+w.doing+", about 900 tokens so far")
			p := panel(t, f.page(t, "/", id, 0), id)
			says(t, "the panel", p, "Judging the build")
			neverSays(t, "the panel", p, "question")

			f.post(t, id, "checker|result|"+w.done+" in 22 s with m9")
			page := f.page(t, "/", id, 0)
			p = panel(t, page, id)
			says(t, "the panel", p, "Judged the build")
			neverSays(t, "the panel", p, "question")
			says(t, "the desk", page, "Last: judged the build for "+id)
		})
	}
}
