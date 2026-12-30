package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The desk is one place for everything waiting on the owner: every open
// question across the workspaces, answerable there with the same buttons and
// free text as the story page's, every phase holding proposed stories, each
// linking to its approve page, and every proposed story in no phase, linking
// to its board's approval section where it can be approved. One list, oldest
// first: questions by the time they were asked, phases by the time their
// oldest proposed story was created — the wait begins when the first proposal
// appears, not when the phase was created — and phase-less proposals by the
// time they were created. A deterministic tie-break (time, then workspace,
// then story id or phase number) keeps the order stable across reads.
//
// The desk holds exactly the floor's waiting count's composition, over the
// same readable workspaces: a workspace being joined into another, or one
// already joined into one, is never shown and never fails the page, as in
// the floor's counts. The page re-reads itself on story changes only (the
// company feed); a phase title or goals edit stays as rendered until the
// next read.

// deskEntry is one thing waiting on the owner, on the desk.
type deskEntry struct {
	// Kind is "question", "phase" or "story": a phase-less proposal waiting
	// on its own.
	Kind   string
	WS     string
	WSName string
	// Waited is when the wait began, as recorded: when the question was
	// asked, when the phase's oldest proposed story was created, or when
	// the phase-less proposal was created.
	Waited string
	// The story the question or the phase-less proposal sits on.
	StoryID    string
	StoryTitle string
	// Effort is the phase-less proposal's number; 0 is none.
	Effort int
	// The question, when Kind is "question".
	Question *board.Question
	// The phase and how many proposed stories wait in it, when Kind is
	// "phase".
	Phase    int
	Title    string
	Proposed int
}

// key is the desk's last tie-break: the story's id, or the phase's number.
func (e deskEntry) key() string {
	if e.Kind == "question" || e.Kind == "story" {
		return e.StoryID
	}
	return strconv.Itoa(e.Phase)
}

// waitOf is when a wait began, as a comparable time. A time that does not
// parse reads as the zero time, so the order stays deterministic whatever
// the record holds.
func waitOf(at string) time.Time {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}
	}
	return t
}

// desk renders the desk: everything waiting on the owner, oldest first.
func (s *site) desk(w http.ResponseWriter, r *http.Request) {
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var entries []deskEntry
	for _, ws := range all {
		w2, err := s.board.Where(ws.Slug)
		var be *board.Error
		if errors.As(err, &be) && (be.Kind == board.NotFound || be.Kind == board.Conflict) {
			continue // forbidden: never shown, as in the floor's counts
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, st := range w2.Questions {
			entries = append(entries, deskEntry{
				Kind: "question", WS: ws.Slug, WSName: ws.Name, Waited: st.Question.AskedAt,
				StoryID: st.ID, StoryTitle: st.Title, Question: st.Question,
			})
		}
		// A proposed story in no phase waits on its own, oldest first by
		// its creation time.
		for _, st := range w2.Proposed {
			if st.Phase > 0 {
				continue
			}
			entries = append(entries, deskEntry{
				Kind: "story", WS: ws.Slug, WSName: ws.Name, Waited: st.CreatedAt,
				StoryID: st.ID, StoryTitle: st.Title, Effort: st.Effort,
			})
		}
		// A phase waits by its oldest proposed story.
		oldest := map[int]string{}
		count := map[int]int{}
		for _, st := range w2.Proposed {
			if st.Phase <= 0 {
				continue
			}
			count[st.Phase]++
			if o, ok := oldest[st.Phase]; !ok || waitOf(st.CreatedAt).Before(waitOf(o)) {
				oldest[st.Phase] = st.CreatedAt
			}
		}
		if len(oldest) == 0 {
			continue
		}
		titles := map[int]string{}
		ps, err := s.board.Phases(ws.Slug)
		var pe *board.Error
		if errors.As(err, &pe) && (pe.Kind == board.NotFound || pe.Kind == board.Conflict) {
			continue // the phase names are unreadable; the phases stay off the desk
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, p := range ps {
			titles[p.Number] = p.Title
		}
		for n, at := range oldest {
			entries = append(entries, deskEntry{
				Kind: "phase", WS: ws.Slug, WSName: ws.Name, Waited: at,
				Phase: n, Title: titles[n], Proposed: count[n],
			})
		}
	}
	slices.SortStableFunc(entries, func(a, b deskEntry) int {
		if c := waitOf(a.Waited).Compare(waitOf(b.Waited)); c != 0 {
			return c
		}
		if c := strings.Compare(a.WS, b.WS); c != 0 {
			return c
		}
		return strings.Compare(a.key(), b.key())
	})
	// Live: the page re-reads itself on story changes only. A phase title
	// or goals edit stays as rendered until the next read.
	s.render(w, r, http.StatusOK, "desk", page{Title: "Your desk", Live: "story", Data: entries})
}

// deskAnswer answers a question from the desk, through the board's one-query
// answer operation, so two answers at once cannot both go through. The desk
// lists questions across workspaces, so each form carries its workspace,
// story and question rather than taking them from the path. A stale or
// repeated answer is refused by the board and shown on the desk, as on the
// story page.
func (s *site) deskAnswer(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/desk") {
		return
	}
	a, err := readAnswer(r, board.ViaDesk)
	if err != nil {
		s.done(w, r, "/desk", err)
		return
	}
	_, err = s.board.AnswerQuestion(r.PostFormValue("ws"), actor(r), r.PostFormValue("story"), a)
	s.done(w, r, "/desk", err)
}
