// Command backpack runs the Backpack service and administers its tokens.
//
//	backpack serve
//	backpack token create --actor <name>
//	backpack token revoke --actor <name>
//	backpack reindex [--workspace <slug>]
//	backpack join --into <slug> --name <name> --actor <who> [--apply] <workspace> <workspace>...
//	backpack join --abort --into <slug>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor"
	"github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/health"
	"github.com/lioneljmorrison/backpack/internal/httpapi"
	"github.com/lioneljmorrison/backpack/internal/live"
	"github.com/lioneljmorrison/backpack/internal/search"
	"github.com/lioneljmorrison/backpack/internal/telegram"
)

const usage = `usage:
  backpack serve
  backpack token create --actor <name>
  backpack token revoke --actor <name>
  backpack reindex [--workspace <slug>]
  backpack join --into <slug> --name <name> --actor <who> [--apply] <workspace> <workspace>...
  backpack join --abort --into <slug>
`

const (
	// warmTimeout bounds loading the search model. On a new Typesense volume
	// that downloads it.
	warmTimeout = 2 * time.Minute
	// rebuildTimeout bounds rebuilding one workspace's index. It is there for
	// a Typesense that hangs, so it is far more than a large board needs.
	rebuildTimeout = 10 * time.Minute
)

type config struct {
	Addr         string
	FalkorURL    string
	TypesenseURL string
	TypesenseKey string
	SystemGraph  string
	// FilesDir holds the bytes of attachments.
	FilesDir string
	// GitHubSecret signs GitHub's webhook deliveries; with none the webhook
	// route is off. It is never printed or logged.
	GitHubSecret string
	// The three settings of the Telegram integration, as given: it is off
	// unless the token and the user id are both set (package telegram).
	TelegramToken, TelegramUserID, PublicURL string
	// WorkspacePrefix names each workspace's graph, ws:<slug>, and
	// CollectionPrefix its search collection, ws_<slug>. They are fixed;
	// only tests change them.
	WorkspacePrefix  string
	CollectionPrefix string
}

func loadConfig(getenv func(string) string) config {
	or := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	return config{
		Addr:             or("BACKPACK_ADDR", ":8780"),
		FalkorURL:        or("BACKPACK_FALKORDB_URL", "falkor://localhost:6379"),
		TypesenseURL:     or("BACKPACK_TYPESENSE_URL", "http://localhost:8108"),
		TypesenseKey:     getenv("BACKPACK_TYPESENSE_API_KEY"),
		SystemGraph:      or("BACKPACK_SYSTEM_GRAPH", "backpack"),
		FilesDir:         or("BACKPACK_FILES_DIR", "/data/files"),
		GitHubSecret:     getenv("BACKPACK_GITHUB_SECRET"),
		TelegramToken:    getenv("BACKPACK_TELEGRAM_BOT_TOKEN"),
		TelegramUserID:   getenv("BACKPACK_TELEGRAM_USER_ID"),
		PublicURL:        getenv("BACKPACK_PUBLIC_URL"),
		WorkspacePrefix:  "ws:",
		CollectionPrefix: "ws_",
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	return dispatch(loadConfig(getenv), args, out, errOut)
}

func dispatch(cfg config, args []string, out, errOut io.Writer) int {
	switch args[0] {
	case "serve":
		return report(errOut, serve(cfg))
	case "token":
		return token(cfg, args[1:], out, errOut)
	case "reindex":
		return reindex(cfg, args[1:], out, errOut)
	case "join":
		return join(cfg, args[1:], out, errOut)
	}
	fmt.Fprint(errOut, usage)
	return 2
}

// reindex rebuilds one workspace's search index, or every workspace's, from
// the board.
func reindex(cfg config, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("reindex", flag.ContinueOnError)
	fs.SetOutput(errOut)
	ws := fs.String("workspace", "", "only this workspace")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		return report(errOut, err)
	}
	defer db.Conn.Close()
	b, err := board.New(db, cfg.SystemGraph, cfg.WorkspacePrefix)
	if err != nil {
		return report(errOut, err)
	}
	x := search.New(cfg.TypesenseURL, cfg.TypesenseKey, cfg.CollectionPrefix, b)
	if *ws != "" {
		ctx, cancel := context.WithTimeout(context.Background(), rebuildTimeout)
		defer cancel()
		if err := x.Rebuild(ctx, *ws); err != nil {
			return report(errOut, err)
		}
		fmt.Fprintf(out, "reindexed %s\n", *ws)
		return 0
	}
	all, err := b.Workspaces()
	if err != nil {
		return report(errOut, err)
	}
	if err := x.RebuildAll(context.Background(), rebuildTimeout); err != nil {
		return report(errOut, err)
	}
	fmt.Fprintf(out, "reindexed %d workspace(s)\n", len(all))
	return 0
}

