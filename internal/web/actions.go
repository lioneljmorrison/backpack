package web

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
)

// flashName holds the message an action leaves for the page it sends the
// browser back to. Only Backpack can set it, so a link can't put words on a
// page.
const flashName = "backpack_flash"

func (s *site) routeActions(mux *http.ServeMux) {
	mux.HandleFunc("POST /programs/try-again", s.tryAgain)
	mux.HandleFunc("POST /models/switch", s.switchModel)
	mux.HandleFunc("POST /models/job", s.switchModelJob)
	mux.HandleFunc("POST /models/refresh", s.refreshModels)
	mux.HandleFunc("POST /programs/try-source", s.trySource)
	mux.HandleFunc("POST /programs/pause-source", s.pauseSource)
	mux.HandleFunc("POST /programs/remove-source", s.removeSource)
	mux.HandleFunc("POST /programs/limit-source", s.limitSource)
	mux.HandleFunc("POST /programs/start-source", s.startSource)
	mux.HandleFunc("POST /programs/add-source", s.addSource)
	mux.HandleFunc("POST /programs/cancel-add", s.cancelAdd)
	mux.HandleFunc("POST /w/{ws}/approve", s.approve)
	mux.HandleFunc("GET /w/{ws}/stories/new", s.newStoryPage)
	mux.HandleFunc("POST /w/{ws}/stories", s.addStory)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/move", s.moveStory)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/status", s.setStatus)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/instruction", s.instruct)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/answer", s.answerQuestion)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/activity", s.setActivity)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/kind", s.setKind)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/effort", s.setEffort)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/auto-build", s.setAutoBuild)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/phase", s.setPhase)
	mux.HandleFunc("POST /w/{ws}/stories/{id}/log", s.addLog)
	mux.HandleFunc("POST /w/{ws}/phases", s.addPhase)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/edit", s.editPhase)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/closed", s.setPhaseClosed)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/approve", s.approvePhase)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/withdraw", s.withdrawPhase)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/goals", s.addGoal)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/goals/{id}/text", s.editGoal)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/goals/{id}/met", s.setGoalMet)
	mux.HandleFunc("POST /w/{ws}/phases/{n}/stories", s.addPhaseStories)
	mux.HandleFunc("POST /desk/answer", s.deskAnswer)
	mux.HandleFunc("POST /chat", s.chatPost)
	mux.HandleFunc("POST /w/{ws}/ideas", s.addIdea)
	mux.HandleFunc("POST /w/{ws}/ideas/{id}/refine", s.refineIdea)
	mux.HandleFunc("POST /w/{ws}/ideas/{id}/drop", s.dropIdea)
}

// chatPost stores a question from the floor's panel in the company-wide
// conversation. It is a company-wide page action, like the desk's answer
// action: the message is stored under the poster's actor, and a refusal —
// empty, oversized or not plain text — is shown on the floor with the
// board's reason.
func (s *site) chatPost(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/") {
		return
	}
	_, err := s.board.ChatPost(actor(r), r.PostFormValue("text"))
	s.done(w, r, "/", err)
}

func actor(r *http.Request) string {
	a, _ := auth.ActorFrom(r.Context())
	return a
}

// done sends the browser back, with the board's reason when it refused.
func (s *site) done(w http.ResponseWriter, r *http.Request, back string, err error) {
	if err != nil {
		msg := "The board is unavailable. Try again shortly."
		if e := (*board.Error)(nil); errors.As(err, &e) {
			msg = e.Msg
		} else {
			log.Printf("web: %s %s: %v", r.Method, r.URL.Path, err)
		}
		http.SetCookie(w, s.flash(r, url.QueryEscape(msg), 60))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *site) flash(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: flashName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: !loopback(r.Host), SameSite: http.SameSiteStrictMode}
}

// takeFlash returns the message an action left, and clears it.
func (s *site) takeFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(flashName)
	if err != nil {
		return ""
	}
	http.SetCookie(w, s.flash(r, "", -1))
	msg, _ := url.QueryUnescape(c.Value)
	return msg
}

// formRead parses the form body. A body that cannot be read is refused whole,
// so nothing is acted on from the part that could.
func (s *site) formRead(w http.ResponseWriter, r *http.Request, back string) bool {
	if err := r.ParseForm(); err != nil {
		s.done(w, r, back, &board.Error{Kind: board.Invalid, Msg: "The form could not be read."})
		return false
	}
	return true
}

