package telegram

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func noToken(t *testing.T, what, text string) {
	t.Helper()
	for _, form := range []string{testToken, strings.ReplaceAll(testToken, ":", "%3A"), strings.SplitN(testToken, ":", 2)[1]} {
		if strings.Contains(text, form) {
			t.Fatalf("%s contains the token (%q): %s", what, form, text)
		}
	}
}

func TestTheTokenNeverReachesAnErrorOrTheLog(t *testing.T) {
	logged := capture(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close() // a dial error names the URL
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere"+r.URL.Path, http.StatusFound) // the target carries the token too
	}))
	defer redirect.Close()
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	}))
	defer hang.Close()
	echo := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(strings.ReplaceAll(body, "URL", r.URL.Path))) // a server that repeats the URL
		}))
	}
	e500, e400, junk := echo(500, "oops URL"), echo(400, `{"ok":false,"error_code":400,"description":"bad URL"}`), echo(200, "not json URL")
	defer e500.Close()
	defer e400.Close()
	defer junk.Close()

	for name, base := range map[string]string{
		"a closed server": closed.URL, "a redirect": redirect.URL, "a 500": e500.URL, "a 400 echoing the url": e400.URL,
		"a body that is not json": junk.URL, "a hanging server": hang.URL,
	} {
		t.Run(name, func(t *testing.T) {
			s := New(testConfig(), nil)
			s.base = base
			s.timeout = 100 * time.Millisecond
			err := s.call(context.Background(), "sendMessage", map[string]any{"chat_id": 1}, nil)
			if err == nil {
				t.Fatal("no error")
			}
			noToken(t, "the error", err.Error())
			s.logf("something failed: %v", err)
		})
	}
	noToken(t, "the log", logged.String())
}

func TestARedirectIsNotFollowed(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/stolen", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	s := New(testConfig(), nil)
	s.base = redirect.URL
	if err := s.call(context.Background(), "getMe", nil, nil); err == nil || hits != 0 {
		t.Fatalf("err %v, %d hits on the redirect's target", err, hits)
	}
}

func TestAnErrorFromTelegramCarriesItsCodeAndTheWaitItAsksFor(t *testing.T) {
	f := newFakeTelegram(t)
	f.failNext("sendMessage", reply{429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`})
	s := New(testConfig(), nil)
	s.base = f.srv.URL
	err := s.call(context.Background(), "sendMessage", obj{}, nil)
	e, ok := err.(*apiError)
	if !ok || e.Code != 429 || e.RetryAfter != 7 || !e.transient() {
		t.Fatalf("error %#v", err)
	}
	f.failNext("sendMessage", reply{400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`})
	if e, _ := s.call(context.Background(), "sendMessage", obj{}, nil).(*apiError); e == nil || e.Code != 400 || e.transient() {
		t.Fatalf("error %#v", e)
	}
}

func TestATokenAtTheCutOfALongDescriptionIsStillRemoved(t *testing.T) {
	far := strings.Repeat("x", 190)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":"%s%s"}`, far, testToken)
	}))
	defer srv.Close()
	s := New(Config{Token: testToken, UserID: 1}, nil)
	s.base = srv.URL
	err := s.call(context.Background(), "getMe", nil, nil)
	if err == nil || strings.Contains(err.Error(), testToken[:6]) {
		t.Fatalf("part of the token is in %v", err)
	}
}