// join joins workspaces into one new workspace. Without --apply it reports
// what that would do and writes nothing; --apply does it; --abort undoes an
// interrupted join into the named workspace.
func join(cfg config, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	fs.SetOutput(errOut)
	into := fs.String("into", "", "the new workspace's slug")
	name := fs.String("name", "", "the new workspace's name")
	actor := fs.String("actor", "", "who the join is for")
	apply := fs.Bool("apply", false, "do the join instead of previewing it")
	abort := fs.Bool("abort", false, "undo an interrupted join into --into")
	if err := fs.Parse(args); err != nil || *into == "" {
		fmt.Fprint(errOut, usage)
		return 2
	}
	if *abort {
		if *apply || *name != "" || *actor != "" || fs.NArg() != 0 {
			fmt.Fprint(errOut, usage)
			return 2
		}
	} else if *name == "" || *actor == "" || fs.NArg() < 2 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		return report(errOut, err)
	}
	defer db.Conn.Close()
	b, err := board.New(db, cfg.SystemGraph, cfg.WorkspacePrefix)
	if err != nil {
		return report(errOut, err)
	}
	if *abort {
		if err := b.AbortJoin(*into); err != nil {
			return report(errOut, err)
		}
		fmt.Fprintf(out, "aborted the join into %s: the half-built workspace is gone and the sources accept writes again\n", *into)
		return 0
	}
	req := board.JoinRequest{Into: *into, Name: *name, Actor: *actor, From: fs.Args()}
	if !*apply {
		plan, err := b.PreviewJoin(req)
		if err != nil {
			return report(errOut, err)
		}
		fmt.Fprint(out, plan.Report())
		return 0
	}
	plan, err := b.ApplyJoin(req, board.JoinHooks{})
	if err != nil {
		return report(errOut, err)
	}
	fmt.Fprint(out, plan.AppliedReport())
	fmt.Fprint(out, reindexJoined(cfg, b, plan, errOut))
	return 0
}

// reindexJoined makes the new workspace searchable and drops the sources'
// indexes, and answers the line the join prints about it. The board change
// has stood by now, so a search failure never fails the join: it answers the
// reindex hint instead. Only the sources' own collections are dropped, and
// only after the new one was built.
func reindexJoined(cfg config, b *board.Board, plan board.JoinPlan, errOut io.Writer) string {
	const hint = "search: run make reindex\n"
	x := search.New(cfg.TypesenseURL, cfg.TypesenseKey, cfg.CollectionPrefix, b)
	ctx, cancel := context.WithTimeout(context.Background(), rebuildTimeout)
	defer cancel()
	if err := x.Rebuild(ctx, plan.Request.Into); err != nil {
		fmt.Fprintf(errOut, "backpack: search was not rebuilt: %v\n", err)
		return hint
	}
	var dropped []string
	for _, s := range plan.Sources {
		if err := x.Drop(ctx, s.Slug); err != nil {
			fmt.Fprintf(errOut, "backpack: the search index of %s was not dropped: %v\n", s.Slug, err)
			continue
		}
		dropped = append(dropped, s.Slug)
	}
	return fmt.Sprintf("search: rebuilt %s, dropped %s\n", plan.Request.Into, strings.Join(dropped, ", "))
}

