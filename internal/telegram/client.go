package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// apiError is Telegram saying no, or something in the way saying it for it.
type apiError struct {
	Code int
	// Desc is Telegram's description, with the token cut out.
	Desc       string
	RetryAfter int
}

func (e *apiError) Error() string { return fmt.Sprintf("telegram answered %d: %q", e.Code, e.Desc) }

// transient says whether trying again later can help: Telegram is down or
// asks for a pause. Anything else it refuses (a bad request, a blocked bot)
// would be refused again.
func (e *apiError) transient() bool { return e.Code >= 500 || e.Code == http.StatusTooManyRequests }

// scrub cuts the bot token out of text, in the forms a URL or an error can
// give it.
func (s *Service) scrub(text string) string {
	for _, form := range []string{s.cfg.Token, url.PathEscape(s.cfg.Token), url.QueryEscape(s.cfg.Token)} {
		if form != "" {
			text = strings.ReplaceAll(text, form, "<token>")
		}
	}
	return text
}

// logf logs a line of the telegram package's. Anything that came from outside
// is passed quoted (%q), and an error from call already has the token cut out.
func (s *Service) logf(format string, args ...any) {
	log.Printf("telegram: "+format, args...)
}

// call is the one place a request is made to Telegram: method with in as its
// JSON body, and the result decoded into out when out is set. A refusal is an
// *apiError; any other error is the network's. Neither holds the token.
// Redirects are not followed.
func (s *Service) call(ctx context.Context, method string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return errors.New("cannot encode the request")
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/bot"+s.cfg.Token+"/"+method, body)
	if err != nil {
		return s.cleanError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return s.cleanError(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var reply struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &reply) != nil || resp.StatusCode != http.StatusOK || !reply.OK {
		e := &apiError{Code: resp.StatusCode, RetryAfter: reply.Parameters.RetryAfter}
		if reply.ErrorCode != 0 {
			e.Code = reply.ErrorCode
		}
		if reply.Description != "" {
			e.Desc = clip(s.scrub(reply.Description), 200) // scrubbed first: a cut token would not be found
		}
		return e
	}
	if out != nil {
		if err := json.Unmarshal(reply.Result, out); err != nil {
			return errors.New("telegram sent a result that cannot be read")
		}
	}
	return nil
}

// cleanError drops the URL net/http puts in its errors, and the token from
// whatever is left.
func (s *Service) cleanError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return errors.New(s.scrub(err.Error()))
}

// clip cuts text to at most n characters.
func clip(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return text
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), sub)
}
