// Package web serves Backpack's pages for people. A browser signs in once by
// pasting a token, which is kept in a cookie; the pages then read the board
// through the same operations as the API and the MCP server.
package web

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
	"github.com/lioneljmorrison/backpack/internal/search"
)

// cookieName holds the browser's token.
const cookieName = "backpack_token"

// cookieMaxAge keeps a browser signed in for a year, so a token is pasted
// once. Revoking the token still signs the browser out at its next request.
const cookieMaxAge = 365 * 24 * 60 * 60

//go:embed templates static
var files embed.FS

type site struct {
	lookup auth.LookupFunc
	board  *board.Board
	search *search.Index
	live   *live.Hub
	// alarms holds the alarms raised now, in memory; nil when alarms are
	// off, and every read of it is then empty.
	alarms *live.Alarms
	// idle holds the idle-capacity alarms raised now, in memory; nil keeps
	// the pages as they are, as alarms does.
	idle *live.Idle
	// notables holds the company feed's list of notable events, in memory;
	// nil keeps the activity page's list as it is, empty.
	notables *live.Notables
	// programs tracks each program's jobs connections; the floor's chat
	// panel asks it whether a chat-capable program is connected. Nil keeps
	// the panel's note as it is: no program ever reads as connected.
	programs *live.Programs
	pages    map[string]*template.Template
}

// page is what every template is given.
type page struct {
	Title string
	Actor string
	Error string
	// WS is the workspace a page is about, and Nav which of its pages.
	// NavFloor marks the floor and NavActivity the activity page as the
	// pages the header's "Projects" and activity links lead to.
	WS          *board.Workspace
	Nav         string
	NavFloor    bool
	NavActivity bool
	// Live names the kinds of change, such as "story phase", after which
	// the page fetches itself again; empty, the page doesn't watch.
	Live string
	Data any
}

// New returns the pages. Only /sign-in and /static/ are open without a
// token. Pages that watch the board hear of its changes from hub; the floor
// reads the alarms raised now from alarms and the idle-capacity alarms from
// idle, the company feed's list of notable events from notables, and asks
// programs whether a chat-capable program is connected; any may be nil, and
// the pages stay as they are.
func New(lookup auth.LookupFunc, b *board.Board, x *search.Index, hub *live.Hub, alarms *live.Alarms, idle *live.Idle, notables *live.Notables, programs *live.Programs) http.Handler {
	static, _ := fs.Sub(files, "static")
	assets := newAssets(static)
	s := &site{lookup: lookup, board: b, search: x, live: hub, alarms: alarms, idle: idle, notables: notables, programs: programs, pages: parse(assets)}

	signedIn := http.NewServeMux()
	signedIn.HandleFunc("GET /{$}", s.floor)
	signedIn.HandleFunc("GET /desk", s.desk)
	signedIn.HandleFunc("GET /services", s.services)
	// The page was Payroll until S-206.
	signedIn.Handle("GET /payroll", http.RedirectHandler("/services", http.StatusMovedPermanently))
	signedIn.HandleFunc("GET /models", s.models)
	signedIn.HandleFunc("GET /workspaces", s.workspaces)
	signedIn.HandleFunc("GET /activity", s.activity)
	signedIn.HandleFunc("GET /events", s.companyFeed)
	signedIn.HandleFunc("POST /sign-out", s.signOut)
	s.routePages(signedIn)
	s.routeActions(signedIn)
	s.routeAttachments(signedIn)

	mux := http.NewServeMux()
	mux.Handle("GET /static/", assets.handler())
	mux.HandleFunc("GET /sign-in", s.signInPage)
	mux.HandleFunc("POST /sign-in", s.signIn)
	mux.Handle("/", auth.RequireCookie(lookup, cookieName, "/sign-in")(signedIn))
	return http.NewCrossOriginProtection().Handler(mux)
}

