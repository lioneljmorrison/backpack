package web

import (
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// pausedProgram is a program that says it cannot work, as the floor shows it
// and the company feed carries it: the pause, and whether the program is
// connected to hear a person's Try again.
type pausedProgram struct {
	board.ProgramPause
	Connected bool `json:"connected"`
}

// paused lists the programs that say they cannot work, never as nil.
func (s *site) paused() ([]pausedProgram, error) {
	ps, err := s.board.Pauses()
	if err != nil {
		return nil, err
	}
	out := make([]pausedProgram, len(ps))
	for i, p := range ps {
		out[i] = pausedProgram{ProgramPause: p, Connected: s.programs != nil && s.programs.Connected(p.Actor)}
	}
	return out, nil
}

func (s *site) tryAgain(w http.ResponseWriter, r *http.Request) {
	s.done(w, r, "/", s.board.TryAgain(r.PostFormValue("program"), r.PostFormValue("pause")))
}

func (s *site) pauseSource(w http.ResponseWriter, r *http.Request) {
	s.chooseSource(w, r, s.board.PauseSource)
}

func (s *site) removeSource(w http.ResponseWriter, r *http.Request) {
	s.chooseSource(w, r, s.board.RemoveSource)
}

func (s *site) startSource(w http.ResponseWriter, r *http.Request) {
	s.chooseSource(w, r, s.board.StartSource)
}

// chooseSource pauses, removes or starts a service for the person signed in.
func (s *site) chooseSource(w http.ResponseWriter, r *http.Request, choose func(by, program, source string) error) {
	if !s.formRead(w, r, "/services") {
		return
	}
	program := r.PostFormValue("program")
	s.done(w, r, serviceURL(program, r.PostFormValue("source")), choose(actor(r), program, r.PostFormValue("source")))
}

// limitSource keeps the stop a person chose for one window of a service.
func (s *site) limitSource(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/services") {
		return
	}
	program := r.PostFormValue("program")
	source := r.PostFormValue("source")
	s.done(w, r, serviceURL(program, source), s.board.LimitSource(actor(r),
		program, source, r.PostFormValue("window"), r.PostFormValue("stop")))
}

func (s *site) trySource(w http.ResponseWriter, r *http.Request) {
	program := r.PostFormValue("program")
	s.done(w, r, serviceURL(program, r.PostFormValue("source")), s.board.TrySource(program, r.PostFormValue("source")))
}

// refreshModels asks a program to ask a service for its models again, and
// comes back to where its card says so.
func (s *site) refreshModels(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/services") {
		return
	}
	program, source := r.PostFormValue("program"), r.PostFormValue("source")
	s.done(w, r, serviceURL(program, source)+"#"+anchor("l", program, source),
		s.board.RefreshModels(program, source))
}