func report(errOut io.Writer, err error) int {
	if err != nil {
		fmt.Fprintln(errOut, "backpack:", err)
		return 1
	}
	return 0
}

func token(cfg config, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || (args[0] != "create" && args[0] != "revoke") {
		fmt.Fprint(errOut, usage)
		return 2
	}
	fs := flag.NewFlagSet("token "+args[0], flag.ContinueOnError)
	fs.SetOutput(errOut)
	actor := fs.String("actor", "", "the person or agent the token belongs to")
	if err := fs.Parse(args[1:]); err != nil || *actor == "" {
		fmt.Fprint(errOut, usage)
		return 2
	}
	store, closeDB, err := openStore(cfg)
	if err != nil {
		return report(errOut, err)
	}
	defer closeDB()

	if args[0] == "create" {
		tok, err := store.CreateToken(*actor)
		if err != nil {
			return report(errOut, err)
		}
		fmt.Fprintln(out, tok)
		fmt.Fprintf(errOut, "token for %s: shown once, store it now\n", *actor)
		return 0
	}
	n, err := store.Revoke(*actor)
	if err != nil {
		return report(errOut, err)
	}
	fmt.Fprintf(out, "revoked %d token(s) for %s\n", n, *actor)
	return 0
}

func openStore(cfg config) (*auth.Store, func(), error) {
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		return nil, nil, err
	}
	store, err := auth.NewStore(db.SelectGraph(cfg.SystemGraph))
	if err != nil {
		db.Conn.Close()
		return nil, nil, err
	}
	return store, func() { db.Conn.Close() }, nil
}