func parse(a *assets) map[string]*template.Template {
	names := []string{"signin", "floor", "desk", "services", "models", "workspaces", "activity", "board", "story", "phases", "phase", "releases", "release", "ideas", "search", "newstory"}
	pages := make(map[string]*template.Template, len(names))
	for _, name := range names {
		pages[name] = template.Must(template.New("").Funcs(funcs).Funcs(template.FuncMap{"static": a.url}).ParseFS(files, "templates/layout.html", "templates/attachments.html", "templates/run.html", "templates/"+name+".html"))
	}
	return pages
}

// attachView is what the attachments template is given: the files on one item
// and the address its forms post to.
type attachView struct {
	WS, Base string
	Items    []board.AttachmentRef
}

var funcs = template.FuncMap{"hasPrefix": strings.HasPrefix,
	"attachments": func(ws, path string, items []board.AttachmentRef) attachView {
		return attachView{WS: ws, Base: "/w/" + ws + "/" + path + "/attachments", Items: items}
	}, "label": label, "storyLabel": storyLabel, "when": when, "percent": percent,
	"list": func(v ...string) []string { return v },
	// The floor's desks: initials, the agent's own colour and its stage
	// text. The stage bar's steps are computed on the desk itself, with
	// their outcomes from the story's recent lines.
	"initials":    initials,
	"agentColour": agentColour,
	// The floor's waiting banner: text as one cut line, and a list
	// joined for the options line.
	"cut":  cutOneLine,
	"join": strings.Join,
}

// card is what the card template is given: a story and its workspace, and
// for a backlog story the stories either side, to move it past.
type card struct {
	WS       string
	S        board.Story
	Up, Down string
	Movable  bool
	// Repo and Tone are the story's repository and its colour class, set only
	// when the workspace has several repositories.
	Repo, Tone string
	// Moves are the columns the card may be dropped on, from board.Moves: a
	// status, or "merged:branch" for a merge.
	Moves []string
}

func cardOf(ws string, s board.Story) card { return card{WS: ws, S: s} }

// render writes the named page, or a plain error if it can't be built, so a
// half-written page is never sent.
func (s *site) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	p.Actor, _ = auth.ActorFrom(r.Context())
	if msg := s.takeFlash(w, r); msg != "" && p.Error == "" {
		p.Error = msg
	}
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", p); err != nil {
		log.Printf("web: render %s: %v", name, err)
		http.Error(w, "the page could not be shown", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w) // the response is already under way
}

func (s *site) signInPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "signin", page{Title: "Sign in"})
}

func (s *site) signIn(w http.ResponseWriter, r *http.Request) {
	tok := r.PostFormValue("token")
	actor, ok, err := s.lookup(tok)
	if err != nil {
		log.Printf("web: sign-in: %v", err)
		s.render(w, r, http.StatusServiceUnavailable, "signin", page{Title: "Sign in", Error: "Signing in is unavailable right now. Try again shortly."})
		return
	}
	if tok == "" || !ok {
		s.render(w, r, http.StatusUnauthorized, "signin", page{Title: "Sign in", Error: "That token was not recognised. Check it, or issue a new one with make token."})
		return
	}
	log.Printf("web: %s signed in", actor)
	http.SetCookie(w, s.cookie(r, tok, cookieMaxAge))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *site) signOut(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, s.cookie(r, "", -1))
	http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
}

// cookie keeps tok where scripts can't read it and other sites can't send
// it. It is Secure everywhere but a loopback host, which is reached over
// plain HTTP.
func (s *site) cookie(r *http.Request, tok string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    tok,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   !loopback(r.Host),
		SameSite: http.SameSiteStrictMode,
	}
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// fail shows a board refusal with its reason, and hides anything else.
func (s *site) fail(w http.ResponseWriter, r *http.Request, err error) {
	if e := (*board.Error)(nil); errors.As(err, &e) && e.Kind == board.NotFound {
		http.Error(w, e.Msg, http.StatusNotFound)
		return
	}
	if e := (*board.Error)(nil); errors.As(err, &e) && e.Kind == board.Conflict {
		http.Error(w, e.Msg, http.StatusConflict)
		return
	}
	log.Printf("web: %s %s: %v", r.Method, r.URL.Path, err)
	http.Error(w, "the board is unavailable", http.StatusServiceUnavailable)
}
