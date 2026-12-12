package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// githubBodyLimit is the most of a delivery that is read. It is read whole
// into memory before its signature can be checked, and anyone can send one,
// so it is far under GitHub's own cap of 25 MB: the two events used here are
// a few tens of kilobytes at most (a pull request's description is at most
// 64 KB), and 1 MiB leaves room for them.
const githubBodyLimit = 1 << 20

// githubHandler serves GitHub's webhook for a workspace. It sits outside the
// bearer token: a delivery is trusted only when X-Hub-Signature-256 is the
// HMAC-SHA256 of its body under secret. With no secret the route is not
// there (404). A bad or missing signature is 401 before anything is parsed,
// and never says whether the workspace exists.
//
// A delivery that can never succeed (an event not asked for, a pull request
// no story has, a branch the board does not know, a story already merged)
// is answered 2xx, changes nothing and logs why; only a failing database is
// a 5xx. Text from GitHub is data: it goes through the board's plain-text
// rules like any other. Everything that comes from outside (the path, a
// header, the payload) is logged quoted, so it cannot forge a log line.
func githubHandler(secret string, b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if secret == "" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, githubBodyLimit))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "cannot read body", http.StatusBadRequest)
			return
		}
		if !validSignature(secret, body, r.Header.Get("X-Hub-Signature-256")) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		ws, event := r.PathValue("ws"), r.Header.Get("X-GitHub-Event")
		ignore := func(format string, args ...any) {
			log.Printf("github %q %q: nothing changed: %q", ws, event, fmt.Sprintf(format, args...))
			w.WriteHeader(http.StatusNoContent)
		}
		fail := func(err error) {
			var be *board.Error
			switch {
			case errors.As(err, &be) && be.Kind == board.NotFound:
				http.Error(w, be.Msg, http.StatusNotFound)
			case errors.As(err, &be) && (be.Kind == board.Invalid || be.Kind == board.Conflict):
				ignore("%s", be.Msg) // retrying would be refused the same way
			default:
				log.Printf("github %q %q: %q", ws, event, err.Error())
				http.Error(w, "the board could not record this", http.StatusInternalServerError)
			}
		}
		switch event {
		case "ping":
			w.WriteHeader(http.StatusNoContent)
		case "pull_request":
			var p struct {
				Action      string `json:"action"`
				PullRequest struct {
					HTMLURL        string `json:"html_url"`
					Merged         bool   `json:"merged"`
					MergeCommitSHA string `json:"merge_commit_sha"`
					Base           struct {
						Ref string `json:"ref"`
					} `json:"base"`
				} `json:"pull_request"`
			}
			if json.Unmarshal(body, &p) != nil {
				http.Error(w, "not JSON", http.StatusBadRequest)
				return
			}
			pr := p.PullRequest
			if p.Action != "closed" || !pr.Merged {
				ignore("pull request %q is %q, not merged", pr.HTMLURL, p.Action)
				return
			}
			ids, skipped, err := b.MergePullRequest(ws, pr.HTMLURL, pr.MergeCommitSHA, pr.Base.Ref)
			if len(ids) > 0 {
				log.Printf("github %q: pull request %q merged into %q: merged %q", ws, pr.HTMLURL, pr.Base.Ref, ids)
			}
			switch {
			case err != nil:
				fail(err)
			case len(ids) == 0:
				ignore("%s", strings.Join(skipped, "; "))
			default:
				if len(skipped) > 0 {
					log.Printf("github %q: pull request %q: left alone: %q", ws, pr.HTMLURL, skipped)
				}
				w.WriteHeader(http.StatusNoContent)
			}
		case "workflow_run":
			var p struct {
				Action      string `json:"action"`
				WorkflowRun struct {
					Name       string `json:"name"`
					Conclusion string `json:"conclusion"`
					HeadBranch string `json:"head_branch"`
					HTMLURL    string `json:"html_url"`
					RunAttempt int    `json:"run_attempt"`
				} `json:"workflow_run"`
				Repository struct {
					HTMLURL string `json:"html_url"`
				} `json:"repository"`
			}
			if json.Unmarshal(body, &p) != nil {
				http.Error(w, "not JSON", http.StatusBadRequest)
				return
			}
			run := p.WorkflowRun
			if p.Action != "completed" || (run.Conclusion != "failure" && run.Conclusion != "timed_out") {
				ignore("workflow run is %q with conclusion %q, not a failure", p.Action, run.Conclusion)
				return
			}
			text := fmt.Sprintf("Workflow %q ended with %s (attempt %d): %s", run.Name, run.Conclusion, run.RunAttempt, run.HTMLURL)
			ids, skipped, err := b.NoteFailedRun(ws, run.HeadBranch, p.Repository.HTMLURL, text)
			switch {
			case err != nil:
				fail(err)
			case len(ids) == 0:
				ignore("%s", skipped)
			default:
				log.Printf("github %q: failed run noted on %q", ws, ids)
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			ignore("event %q is not one Backpack uses", event)
		}
	}
}

// validSignature reports whether header is "sha256=" and the hex HMAC-SHA256
// of body under secret, compared in constant time.
func validSignature(secret string, body []byte, header string) bool {
	sum, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(sum)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hmac.Equal(got, m.Sum(nil))
}