func boardURL(r *http.Request) string { return "/w/" + url.PathEscape(r.PathValue("ws")) }

func storyURL(r *http.Request, id string) string {
	return boardURL(r) + "/stories/" + url.PathEscape(id)
}

// approve approves or declines every chosen proposed story. Each is answered
// on its own, so one refusal doesn't stop the rest.
func (s *site) approve(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, boardURL(r)) {
		return
	}
	ws, ids := r.PathValue("ws"), r.PostForm["id"]
	c := board.StatusChange{To: board.Backlog}
	if r.PostFormValue("decision") == "decline" {
		c = board.StatusChange{To: board.Closed, Reason: strings.TrimSpace(r.PostFormValue("reason"))}
	}
	if len(ids) == 0 {
		s.done(w, r, boardURL(r), &board.Error{Kind: board.Invalid, Msg: "Choose at least one story."})
		return
	}
	var refused []string
	for _, id := range ids {
		if _, err := s.board.SetStatus(ws, actor(r), id, c); err != nil {
			if e := (*board.Error)(nil); !errors.As(err, &e) {
				s.done(w, r, boardURL(r), err)
				return
			}
			refused = append(refused, id+": "+err.Error())
		}
	}
	var err error
	if len(refused) > 0 {
		err = &board.Error{Kind: board.Conflict, Msg: strings.Join(refused, "; ")}
	}
	s.done(w, r, boardURL(r), err)
}

func (s *site) moveStory(w http.ResponseWriter, r *http.Request) {
	to := board.Position{Before: r.PostFormValue("before"), After: r.PostFormValue("after")}
	_, err := s.board.MoveStory(r.PathValue("ws"), actor(r), r.PathValue("id"), to)
	s.done(w, r, boardURL(r), err)
}

// readAnswer builds the answer a form carries: the question's id, and an
// option (counted from 0) or free text. The story page's and the desk's
// answer routes share it, so they cannot drift.
func readAnswer(r *http.Request, via string) (board.Answer, error) {
	a := board.Answer{Question: r.PostFormValue("question"), Text: r.PostFormValue("text"), Via: via}
	if o := r.PostFormValue("option"); o != "" {
		n, err := strconv.Atoi(o)
		if err != nil {
			return a, &board.Error{Kind: board.Invalid, Msg: "Choose one of the options."}
		}
		a.Option = &n
	}
	return a, nil
}

// answerQuestion answers a story's open question with a button (an option's
// number) or the text box. The question's id comes back with the form, so a
// page left open while the question moved on is refused, not applied.
func (s *site) answerQuestion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := readAnswer(r, board.ViaPage)
	if err != nil {
		s.done(w, r, storyURL(r, id), err)
		return
	}
	_, err = s.board.AnswerQuestion(r.PathValue("ws"), actor(r), id, a)
	s.done(w, r, storyURL(r, id), err)
}

func (s *site) setStatus(w http.ResponseWriter, r *http.Request) {
	c := board.StatusChange{
		To:         r.PostFormValue("to"),
		Branch:     strings.TrimSpace(r.PostFormValue("branch")),
		PRURL:      strings.TrimSpace(r.PostFormValue("pr_url")),
		Commit:     strings.TrimSpace(r.PostFormValue("commit")),
		Into:       strings.TrimSpace(r.PostFormValue("into")),
		Reason:     strings.TrimSpace(r.PostFormValue("reason")),
		Workaround: strings.TrimSpace(r.PostFormValue("workaround")),
	}
	// A move from a story's page names a merge as "merged:branch".
	if m := board.ParseMove(c.To); m.Into != "" {
		c.To, c.Into = m.To, m.Into
	}
	ws, id := r.PathValue("ws"), r.PathValue("id")
	// A drop on a column names the column's repository. A story only ever
	// moves within its own, so a drop on another's is refused, even when the
	// branch has a name both repositories use.
	if repo := strings.TrimSpace(r.PostFormValue("repo")); repo != "" {
		st, err := s.board.Story(ws, id)
		if err == nil && st.Repo != repo {
			err = &board.Error{Kind: board.Conflict, Msg: id + " is in " + st.Repo + ", not " + repo}
		}
		if err != nil {
			s.done(w, r, statusBack(r, id), err)
			return
		}
	}
	// A drop on the board comes back to the board.
	back := statusBack(r, id)
	// A story dropped into the backlog lands where it was dropped: placed
	// first, then its status changes. A drop the status flow would refuse is
	// left alone, so it never moves a story it won't then change.
	at := board.Position{Before: r.PostFormValue("before"), After: r.PostFormValue("after")}
	if c.To == board.Backlog && (at.Before != "" || at.After != "") {
		st, err := s.board.Story(ws, id)
		if err == nil && slices.ContainsFunc(board.Moves(st, nil), func(m board.Move) bool { return m.To == board.Backlog }) {
			_, err = s.board.MoveStory(ws, actor(r), id, at)
		}
		if err != nil {
			s.done(w, r, back, err)
			return
		}
	}
	_, err := s.board.SetStatus(ws, actor(r), id, c)
	s.done(w, r, back, err)
}

