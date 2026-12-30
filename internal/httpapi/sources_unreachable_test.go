package httpapi

import (
	"net/http"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A program may say a closed source can't be reached (S-194).

func TestProgramSourcesTakeAnOptionalUnreachable(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "cut-off-house"
	token := sourcesToken(t, tokens, program)

	cut := sourceWith("unreachable", true)
	cut["name"], cut["state"] = "cut", "closed"
	said := sourceWith("unreachable", false)
	said["name"] = "said"
	silent := sourceWith("name", "silent")
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, cut, said, silent)), http.StatusNoContent)

	got := readSources(t, b)[program].Sources
	for name, unreachable := range map[string]bool{"cut": true, "said": false, "silent": false} {
		if s := sourceByName(t, got, name); s.Unreachable != unreachable {
			t.Errorf("%s: unreachable = %v, want %v", name, s.Unreachable, unreachable)
		}
	}
}

func TestProgramSourcesRefuseABadUnreachable(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	token := sourcesToken(t, tokens, "strict-cut-house")
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, baseSource())), http.StatusNoContent)
	intact := sourcesSnapshot(t, b)

	standby := sourceWith("unreachable", true)
	standby["state"] = "standby"
	for name, body := range map[string]string{
		"open and unreachable":    sourcesJSON(t, sourceWith("unreachable", true)),
		"standby and unreachable": sourcesJSON(t, standby),
		"null":                    sourcesJSON(t, sourceWith("unreachable", nil)),
		"text":                    sourcesJSON(t, sourceWith("unreachable", "true")),
		"number":                  sourcesJSON(t, sourceWith("unreachable", 1)),
		"repeated": `{"sources":[{"name":"a","state":"closed","reason":"","free":true,"agents":[],"windows":[],` +
			`"unreachable":true,"unreachable":false}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, body), "unreachable")
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}
}