func serve(cfg config) error {
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		return err
	}
	defer db.Conn.Close()
	store, err := auth.NewStore(db.SelectGraph(cfg.SystemGraph))
	if err != nil {
		return err
	}
	b, err := board.New(db, cfg.SystemGraph, cfg.WorkspacePrefix)
	if err != nil {
		return err
	}
	fs, err := files.New(cfg.FilesDir)
	if err != nil {
		return err
	}
	b.SetFiles(fs)
	// A work-lines delete that failed when a story completed is removed here,
	// at the start: the files of every completed story go.
	b.CleanCompletedStreamFiles()
	// The configured Telegram bot token is cut from every work line before it
	// is kept. Empty when Telegram is not set up, so that shape never matches.
	b.SetTelegramToken(cfg.TelegramToken)
	tg, err := newTelegram(cfg, b)
	if err != nil {
		return err
	}
	defer tg.Close()
	x := search.New(cfg.TypesenseURL, cfg.TypesenseKey, cfg.CollectionPrefix, b)
	// Pages hear of a change first; updating search can take a while.
	hub := live.New()
	// An alarm when an agent goes silent on a story in progress: one timer
	// per agent, reset by each line, raised and cleared on the company feed
	// through the hub, and read by the floor at load. The tracker raises a
	// second alarm when an agent loops — three tries at one stage, or the
	// same failure three times in a row — which stands while the story is
	// in progress or in review, so it is told both rules: in progress for
	// the silence, in flight (in progress or in review) for the loop. A
	// third alarm raises when a stage overruns — three times its median
	// length over the recent completed stories' summaries, read from the
	// board when the stage starts. In memory only: after a restart the
	// alarms are worked out again as lines arrive, the loop count starts
	// afresh, and the summaries are read again from the graph. Each raised
	// alarm also reaches the owner in Telegram — sent once in the
	// background, its message edited to show it cleared, and nothing at all
	// when Telegram is off (the nil service does nothing) — and the
	// callbacks never wait for it.
	alarms := live.NewAlarms(func(ws, id string) bool {
		st, err := b.Story(ws, id)
		return err == nil && st.ID != "" && st.Status == board.InProgress
	}, func(ws, id string) bool {
		st, err := b.Story(ws, id)
		return err == nil && st.ID != "" && (st.Status == board.InProgress || st.Status == board.InReview)
	}, func(al live.Alarm) {
		hub.PublishAlarm(al)
		tg.AlarmRaised(al)
	}, func(al live.Alarm) {
		hub.PublishAlarm(al)
		tg.AlarmCleared(al)
	}, live.SilentAfter, b.CompletedStageTimes)
	// An alarm when free capacity sits idle: a source that is open and free
	// while no agent holds a story, with work waiting to be built somewhere,
	// for 5 minutes raises an alarm per source. It rides the same callbacks
	// as the other alarms to the company feed through the hub and to the
	// owner in Telegram. In memory only: a restart evaluates once at
	// startup, and a source still idle then runs its timer again.
	idle := live.NewIdle(b.ProgramSources, b.Heartbeats, func() bool {
		all, err := b.Workspaces()
		if err != nil {
			return false
		}
		for _, ws := range all {
			st, err := b.Next(ws.Slug, "")
			if err != nil {
				continue // A joined or joining workspace has nothing to read.
			}
			if st != nil {
				return true
			}
		}
		return false
	}, func(al live.Alarm) {
		hub.PublishAlarm(al)
		tg.AlarmRaised(al)
	}, func(al live.Alarm) {
		hub.PublishAlarm(al)
		tg.AlarmCleared(al)
	}, live.IdleAfter)
	// The company feed's list of notable events: refilled from the board
	// before the pages are served, kept live from the change hook. In memory
	// only: after a restart the list is read again from the graph.
	notables := live.NewNotables(b.Workspaces, b.NotableEntries, b.ProgramStaff, hub.PublishNotable)
	b.OnChange(func(c board.Change) {
		hub.Publish(c)
		x.Report(c)
		tg.Changed(c)
		alarms.Changed(c)
		idle.Changed(c)
		notables.Changed(c)
	})
	// The company feed's pages see every agent's state through the same hub.
	b.OnAgents(hub.PublishAgent)
	// Every kept message of the company conversation reaches the floor's
	// panel through the hub, and Telegram carries a conversation message
	// from or to the configured person (S-115, S-116).
	b.OnChat(func(e board.ChatEntry) {
		hub.PublishChat(e)
		tg.ChatChanged(e)
	})
	// A page watching one story hears its accepted work lines through it
	// too, and each kept line resets its agent's silence and its program's
	// hold on idle capacity.
	b.OnWorkLines(func(ws, id string, lines []board.WorkLine) {
		hub.PublishLines(ws, id, lines)
		alarms.Lines(ws, id, lines)
		idle.Lines()
	})
	// A new source list re-judges every idle timer: the trackers run from
	// events only, so a change to a source list announces the new one.
	b.OnSources(func(string, []board.Source) { idle.Sources() })
	// A program that says it cannot work reaches the floor and Telegram, and a
	// person's Try again reaches the program's job stream.
	b.OnPause(func(actor string) {
		hub.PublishPause(actor)
		tg.PauseChanged(actor)
	})
	// A program that has been gone for 15 minutes has its stories returned
	// to the backlog. Stopping the server ends every stream, which is not a
	// program going away. Shutdown hooks run in no set order, but a timer set
	// by an ending stream is 15 minutes out and the process exits first, and
	// Close stops them all anyway.
	programs := live.NewPrograms(func(ws, program string) error {
		_, err := b.GiveBack(ws, program)
		return err
	}, live.GiveBackAfter)
	watchHolders(b, programs)
	tg.Start() // in the background: Backpack serves while Telegram is down
	idle.Start()
	notables.Fill()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Search is rebuilt in the background, so the board answers at once. The
	// rebuild reads the board: it ends before the database is closed.
	rebuilt := make(chan struct{})
	go func() {
		defer close(rebuilt)
		rebuild(ctx, x)
	}()
	defer func() {
		stop()
		<-rebuilt
	}()
	checks := map[string]health.Check{
		"falkordb":  func(context.Context) error { return falkor.Ping(db) },
		"typesense": health.Typesense(cfg.TypesenseURL),
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           newAPIHandler(cfg, checks, store.ActorFor, b, x, hub, programs, tg, alarms, idle, notables),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	// Shutdown waits for open requests; live pages' streams never finish.
	srv.RegisterOnShutdown(alarms.Close)
	srv.RegisterOnShutdown(idle.Close)
	srv.RegisterOnShutdown(programs.Close)
	srv.RegisterOnShutdown(hub.Close)

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("backpack listening on %s", cfg.Addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newAPIHandler assembles the server's handler: the API under /v1 and MCP,
// the pages for people, and the webhook routes GitHub and Telegram open.
// The alarms tracker rides to the pages with WithAlarms: the floor reads the
// alarms raised now when it loads, and the company feed opens with them. The
// idle tracker rides with WithIdle: the floor counts its alarms too. The
// notables tracker rides with WithNotables: the floor reads the company
// feed's list when it loads, and the company feed opens with it.
func newAPIHandler(cfg config, checks map[string]health.Check, lookup auth.LookupFunc, b *board.Board, x *search.Index, hub *live.Hub, programs *live.Programs, tg *telegram.Service, alarms *live.Alarms, idle *live.Idle, notables *live.Notables) http.Handler {
	return httpapi.New(checks, lookup, b, x, hub, programs,
		httpapi.WithGitHubSecret(cfg.GitHubSecret), httpapi.WithTelegram(tg.Handler()), httpapi.WithAlarms(alarms),
		httpapi.WithIdle(idle), httpapi.WithNotables(notables))
}

// rebuild loads the search model, then refills every workspace's search
// index from the board. The board works without search, so a failure is only
// logged. It ends early when ctx does: the service is stopping, and the next
// start rebuilds again.
func rebuild(ctx context.Context, x *search.Index) {
	warm, cancel := context.WithTimeout(ctx, warmTimeout)
	defer cancel()
	err := x.Warm(warm)
	if err != nil && ctx.Err() == nil {
		log.Printf("search: loading the model failed, search is unavailable until a reindex: %v", err)
		return
	}
	if err == nil {
		err = x.RebuildAll(ctx, rebuildTimeout)
	}
	switch {
	case ctx.Err() != nil:
		log.Print("search: rebuild stopped with the service; the next start rebuilds again")
	case err != nil:
		log.Printf("search: rebuild failed, search may be incomplete until a reindex: %v", err)
	default:
		log.Print("search: index rebuilt")
	}
}

// watchHolders gives every program holding a story a fresh 15 minutes to
// connect, for after a restart: no program has a stream open yet. A failure
// is logged and the service starts anyway; a program that reconnects and
// leaves again is still covered.
func watchHolders(b *board.Board, programs *live.Programs) {
	hs, err := b.Holders()
	if err != nil {
		log.Printf("programs: listing the stories programs hold failed, those whose program is gone will stay taken: %v", err)
		return
	}
	for _, h := range hs {
		programs.Watch(h.Workspace, h.Program)
	}
}

// newTelegram is the Telegram integration, or nil when it is off. A token and
// user id with no usable public address is an error, so a half-set-up Backpack
// says so at start-up instead of never reaching anyone. The error never holds
// the token.
func newTelegram(cfg config, b telegram.Board) (*telegram.Service, error) {
	c, err := telegram.ConfigFromEnv(func(k string) string {
		return map[string]string{
			"BACKPACK_TELEGRAM_BOT_TOKEN": cfg.TelegramToken, "BACKPACK_TELEGRAM_USER_ID": cfg.TelegramUserID,
			"BACKPACK_PUBLIC_URL": cfg.PublicURL,
		}[k]
	})
	if err != nil || c == nil {
		return nil, err
	}
	log.Print("telegram: on; questions and alarms are sent to the configured user")
	return telegram.New(*c, b), nil
}