// statusBack is where a status change returns: the board for a drop on it,
// the story's page otherwise. Only this one fixed value is understood: back
// is never an address.
func statusBack(r *http.Request, id string) string {
	if r.PostFormValue("back") == "board" {
		return boardURL(r)
	}
	return storyURL(r, id)
}

func (s *site) setActivity(w http.ResponseWriter, r *http.Request) {
	activity := r.PostFormValue("activity")
	patch := board.StoryPatch{Activity: &activity}
	// The form keeps what the story was waiting on; it counts only while
	// the story is still waiting.
	if waiting := strings.TrimSpace(r.PostFormValue("waiting_on")); waiting != "" && activity == "waiting" {
		patch.WaitingOn = &waiting
	}
	_, err := s.board.UpdateStory(r.PathValue("ws"), actor(r), r.PathValue("id"), patch)
	s.done(w, r, storyURL(r, r.PathValue("id")), err)
}

// setKind marks a story as a bug, or clears the mark. The form is one
// checkbox, so an unticked box sends nothing and means "clear".
func (s *site) setKind(w http.ResponseWriter, r *http.Request) {
	kind := r.PostFormValue("kind")
	_, err := s.board.UpdateStory(r.PathValue("ws"), actor(r), r.PathValue("id"), board.StoryPatch{Kind: &kind})
	s.done(w, r, storyURL(r, r.PathValue("id")), err)
}

// effortField reads a form's effort choice; an empty one is none. Which
// numbers are on the scale is the board's to say.
func effortField(r *http.Request) (int, error) {
	v := r.PostFormValue("effort")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, &board.Error{Kind: board.Invalid, Msg: "Choose an effort from the list."}
	}
	return n, nil
}

// setEffort sets a story's effort, or clears it. A body that cannot be read is
// refused, since it would otherwise read as "none".
func (s *site) setEffort(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.formRead(w, r, storyURL(r, id)) {
		return
	}
	n, err := effortField(r)
	if err == nil {
		_, err = s.board.UpdateStory(r.PathValue("ws"), actor(r), id, board.StoryPatch{Effort: &n})
	}
	s.done(w, r, storyURL(r, id), err)
}

// setAutoBuild marks a story for automatic building, or clears the mark. The
// form is one checkbox, so an unticked box sends nothing and means "clear".
func (s *site) setAutoBuild(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("auto_build") == "true"
	_, err := s.board.UpdateStory(r.PathValue("ws"), actor(r), r.PathValue("id"), board.StoryPatch{AutoBuild: &on})
	s.done(w, r, storyURL(r, r.PathValue("id")), err)
}

// setPhase moves a story into a phase, or out of any (an empty choice).
func (s *site) setPhase(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	phase := 0
	if v := r.PostFormValue("phase"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			s.done(w, r, storyURL(r, id), &board.Error{Kind: board.Invalid, Msg: "phase is a phase number"})
			return
		}
		phase = n
	}
	_, err := s.board.UpdateStory(r.PathValue("ws"), actor(r), id, board.StoryPatch{Phase: &phase})
	s.done(w, r, storyURL(r, id), err)
}

// instruct posts an instruction on a story the floor's desk panel or a run
// shows: a nudge, a pause or resume, or a reassign, as the signed-in person. A
// resume changes nothing on a story not paused. The refusal, if any, rides in
// the flash back to the floor, or to the story's page when pressed there.
func (s *site) instruct(w http.ResponseWriter, r *http.Request) {
	n := board.NewInstruction{
		Kind:  r.PostFormValue("kind"),
		Text:  strings.TrimSpace(r.PostFormValue("text")),
		Agent: strings.TrimSpace(r.PostFormValue("agent")),

		OnlyIfPaused: true,
	}
	_, err := s.board.Instruct(r.PathValue("ws"), actor(r), r.PathValue("id"), n)
	back := "/"
	if r.PostFormValue("from") == "story" {
		back = storyURL(r, r.PathValue("id"))
	}
	s.done(w, r, back, err)
}

