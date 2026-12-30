package httpapi

import (
	"net/http"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A program may say a closed source refused it (S-203).

func TestProgramSourcesTakeAnOptionalRefused(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "turned-away-house"
	token := sourcesToken(t, tokens, program)

	no := sourceWith("refused", true)
	no["name"], no["state"] = "no", "closed"
	said := sourceWith("refused", false)
	said["name"] = "said"
	silent := sourceWith("name", "silent")
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, no, said, silent)), http.StatusNoContent)

	got := readSources(t, b)[program].Sources
	for name, refused := range map[string]bool{"no": true, "said": false, "silent": false} {
		if s := sourceByName(t, got, name); s.Refused != refused {
			t.Errorf("%s: refused = %v, want %v", name, s.Refused, refused)
		}
	}
}

func TestProgramSourcesRefuseABadRefused(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	token := sourcesToken(t, tokens, "strict-refused-house")
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, baseSource())), http.StatusNoContent)
	intact := sourcesSnapshot(t, b)

	standby := sourceWith("refused", true)
	standby["state"] = "standby"
	both := sourceWith("refused", true)
	both["state"], both["unreachable"] = "closed", true
	for name, body := range map[string]string{
		"open and refused":        sourcesJSON(t, sourceWith("refused", true)),
		"standby and refused":     sourcesJSON(t, standby),
		"refused and unreachable": sourcesJSON(t, both),
		"null":                    sourcesJSON(t, sourceWith("refused", nil)),
		"text":                    sourcesJSON(t, sourceWith("refused", "true")),
		"number":                  sourcesJSON(t, sourceWith("refused", 1)),
		"repeated": `{"sources":[{"name":"a","state":"closed","reason":"","free":true,"agents":[],"windows":[],` +
			`"refused":true,"refused":false}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, body), "refused")
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}
}
