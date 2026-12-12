package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/health"
)

// Fixtures are invented: the secret, repository, branches and pull requests
// do not exist.
const (
	hookSecret = "test-only-webhook-secret"
	hookRepo   = "https://github.example/acme/widgets"
	hookPR     = hookRepo + "/pull/7"
)

type hookRig struct {
	b       *board.Board
	h       http.Handler
	changed []board.Change
	mu      sync.Mutex
}

// newHookRig has workspaces demo and other, each with a story S-1 in review on
// branch feature/x holding pull request hookPR (other's holds .../pull/8).
func newHookRig(t *testing.T, secret string) *hookRig {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	r := &hookRig{b: b}
	b.OnChange(func(c board.Change) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.changed = append(r.changed, c)
	})
	tester := func(string) (string, bool, error) { return "tester", true, nil }
	r.h = New(map[string]health.Check{}, tester, b, nil, nil, nil, WithGitHubSecret(secret))
	for ws, pr := range map[string]string{"demo": hookPR, "other": hookRepo + "/pull/8"} {
		if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: ws, Name: ws, RepoURL: hookRepo}); err != nil {
			t.Fatal(err)
		}
		if _, err := b.AddStory(ws, "tester", board.NewStory{Title: "One"}); err != nil {
			t.Fatal(err)
		}
		for _, c := range []board.StatusChange{{To: board.InProgress, Branch: "feature/x"}, {To: board.InReview, PRURL: pr}} {
			if _, err := b.SetStatus(ws, "tester", "S-1", c); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.changed = nil
	return r
}

