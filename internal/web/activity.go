package web

import (
	"net/http"
)

// activity shows the company feed's list of notable events: the latest
// across the workspaces, newest first, one row per event, as the tracker
// words them, with the workspace by name for the link — the slug when the
// name is not known. The list is the in-memory one the tracker keeps, as
// the page's script reads the same list live from the company feed.
func (s *site) activity(w http.ResponseWriter, r *http.Request) {
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	names := make(map[string]string, len(all))
	for _, ws := range all {
		names[ws.Slug] = ws.Name
	}
	listed := s.notables.List()
	feed := make([]feedRow, 0, len(listed))
	for _, nt := range listed {
		name := names[nt.Workspace]
		if name == "" {
			name = nt.Workspace
		}
		feed = append(feed, feedRow{Notable: nt, WorkspaceName: name})
	}
	s.render(w, r, http.StatusOK, "activity", page{
		Title:       "Activity",
		NavActivity: true,
		Data:        activityData{Feed: feed},
	})
}

// activityData is what the activity template is given.
type activityData struct {
	// Feed is the latest notable events across the workspaces, newest
	// first, as the tracker words them.
	Feed []feedRow
}
