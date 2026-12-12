package typesensetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// holding is a fake Typesense that answers every request with status and body.
func holding(t *testing.T, status int, body string) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestOnlyTestCollectionsAcceptsAServerHoldingOnlyTestData(t *testing.T) {
	for _, body := range []string{`[]`, `[{"name":"test_keeper"},{"name":"test_0a1b_demo"}]`} {
		if err := onlyTestCollections(holding(t, http.StatusOK, body), "k"); err != nil {
			t.Errorf("%s refused: %v", body, err)
		}
	}
}

func TestOnlyTestCollectionsRefusesAServerHoldingABoardsIndex(t *testing.T) {
	err := onlyTestCollections(holding(t, http.StatusOK, `[{"name":"test_keeper"},{"name":"ws_demo"}]`), "k")
	if err == nil {
		t.Fatal("a server holding ws_demo was accepted")
	}
	if !strings.Contains(err.Error(), "make test") || strings.Contains(err.Error(), "ws_demo") {
		t.Fatalf("error %q should point to make test and not name the board", err)
	}
}

func TestOnlyTestCollectionsRefusesAServerItCannotList(t *testing.T) {
	for name, url := range map[string]string{
		"wrong key":   holding(t, http.StatusUnauthorized, `{"message":"Forbidden"}`),
		"not a list":  holding(t, http.StatusOK, `{}`),
		"unreachable": "http://127.0.0.1:1",
	} {
		if err := onlyTestCollections(url, "k"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