func sign(body string) string {
	m := hmac.New(sha256.New, []byte(hookSecret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// send posts a delivery to workspace ws; sig "" signs the body properly.
func (r *hookRig) send(ws, event, sig, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/workspaces/"+ws+"/github", strings.NewReader(body))
	if sig == "" {
		sig = sign(body)
	}
	req.Header.Set("X-Hub-Signature-256", sig)
	req.Header.Set("X-GitHub-Event", event)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *hookRig) status(t *testing.T, ws string) string {
	t.Helper()
	s, err := r.b.Story(ws, "S-1")
	if err != nil {
		t.Fatal(err)
	}
	return s.Status
}

func (r *hookRig) logLen(t *testing.T, ws string) int {
	t.Helper()
	l, err := r.b.Log(ws, "S-1")
	if err != nil {
		t.Fatal(err)
	}
	return len(l)
}

func closedPR(url string, merged bool, base string) string {
	return fmt.Sprintf(`{"action":"closed","pull_request":{"html_url":%q,"merged":%t,"merge_commit_sha":"abc123","base":{"ref":%q}}}`, url, merged, base)
}

func failedRun(name, branch, conclusion string) string {
	return fmt.Sprintf(`{"action":"completed","workflow_run":{"name":%q,"conclusion":%q,"head_branch":%q,"html_url":%q,"run_attempt":1},"repository":{"html_url":%q}}`,
		name, conclusion, branch, hookRepo+"/actions/runs/5", hookRepo)
}

func TestTheWebhookRefusesWithoutAValidSignatureAndSaysNothingAboutTheWorkspace(t *testing.T) {
	r := newHookRig(t, hookSecret)
	body := closedPR(hookPR, true, "main")
	for name, sig := range map[string]string{"bad": "sha256=" + strings.Repeat("0", 64), "wrong length": sign(body)[:20], "no prefix": strings.TrimPrefix(sign(body), "sha256="), "not hex": "sha256=zz"} {
		for _, ws := range []string{"demo", "nowhere"} {
			if w := r.send(ws, "pull_request", sig, body); w.Code != http.StatusUnauthorized {
				t.Fatalf("%s signature, %s: status %d", name, ws, w.Code)
			}
		}
	}
	req := httptest.NewRequest("POST", "/v1/workspaces/demo/github", strings.NewReader(body))
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no signature: status %d", w.Code)
	}
	if got := r.status(t, "demo"); got != board.InReview {
		t.Fatalf("status %s", got)
	}
}

func TestTheWebhookIsNotFoundWhenNoSecretIsSet(t *testing.T) {
	r := newHookRig(t, "")
	body := closedPR(hookPR, true, "main")
	// Even a signature made with an empty key is refused.
	m := hmac.New(sha256.New, nil)
	m.Write([]byte(body))
	if w := r.send("demo", "pull_request", "sha256="+hex.EncodeToString(m.Sum(nil)), body); w.Code != http.StatusNotFound {
		t.Fatalf("status %d", w.Code)
	}
	if got := r.status(t, "demo"); got != board.InReview {
		t.Fatalf("status %s", got)
	}
}

func TestTheWebhookRefusesABodyOverTheLimit(t *testing.T) {
	r := newHookRig(t, hookSecret)
	body := `{"pad":"` + strings.Repeat("x", githubBodyLimit) + `"}`
	if w := r.send("demo", "ping", "", body); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d", w.Code)
	}
}

func TestAPingIsAnswered(t *testing.T) {
	r := newHookRig(t, hookSecret)
	if w := r.send("demo", "ping", "", `{"zen":"Keep it logically awesome."}`); w.Code/100 != 2 {
		t.Fatalf("status %d", w.Code)
	}
}

func TestAMergedPullRequestMergesItsStoryAndTellsTheWatchers(t *testing.T) {
	r := newHookRig(t, hookSecret)
	if w := r.send("demo", "pull_request", "", closedPR(hookPR, true, "main")); w.Code/100 != 2 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	s, _ := r.b.Story("demo", "S-1")
	if s.Status != board.Merged || s.Into != "main" {
		t.Fatalf("story %+v", s)
	}
	l, _ := r.b.Log("demo", "S-1")
	if e := l[len(l)-1]; e.Actor != board.BackpackActor || e.Commit != "abc123" {
		t.Fatalf("entry %+v", e)
	}
	if len(r.changed) != 1 || r.changed[0].ID != "S-1" || r.changed[0].Workspace != "demo" {
		t.Fatalf("announced %v", r.changed)
	}
	if got := r.status(t, "other"); got != board.InReview {
		t.Fatalf("the other workspace's story is %s", got)
	}
}

// capture collects what the server logs while f runs.
func capture(f func()) string {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(io.Discard)
	f()
	return buf.String()
}

func TestADeliveryThatChangesNothingIsAnsweredWith2xxAndLogsWhy(t *testing.T) {
	r := newHookRig(t, hookSecret)
	n := r.logLen(t, "demo")
	cases := []struct{ name, event, body, why string }{
		{"closed unmerged", "pull_request", closedPR(hookPR, false, "main"), "not merged"},
		{"unknown pull request", "pull_request", closedPR(hookRepo+"/pull/99", true, "main"), "no story"},
		{"another workspace's pull request", "pull_request", closedPR(hookRepo+"/pull/8", true, "main"), "no story"},
		{"a base branch the board does not know", "pull_request", closedPR(hookPR, true, "release-9"), "release-9"},
		{"an opened pull request", "pull_request", `{"action":"opened","pull_request":{"html_url":"` + hookPR + `"}}`, "opened"},
		{"a successful run", "workflow_run", failedRun("CI", "feature/x", "success"), "success"},
		{"a run still going", "workflow_run", `{"action":"requested","workflow_run":{}}`, "requested"},
		{"another branch's failed run", "workflow_run", failedRun("CI", "feature/y", "failure"), "no story"},
		{"an event not asked for", "push", `{}`, "push"},
	}
	for _, c := range cases {
		var code int
		out := capture(func() { code = r.send("demo", c.event, "", c.body).Code })
		if code/100 != 2 || !strings.Contains(out, c.why) {
			t.Fatalf("%s: status %d, log %q", c.name, code, out)
		}
	}
	if r.status(t, "demo") != board.InReview || r.logLen(t, "demo") != n || len(r.changed) != 0 {
		t.Fatalf("something changed: log %d -> %d, announced %v", n, r.logLen(t, "demo"), r.changed)
	}
}

func TestAMergeDeliveredTwiceChangesTheStoryOnce(t *testing.T) {
	r := newHookRig(t, hookSecret)
	body := closedPR(hookPR, true, "main")
	r.send("demo", "pull_request", "", body)
	n := r.logLen(t, "demo")
	var code int
	out := capture(func() { code = r.send("demo", "pull_request", "", body).Code })
	if code/100 != 2 || !strings.Contains(out, "not in review") || r.logLen(t, "demo") != n || len(r.changed) != 1 {
		t.Fatalf("status %d, log %q, entries %d -> %d, announced %v", code, out, n, r.logLen(t, "demo"), r.changed)
	}
}

func TestAFailedRunIsNotedOnceWithItsNameAndLinkAndTheStatusStays(t *testing.T) {
	r := newHookRig(t, hookSecret)
	n := r.logLen(t, "demo")
	for _, conclusion := range []string{"failure", "failure", "timed_out"} {
		if w := r.send("demo", "workflow_run", "", failedRun("Build and test", "feature/x", conclusion)); w.Code/100 != 2 {
			t.Fatalf("status %d", w.Code)
		}
	}
	l, _ := r.b.Log("demo", "S-1")
	if len(l) != n+2 { // the repeated failure adds nothing; a timeout is another note
		t.Fatalf("log grew by %d", len(l)-n)
	}
	e := l[n]
	if e.Kind != "note" || e.Actor != board.BackpackActor ||
		!strings.Contains(e.Text, "Build and test") || !strings.Contains(e.Text, hookRepo+"/actions/runs/5") {
		t.Fatalf("entry %+v", e)
	}
	if r.status(t, "demo") != board.InReview || len(r.changed) != 2 {
		t.Fatalf("status %s, announced %v", r.status(t, "demo"), r.changed)
	}
}

func TestControlCharactersInARunsNameAreNotedEscapedNotTrusted(t *testing.T) {
	r := newHookRig(t, hookSecret)
	n := r.logLen(t, "demo")
	body := strings.Replace(failedRun("badname", "feature/x", "failure"), "badname", `bad\u0000\u202ename`, 1)
	if w := r.send("demo", "workflow_run", "", body); w.Code/100 != 2 {
		t.Fatalf("status %d", w.Code)
	}
	l, _ := r.b.Log("demo", "S-1")
	if len(l) != n+1 || strings.ContainsAny(l[n].Text, "\x00\u202e") || !strings.Contains(l[n].Text, `bad\x00\u202ename`) {
		t.Fatalf("log %+v", l[n:])
	}
}

func TestAWorkspaceThatDoesNotExistIsNotFoundAndBrokenJSONIsABadRequest(t *testing.T) {
	r := newHookRig(t, hookSecret)
	if w := r.send("nowhere", "pull_request", "", closedPR(hookPR, true, "main")); w.Code != http.StatusNotFound {
		t.Fatalf("status %d", w.Code)
	}
	if w := r.send("demo", "pull_request", "", `{not json`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad json: status %d", w.Code)
	}
}

func TestOutsideTextCannotForgeALogLine(t *testing.T) {
	r := newHookRig(t, hookSecret)
	for name, f := range map[string]func() int{
		"workspace in the path": func() int { return r.send("demo%0AFAKE", "pull_request", "", closedPR(hookPR, false, "main")).Code },
		"branch in the payload": func() int {
			return r.send("demo", "workflow_run", "", failedRun("CI", `feature/y\nFAKE line`, "failure")).Code
		},
		"base in the payload": func() int { return r.send("demo", "pull_request", "", closedPR(hookPR, true, `no\nFAKE line`)).Code },
	} {
		var code int
		out := capture(func() { code = f() })
		if code == http.StatusInternalServerError || strings.Count(out, "\n") != 1 || !strings.Contains(out, "FAKE") {
			t.Fatalf("%s: status %d, log %q", name, code, out)
		}
	}
}
