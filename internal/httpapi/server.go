// Package httpapi serves Backpack's HTTP API. The contract is api/openapi.yaml.
package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/health"
	"github.com/lioneljmorrison/backpack/internal/live"
	"github.com/lioneljmorrison/backpack/internal/mcpserver"
	"github.com/lioneljmorrison/backpack/internal/search"
	"github.com/lioneljmorrison/backpack/internal/web"
)

const healthTimeout = 2 * time.Second

// Option sets something New does not take as an argument.
type Option func(*options)

type options struct {
	githubSecret string
	telegram     http.Handler
	alarms       *live.Alarms
	idle         *live.Idle
	notables     *live.Notables
}

// WithGitHubSecret turns on the webhook route with the secret GitHub signs
// its deliveries with. With none, the route answers 404.
func WithGitHubSecret(secret string) Option { return func(o *options) { o.githubSecret = secret } }

// WithTelegram mounts Telegram's webhook, POST /v1/telegram, which has no
// bearer token: the handler checks the secret Telegram sends. Without it the
// route answers 404.
func WithTelegram(h http.Handler) Option { return func(o *options) { o.telegram = h } }

// WithAlarms gives the pages the alarms tracker — the alarms raised now,
// which the floor reads at load and the company feed opens with. Without it
// the floor shows and counts no alarms.
func WithAlarms(al *live.Alarms) Option { return func(o *options) { o.alarms = al } }

// WithIdle gives the pages the idle-capacity tracker — the alarms raised
// now for free sources left idle while work waits, which the floor counts
// with the other alarms and the company feed opens with. Without it the
// floor counts none of them.
func WithIdle(i *live.Idle) Option { return func(o *options) { o.idle = i } }

// WithNotables gives the pages the notables tracker — the company feed's
// list of notable events, which the activity page reads at load and the
// company feed opens with. Without it the activity page's list is empty.
func WithNotables(n *live.Notables) Option { return func(o *options) { o.notables = n } }

// New returns the API handler. /healthz is the only route open without a
// token; everything under /v1/, and the MCP server at /mcp, requires one.
// Every other path is the pages for people, which sign in with a cookie.
// Searches go to x, the index of b, and the pages hear of b's changes from
// hub. programs, when given, tracks the programs connected to the jobs
// stream, to give back the stories of one that has gone.
//
// The other routes open without a token are GitHub's webhook,
// POST /v1/workspaces/{ws}/github, which is signed instead (github.go), and
// Telegram's, POST /v1/telegram, which carries a secret header (package
// telegram).
func New(checks map[string]health.Check, lookup auth.LookupFunc, b *board.Board, x *search.Index, hub *live.Hub, programs *live.Programs, opts ...Option) http.Handler {
	var o options
	for _, f := range opts {
		f(&o)
	}
	v1 := http.NewServeMux()
	v1.HandleFunc("GET /v1/whoami", whoami)
	staffRoutes(v1, b)
	sourceRoutes(v1, b)
	scorecardRoutes(v1, b)
	catalogueRoutes(v1, b)
	pauseRoutes(v1, b)
	chatRoutes(v1, b)
	routeBoard(v1, b, programs)
	v1.HandleFunc("GET /v1/workspaces/{ws}/search", searchHandler(x))
	v1.HandleFunc("GET /v1/workspaces/{ws}/jobs", jobs(b, hub, programs, lookup))
	v1.HandleFunc("POST /v1/workspaces/{ws}/batch", batchHandler(v1))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz(checks))
	mux.Handle("POST /v1/workspaces/{ws}/github", githubHandler(o.githubSecret, b))
	mux.Handle("POST /v1/telegram", telegramRoute(o.telegram))
	mux.Handle("/v1/", auth.Require(lookup)(v1))
	mux.Handle("/mcp", auth.Require(lookup)(mcpserver.New(b, x)))
	mux.Handle("/", web.New(lookup, b, x, hub, o.alarms, o.idle, o.notables, programs))
	return mux
}

func healthz(checks map[string]health.Check) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
		defer cancel()
		status, results := http.StatusOK, map[string]string{}
		for name, check := range checks {
			if err := check(ctx); err != nil {
				// The route is public: log the detail, report only the name.
				log.Printf("health: %s: %v", name, err)
				results[name], status = "unavailable", http.StatusServiceUnavailable
				continue
			}
			results[name] = "ok"
		}
		overall := "ok"
		if status != http.StatusOK {
			overall = "degraded"
		}
		writeJSON(w, status, map[string]any{"status": overall, "checks": results})
	}
}

func whoami(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.ActorFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"actor": actor})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the response is already under way
}

// telegramRoute is the webhook's handler, or a 404 when Telegram is off.
func telegramRoute(h http.Handler) http.Handler {
	if h == nil {
		return http.NotFoundHandler()
	}
	return h
}
