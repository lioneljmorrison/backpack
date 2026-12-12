package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/health"
)

func serverWith(t *testing.T, opts ...Option) http.Handler {
	t.Helper()
	b := newBoardOnly(t)
	tester := func(string) (string, bool, error) { return "tester", true, nil }
	return New(map[string]health.Check{}, tester, b, nil, nil, nil, opts...)
}

func TestTheTelegramRouteIsNotThereWhenTelegramIsOff(t *testing.T) {
	h := serverWith(t)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/telegram", strings.NewReader("{}")))
	if w.Code != http.StatusNotFound {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestTheTelegramRouteReachesItsHandlerWithNoBearerToken(t *testing.T) {
	var reached bool
	strict := New(map[string]health.Check{}, func(string) (string, bool, error) { return "", false, nil },
		newBoardOnly(t), nil, nil, nil, WithTelegram(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.WriteHeader(http.StatusNoContent)
		})))
	w := httptest.NewRecorder()
	strict.ServeHTTP(w, httptest.NewRequest("POST", "/v1/telegram", strings.NewReader("{}")))
	if w.Code != http.StatusNoContent || !reached {
		t.Fatalf("%d, reached %v", w.Code, reached)
	}
	// The same server still wants a token everywhere else.
	w = httptest.NewRecorder()
	strict.ServeHTTP(w, httptest.NewRequest("POST", "/v1/workspaces/demo/stories", strings.NewReader("{}")))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("another route: %d", w.Code)
	}
}
