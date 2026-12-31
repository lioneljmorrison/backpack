package board

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	falkordb "github.com/FalkorDB/falkordb-go/v2"
)

// AddRequest is a service a person asks a program to add. It never holds a
// key: the program works out the key's name and says how to save it.
type AddRequest struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Type string `json:"type"`
	// Models are the service's own ids.
	Models    []string `json:"models"`
	Free      bool     `json:"free"`
	Emergency bool     `json:"emergency"`
}

// SourceAdd is one request as the program's job list carries it.
type SourceAdd struct {
	ID string `json:"id"`
	AddRequest
}

// ServiceAdd is one request as kept: who asked and when, and how it stands
// (waiting, added or refused, the last with the program's reason).
type ServiceAdd struct {
	SourceAdd
	State, Reason, By, At string
}

// AddAnswer is a program's answer to one request: added, or refused with a
// reason.
type AddAnswer struct{ ID, State, Reason string }

const (
	addNameMax   = 30
	addURLMax    = 200
	addModelsMax = 20
	addModelMax  = 150
	addIDMax     = 40
	addReasonMax = 300
)

var (
	addName  = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	addModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
)

// checkAdd checks a request and trims one trailing slash from its address.
// The program applies stricter rules of its own. A refusal never repeats the
// address, which may have had a key pasted into it.
func checkAdd(req *AddRequest) error {
	if len(req.Name) > addNameMax || !addName.MatchString(req.Name) {
		return refuse(Invalid, "name must be at most %d lower-case letters and digits, starting with a letter, with single hyphens between", addNameMax)
	}
	req.URL = strings.TrimSuffix(req.URL, "/")
	// "?" and "#" are looked for in the text: an empty one does not show in
	// the parsed address. The parse error is dropped, as it quotes the input.
	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		len(req.URL) > addURLMax || strings.ContainsAny(req.URL, "?#") || strings.ContainsFunc(req.URL, unicode.IsSpace) || plainText(req.URL) != nil {
		return refuse(Invalid, "url must be an http or https address of at most %d characters, with no user name, query, fragment or spaces", addURLMax)
	}
	if req.Type != "openai" && req.Type != "anthropic" {
		return refuse(Invalid, "type must be openai or anthropic")
	}
	if len(req.Models) < 1 || len(req.Models) > addModelsMax {
		return refuse(Invalid, "models must list 1 to %d models", addModelsMax)
	}
	for _, m := range req.Models {
		if len(m) > addModelMax || !addModel.MatchString(m) {
			return refuse(Invalid, "models must each be at most %d letters, digits, dots, colons, slashes, hyphens or underscores, starting with a letter or digit", addModelMax)
		}
	}
	return nil
}

// checkAnswers checks a program's answers before anything is written.
func checkAnswers(adds []AddAnswer) error {
	seen := make(map[string]bool, len(adds))
	for _, a := range adds {
		if err := validateStaffText("id", a.ID, addIDMax); err != nil {
			return err
		}
		if seen[a.ID] {
			return refuse(Invalid, "id %q is repeated in adds", a.ID)
		}
		seen[a.ID] = true
		switch a.State {
		case "added":
			if a.Reason != "" {
				return refuse(Invalid, "reason is only for a refused add")
			}
		case "refused":
			if err := validateStaffText("reason", a.Reason, addReasonMax); err != nil {
				return err
			}
		default:
			return refuse(Invalid, "state of an add must be added or refused")
		}
	}
	return nil
}

// AddSource asks a program to add a service. The rule and the write are one
// query: only a program that said it can add services is asked, a waiting
// request for the name is left as it is, and a settled one is replaced.
func (b *Board) AddSource(by, actor string, req AddRequest) error {
	if err := checkAdd(&req); err != nil {
		return err
	}
	text, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode the request for %s: %w", req.Name, err)
	}
	res, err := b.system.Query(`
		MATCH (p:ProgramSources {actor: $actor}) WHERE p.takes_adds
		MERGE (a:ServiceAdd {actor: $actor, name: $name})
		WITH a, coalesce(a.state, '') = 'waiting' AS waiting
		SET a.id = CASE WHEN waiting THEN a.id ELSE $id END,
			a.request = CASE WHEN waiting THEN a.request ELSE $request END,
			a.by = CASE WHEN waiting THEN a.by ELSE $by END,
			a.at = CASE WHEN waiting THEN a.at ELSE $at END,
			a.reason = CASE WHEN waiting THEN a.reason ELSE '' END,
			a.state = 'waiting'
		RETURN waiting`,
		map[string]any{"actor": actor, "name": req.Name, "id": newQuestionID(), "request": string(text), "by": by, "at": now()}, nil)
	if err != nil {
		return fmt.Errorf("ask %s to add %s: %w", actor, req.Name, err)
	}
	if !res.Next() {
		return refuse(Conflict, "%s cannot add services", actor)
	}
	if flag(res.Record(), "waiting") {
		return refuse(Conflict, "%s is already asked for", req.Name)
	}
	b.announcePause(actor) // wakes the program's job stream
	return nil
}

// CancelAdd withdraws a waiting request, or dismisses a refused one. An added
// or unknown one is left alone, without complaint: the program may have
// answered while the person was pressing.
func (b *Board) CancelAdd(actor, id string) error {
	res, err := b.system.Query(`MATCH (a:ServiceAdd {actor: $actor, id: $id}) WHERE a.state <> 'added' DELETE a`,
		map[string]any{"actor": actor, "id": id}, nil)
	if err != nil {
		return fmt.Errorf("cancel a request to %s: %w", actor, err)
	}
	if res.NodesDeleted() > 0 {
		b.announcePause(actor)
	}
	return nil
}

// sourceAdd reads a kept request's id and what was asked.
func sourceAdd(r *falkordb.Record) (SourceAdd, error) {
	a := SourceAdd{ID: str(r, "id")}
	if err := json.Unmarshal([]byte(str(r, "request")), &a.AddRequest); err != nil {
		return SourceAdd{}, fmt.Errorf("decode the request %s: %w", a.ID, err)
	}
	return a, nil
}

// SourceAdds is every request kept, by program, oldest first.
func (b *Board) SourceAdds() (map[string][]ServiceAdd, error) {
	res, err := b.system.ROQuery(`MATCH (a:ServiceAdd)
		RETURN a.actor AS actor, a.id AS id, a.request AS request, a.state AS state, a.reason AS reason, a.by AS by, a.at AS at
		ORDER BY a.at, a.id`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list the requests to add a service: %w", err)
	}
	out := map[string][]ServiceAdd{}
	for res.Next() {
		r := res.Record()
		a := ServiceAdd{State: str(r, "state"), Reason: str(r, "reason"), By: str(r, "by"), At: str(r, "at")}
		if a.SourceAdd, err = sourceAdd(r); err != nil {
			return nil, err
		}
		out[str(r, "actor")] = append(out[str(r, "actor")], a)
	}
	return out, nil
}

// sourceAdds is the requests waiting for the program, oldest first: the job
// stream compares lists byte for byte. None is an empty list, never nil, as
// its presence tells the program that adds are understood here.
func (b *Board) sourceAdds(actor string) ([]SourceAdd, error) {
	res, err := b.system.ROQuery(`MATCH (a:ServiceAdd {actor: $actor}) WHERE a.state = 'waiting'
		RETURN a.id AS id, a.request AS request ORDER BY a.at, a.id`, map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, fmt.Errorf("list the services %s is asked to add: %w", actor, err)
	}
	out := []SourceAdd{}
	for res.Next() {
		a, err := sourceAdd(res.Record())
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}
