package web

import (
	"errors"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// projectCard is one workspace's card on the projects page: how it stands
// when the page loads. The page's script updates a card's numbers from the
// company feed; the cards themselves are fixed when the page renders.
type projectCard struct {
	Slug string
	Name string
	// Phase is the current phase — the first that is neither complete nor
	// closed — or nil when there is none.
	Phase *board.Phase
	// The stories by column, as the bar's four counts. Merged counts the
	// stories that reached a merge and those released from it: released work
	// is merged work that shipped.
	Backlog, InProgress, InReview, Merged int
	// Questions is how many stories wait on a question only a person can
	// answer.
	Questions int
	// OnHold are the stories on hold that wait on no question, each with the
	// reason it is held.
	OnHold []board.Story
}

// workspaces renders the projects page: a card for every workspace the token
// may use, with how it stands. A workspace whose reads refuse — one being
// joined into another, or one already joined into one, as on the floor — is
// left out, and never fails the page.
func (s *site) workspaces(w http.ResponseWriter, r *http.Request) {
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards := make([]projectCard, 0, len(all))
	for _, ws := range all {
		ss, err := s.board.Stories(ws.Slug)
		var be *board.Error
		if errors.As(err, &be) && (be.Kind == board.NotFound || be.Kind == board.Conflict) {
			continue // forbidden: never shown
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		ps, err := s.board.Phases(ws.Slug)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		c := projectCard{Slug: ws.Slug, Name: ws.Name}
		for i := range ps {
			if !ps[i].Complete && !ps[i].Closed {
				c.Phase = &ps[i]
				break
			}
		}
		for _, st := range ss {
			switch st.Status {
			case board.Backlog:
				c.Backlog++
			case board.InProgress:
				c.InProgress++
			case board.InReview:
				c.InReview++
			case board.Merged, board.Released:
				c.Merged++
			case board.OnHold:
				// As "where are we" reads it: a story on hold for an open
				// question waits for a person, and is not held.
				if st.Question != nil && st.Question.State == board.QuestionOpen {
					c.Questions++
					break
				}
				c.OnHold = append(c.OnHold, st)
			}
		}
		cards = append(cards, c)
	}
	s.render(w, r, http.StatusOK, "workspaces", page{Title: "Projects", Data: cards})
}
