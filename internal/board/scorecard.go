package board

import (
	"encoding/json"
	"fmt"
	"time"
)

// The most characters a score's job and service, its model and its note may
// hold, and the most points one of risk, time and cost may count.
const (
	scoreNameMax   = 40
	scoreModelMax  = 200
	scoreNoteMax   = 200
	scorePointsMax = 9
)

// scoreRecent is how many of the latest tries a program judges a model on.
const scoreRecent = 10

// Score is one row of a program's scorecard: how one model from one service
// has done at one job. Text is kept as supplied.
type Score struct {
	Job          string `json:"job"`
	Source       string `json:"source"`
	Model        string `json:"model"`
	Usable       int    `json:"usable"`
	Tries        int    `json:"tries"`
	RecentUsable int    `json:"recent_usable"`
	RecentTries  int    `json:"recent_tries"`
	// AverageSeconds is 0 when no try was timed.
	AverageSeconds float64 `json:"average_seconds"`
	LastUsed       string  `json:"last_used"`
	// Group is where the program puts the model when it asks, and empty when
	// the scorecard does not choose for this job.
	Group string `json:"group"`
	// InUse is whether the program offers this model for this job now.
	InUse bool `json:"in_use"`

	// The rest is what the program's order says of the row, each optional.
	// Place is where the order puts a model in use, 1 first, one row to a
	// place in each job. Risk, Time and Cost are its points, all set or
	// none; they are shown and order nothing here. Note is why, in words.
	Place *int   `json:"place,omitempty"`
	Risk  *int   `json:"risk,omitempty"`
	Time  *int   `json:"time,omitempty"`
	Cost  *int   `json:"cost,omitempty"`
	Note  string `json:"note,omitempty"`
}

// ProgramScorecard is a program's latest scorecard and the actor whose token
// owns it, with the time the board received it.
type ProgramScorecard struct {
	Actor  string  `json:"actor"`
	Scores []Score `json:"scores"`
	SentAt string  `json:"sent_at"`
}

// ValidateScorecard checks a whole scorecard before it is written, naming the
// offending field in a refusal. No name in it is checked against anything the
// board knows.
func ValidateScorecard(scores []Score) error {
	seen := make(map[[3]string]bool, len(scores))
	type spot struct {
		job   string
		place int
	}
	taken := map[spot]bool{}
	for _, s := range scores {
		if err := validateScore(s); err != nil {
			return err
		}
		k := [3]string{s.Job, s.Source, s.Model}
		if seen[k] {
			return refuse(Invalid, "job %q, source %q and model %q are repeated in scores", s.Job, s.Source, s.Model)
		}
		seen[k] = true
		if s.Place != nil {
			at := spot{s.Job, *s.Place}
			if taken[at] {
				return refuse(Invalid, "place %d is given to two rows of job %q", at.place, at.job)
			}
			taken[at] = true
		}
	}
	return nil
}

func validateScore(s Score) error {
	if err := validateStaffText("job", s.Job, scoreNameMax); err != nil {
		return err
	}
	if err := validateStaffText("source", s.Source, scoreNameMax); err != nil {
		return err
	}
	if err := validateStaffText("model", s.Model, scoreModelMax); err != nil {
		return err
	}
	switch {
	case s.Tries < 0:
		return refuse(Invalid, "tries must be 0 or more")
	case s.Usable < 0 || s.Usable > s.Tries:
		return refuse(Invalid, "usable must be between 0 and tries")
	case s.RecentTries < 0 || s.RecentTries > scoreRecent || s.RecentTries > s.Tries:
		return refuse(Invalid, "recent_tries must be between 0 and %d, and no more than tries", scoreRecent)
	case s.RecentUsable < 0 || s.RecentUsable > s.RecentTries || s.RecentUsable > s.Usable:
		return refuse(Invalid, "recent_usable must be between 0 and recent_tries, and no more than usable")
	case s.AverageSeconds < 0:
		return refuse(Invalid, "average_seconds must be 0 or more")
	}
	if (s.LastUsed == "") != (s.Tries == 0) {
		return refuse(Invalid, "last_used must be empty exactly when tries is 0")
	}
	if s.LastUsed != "" {
		if _, err := time.Parse(time.RFC3339, s.LastUsed); err != nil {
			return refuse(Invalid, "last_used must be an RFC 3339 time")
		}
	}
	switch s.Group {
	case "ok", "unproven", "unreliable", "":
	default:
		return refuse(Invalid, "group must be ok, unproven, unreliable or empty")
	}
	return validatePlacing(s)
}

// validatePlacing checks the optional members of a row.
func validatePlacing(s Score) error {
	if s.Place != nil {
		if *s.Place < 1 {
			return refuse(Invalid, "place must be 1 or more")
		}
		if !s.InUse {
			return refuse(Invalid, "place is only for a row that is in_use")
		}
	}
	for _, p := range []struct {
		name string
		v    *int
	}{{"risk", s.Risk}, {"time", s.Time}, {"cost", s.Cost}} {
		switch {
		case p.v == nil:
			if s.Risk != nil || s.Time != nil || s.Cost != nil {
				return refuse(Invalid, "%s is missing: risk, time and cost are sent together or not at all", p.name)
			}
		case *p.v < 0 || *p.v > scorePointsMax:
			return refuse(Invalid, "%s must be between 0 and %d", p.name, scorePointsMax)
		}
	}
	if s.Note != "" {
		return validateStaffText("note", s.Note, scoreNoteMax)
	}
	return nil
}

// SetScorecard replaces an actor's whole scorecard in one query. The time sent
// is the board's clock at receipt.
func (b *Board) SetScorecard(actor string, scores []Score) error {
	if scores == nil {
		scores = []Score{}
	}
	text, err := json.Marshal(scores)
	if err != nil {
		return fmt.Errorf("encode scorecard: %w", err)
	}
	if _, err := b.system.Query(`
		MERGE (p:ProgramScorecard {actor: $actor})
		SET p.scores = $scores, p.sent_at = $sent_at`,
		map[string]any{"actor": actor, "scores": string(text), "sent_at": now()}, nil); err != nil {
		return fmt.Errorf("set scorecard for %s: %w", actor, err)
	}
	return nil
}

// ProgramScorecards lists every actor that sent a scorecard, including those
// with an empty one. The order of programs is unspecified.
func (b *Board) ProgramScorecards() ([]ProgramScorecard, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramScorecard) RETURN p.actor AS actor, p.scores AS scores, p.sent_at AS sent_at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list program scorecards: %w", err)
	}
	out := []ProgramScorecard{}
	for res.Next() {
		r := res.Record()
		p := ProgramScorecard{Actor: str(r, "actor"), SentAt: str(r, "sent_at")}
		if err := json.Unmarshal([]byte(str(r, "scores")), &p.Scores); err != nil {
			return nil, fmt.Errorf("decode scorecard for %s: %w", p.Actor, err)
		}
		out = append(out, p)
	}
	return out, nil
}