func (s *site) addLog(w http.ResponseWriter, r *http.Request) {
	e := board.NewLogEntry{
		Kind:     r.PostFormValue("kind"),
		Text:     strings.TrimSpace(r.PostFormValue("text")),
		Reason:   strings.TrimSpace(r.PostFormValue("reason")),
		Commit:   strings.TrimSpace(r.PostFormValue("commit")),
		PRURL:    strings.TrimSpace(r.PostFormValue("pr_url")),
		Corrects: strings.TrimSpace(r.PostFormValue("corrects")),
	}
	_, err := s.board.AddLogEntry(r.PathValue("ws"), actor(r), r.PathValue("id"), e)
	s.done(w, r, storyURL(r, r.PathValue("id")), err)
}

type newStoryData struct {
	// Repos are offered as a choice when the workspace has several.
	Repos   []board.Repo
	Phases  []board.Phase
	Stories []board.Story
}

func (s *site) newStoryPage(w http.ResponseWriter, r *http.Request) {
	ws, err := s.workspace(r.PathValue("ws"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var d newStoryData
	if d.Phases, err = s.board.Phases(ws.Slug); err == nil {
		d.Stories, err = s.board.Stories(ws.Slug)
	}
	if err == nil {
		if d.Repos, err = s.board.Repos(ws.Slug); len(d.Repos) < 2 {
			d.Repos = nil
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "newstory", page{Title: "New story · " + ws.Name, WS: ws, Nav: "board", Data: d})
}

// addStory puts a person's story straight into the backlog: it needs no
// approval.
func (s *site) addStory(w http.ResponseWriter, r *http.Request) {
	n := board.NewStory{
		Title:       strings.TrimSpace(r.PostFormValue("title")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		Goal:        strings.TrimSpace(r.PostFormValue("goal")),
		Plan:        strings.TrimSpace(r.PostFormValue("plan")),
		Kind:        r.PostFormValue("kind"),
		Repo:        r.PostFormValue("repo"),
		Position:    board.Position{After: r.PostFormValue("after")},
	}
	var err error
	if n.Effort, err = effortField(r); err != nil {
		s.done(w, r, boardURL(r)+"/stories/new", err)
		return
	}
	if p := r.PostFormValue("phase"); p != "" {
		if n.Phase, err = strconv.Atoi(p); err != nil {
			s.done(w, r, boardURL(r)+"/stories/new", &board.Error{Kind: board.Invalid, Msg: "Choose a phase from the list."})
			return
		}
	}
	st, err := s.board.AddStory(r.PathValue("ws"), actor(r), n)
	if err != nil {
		s.done(w, r, boardURL(r)+"/stories/new", err)
		return
	}
	s.done(w, r, storyURL(r, st.ID), nil)
}

func ideasURL(r *http.Request) string { return boardURL(r) + "/ideas" }

func (s *site) addIdea(w http.ResponseWriter, r *http.Request) {
	i := board.NewIdea{Title: strings.TrimSpace(r.PostFormValue("title")), Context: strings.TrimSpace(r.PostFormValue("context"))}
	_, err := s.board.AddIdea(r.PathValue("ws"), actor(r), i)
	s.done(w, r, ideasURL(r), err)
}

// refineIdea links an idea to the stories it became, or to a phase.
func (s *site) refineIdea(w http.ResponseWriter, r *http.Request) {
	var to board.Refinement
	for _, id := range strings.FieldsFunc(r.PostFormValue("stories"), func(c rune) bool { return c == ',' || c == ' ' }) {
		to.Stories = append(to.Stories, strings.ToUpper(id))
	}
	if p := strings.TrimSpace(r.PostFormValue("phase")); p != "" {
		var err error
		if to.Phase, err = strconv.Atoi(p); err != nil {
			s.done(w, r, ideasURL(r), &board.Error{Kind: board.Invalid, Msg: "A phase is given by its number."})
			return
		}
	}
	_, err := s.board.RefineIdea(r.PathValue("ws"), actor(r), r.PathValue("id"), to)
	s.done(w, r, ideasURL(r), err)
}

func (s *site) dropIdea(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.DropIdea(r.PathValue("ws"), actor(r), r.PathValue("id"), strings.TrimSpace(r.PostFormValue("reason")))
	s.done(w, r, ideasURL(r), err)
}

func (s *site) addPhase(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.AddPhase(r.PathValue("ws"), actor(r), strings.TrimSpace(r.PostFormValue("title")), strings.TrimSpace(r.PostFormValue("description")))
	s.done(w, r, boardURL(r)+"/phases", err)
}

// phaseURL is the page of the phase in the request's path. A path that is not
// a number gets the board's refusal when the action runs.
func phaseURL(r *http.Request) string {
	return boardURL(r) + "/phases/" + url.PathEscape(r.PathValue("n"))
}

// phaseNumber reads the phase in the request's path; 0 is no phase, which the
// board refuses.
func phaseNumber(r *http.Request) int {
	n, _ := strconv.Atoi(r.PathValue("n"))
	return n
}

func (s *site) editPhase(w http.ResponseWriter, r *http.Request) {
	title, description := strings.TrimSpace(r.PostFormValue("title")), strings.TrimSpace(r.PostFormValue("description"))
	_, err := s.board.UpdatePhase(r.PathValue("ws"), actor(r), phaseNumber(r), board.PhasePatch{Title: &title, Description: &description})
	s.done(w, r, phaseURL(r), err)
}

func (s *site) setPhaseClosed(w http.ResponseWriter, r *http.Request) {
	closed := r.PostFormValue("closed") == "true"
	_, err := s.board.UpdatePhase(r.PathValue("ws"), actor(r), phaseNumber(r), board.PhasePatch{Closed: &closed})
	s.done(w, r, phaseURL(r), err)
}

// approvePhase approves the phase for exactly the stories the page showed,
// which it sends back as they were; the board refuses the whole request if
// any has changed since.
func (s *site) approvePhase(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, phaseURL(r)) {
		return
	}
	var limit *int
	if v := strings.TrimSpace(r.PostForm.Get("follow_up_limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			s.done(w, r, phaseURL(r), &board.Error{Kind: board.Invalid, Msg: "follow_up_limit is a whole number"})
			return
		}
		limit = &n
	}
	_, err := s.board.ApprovePhase(r.PathValue("ws"), actor(r), phaseNumber(r), r.PostForm["id"], limit)
	s.done(w, r, phaseURL(r), err)
}

func (s *site) withdrawPhase(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.WithdrawPhase(r.PathValue("ws"), actor(r), phaseNumber(r))
	s.done(w, r, phaseURL(r), err)
}

func (s *site) addGoal(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.AddGoal(r.PathValue("ws"), actor(r), phaseNumber(r), strings.TrimSpace(r.PostFormValue("text")))
	s.done(w, r, phaseURL(r), err)
}

func (s *site) editGoal(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.UpdateGoal(r.PathValue("ws"), actor(r), r.PathValue("id"), strings.TrimSpace(r.PostFormValue("text")))
	s.done(w, r, phaseURL(r), err)
}

func (s *site) setGoalMet(w http.ResponseWriter, r *http.Request) {
	_, err := s.board.SetGoalMet(r.PathValue("ws"), actor(r), r.PathValue("id"), r.PostFormValue("met") == "true")
	s.done(w, r, phaseURL(r), err)
}

// addPhaseStories moves every chosen story into the phase. Each is answered
// on its own, so one refusal doesn't stop the rest.
func (s *site) addPhaseStories(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, phaseURL(r)) {
		return
	}
	ws, ids, phase := r.PathValue("ws"), r.PostForm["id"], phaseNumber(r)
	if len(ids) == 0 {
		s.done(w, r, phaseURL(r), &board.Error{Kind: board.Invalid, Msg: "Choose at least one story."})
		return
	}
	var refused []string
	for _, id := range ids {
		if _, err := s.board.UpdateStory(ws, actor(r), id, board.StoryPatch{Phase: &phase}); err != nil {
			if e := (*board.Error)(nil); !errors.As(err, &e) {
				s.done(w, r, phaseURL(r), err)
				return
			}
			refused = append(refused, id+": "+err.Error())
		}
	}
	var err error
	if len(refused) > 0 {
		err = &board.Error{Kind: board.Conflict, Msg: strings.Join(refused, "; ")}
	}
	s.done(w, r, phaseURL(r), err)
}
