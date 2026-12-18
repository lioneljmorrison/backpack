package board_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Fixtures are invented: a person called tester, programs prog-a and prog-b.

var pick = board.NewQuestion{Text: "Use a queue or a cron job?", Options: []string{"Queue", "Cron job"}}

func ask(t *testing.T, b *board.Board, who, id string, q board.NewQuestion) board.Story {
	t.Helper()
	s, err := b.AskQuestion("demo", who, id, q)
	if err != nil {
		t.Fatalf("ask on %s: %v", id, err)
	}
	return s
}

func option(i int) board.Answer { return board.Answer{Option: &i, Via: board.ViaPage} }

func TestAskingPutsABacklogStoryOnHoldWithTheQuestionAsTheReason(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Pick a scheduler")
	branch := "feature/x"
	if _, err := b.UpdateStory("demo", actor, s.ID, board.StoryPatch{Branch: &branch}); err != nil {
		t.Fatal(err)
	}
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	s = ask(t, b, "prog-a", s.ID, pick)
	if s.Status != board.OnHold || s.HeldFrom != board.Backlog || s.HoldReason != pick.Text {
		t.Fatalf("status %q from %q reason %q", s.Status, s.HeldFrom, s.HoldReason)
	}
	if !s.AutoBuild || s.Branch != branch || s.TakenBy != "" {
		t.Fatalf("mark %v branch %q holder %q: the mark and branch stay, the holder goes", s.AutoBuild, s.Branch, s.TakenBy)
	}
	q := s.Question
	if q == nil || q.State != board.QuestionOpen || q.Text != pick.Text || !slices.Equal(q.Options, pick.Options) ||
		q.AskedBy != "prog-a" || q.AskedAt == "" || q.ID == "" {
		t.Fatalf("question %+v", q)
	}
	log := readLog(t, b, s.ID)
	last := log[len(log)-1]
	if last.Kind != "status" || last.To != board.OnHold || last.Actor != "prog-a" || last.Reason != pick.Text {
		t.Fatalf("log entry %+v", last)
	}
	if len(got) != 1 || got[0] != (board.Change{Workspace: "demo", Kind: board.KindStory, ID: s.ID}) {
		t.Fatalf("changes %v", got)
	}
}

func TestAskingFromInProgressClearsTheHolderAndWhatItWasDoing(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Pick a scheduler")
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	waiting, activity := "a review", "waiting"
	if _, err := b.UpdateStory("demo", "prog-a", s.ID, board.StoryPatch{Activity: &activity, WaitingOn: &waiting}); err != nil {
		t.Fatal(err)
	}
	s = ask(t, b, "prog-a", s.ID, pick)
	if s.HeldFrom != board.InProgress || s.TakenBy != "" || s.Activity != "" || s.WaitingOn != "" || !s.AutoBuild {
		t.Fatalf("story %+v", s)
	}
}

func TestOnlyTheHolderOfATakenStoryMayAsk(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Taken")
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	_, err := b.AskQuestion("demo", "prog-b", s.ID, pick)
	wantKind(t, err, board.Conflict)
	_, err = b.AskQuestion("demo", actor, s.ID, pick)
	wantKind(t, err, board.Conflict)
	wantStatus(t, b, s.ID, board.InProgress)
	ask(t, b, "prog-a", s.ID, pick)
}

func TestAnyoneMayAskOnAStoryNoProgramHolds(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "Started by hand"})
	setStatus(t, b, s.ID, board.StatusChange{To: board.InProgress})
	ask(t, b, "prog-b", s.ID, pick)
}

func TestAQuestionIsAskedOnlyFromTheBacklogOrInProgress(t *testing.T) {
	b := newWorkspace(t)
	proposed := propose(t, b, board.NewStory{Title: "Proposed"})
	review := addStory(t, b, board.NewStory{Title: "In review"})
	walk(t, b, review.ID, board.InProgress, board.InReview)
	held := addStory(t, b, board.NewStory{Title: "Held"})
	setStatus(t, b, held.ID, board.StatusChange{To: board.OnHold, Reason: "later"})
	closed := addStory(t, b, board.NewStory{Title: "Closed"})
	setStatus(t, b, closed.ID, board.StatusChange{To: board.Closed, Reason: "no"})
	for _, id := range []string{proposed.ID, review.ID, held.ID, closed.ID} {
		before := readLog(t, b, id)
		_, err := b.AskQuestion("demo", actor, id, pick)
		wantKind(t, err, board.Conflict)
		if len(readLog(t, b, id)) != len(before) {
			t.Fatalf("%s: a refused question wrote a log entry", id)
		}
	}
	_, err := b.AskQuestion("demo", actor, "S-99", pick)
	wantKind(t, err, board.NotFound)
	_, err = b.AskQuestion("nowhere", actor, "S-1", pick)
	wantKind(t, err, board.NotFound)
}

func TestAQuestionNeedsTwoToEightShortOptionsAndPlainText(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	opts := func(n int) []string {
		var o []string
		for i := range n {
			o = append(o, string(rune('A'+i)))
		}
		return o
	}
	cases := map[string]board.NewQuestion{
		"no text":             {Text: "  ", Options: opts(2)},
		"one option":          {Text: "Q?", Options: opts(1)},
		"nine options":        {Text: "Q?", Options: opts(9)},
		"an empty option":     {Text: "Q?", Options: []string{"A", " "}},
		"a repeated option":   {Text: "Q?", Options: []string{"A", "A"}},
		"a long option":       {Text: "Q?", Options: []string{"A", strings.Repeat("x", 61)}},
		"a long question":     {Text: strings.Repeat("x", 1001), Options: opts(2)},
		"a multi-line option": {Text: "Q?", Options: []string{"A", "B\nC"}},
		"control characters":  {Text: "Q\x01?", Options: opts(2)},
		"invisible in option": {Text: "Q?", Options: []string{"A", "B\u200d"}},
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := b.AskQuestion("demo", actor, s.ID, q)
			wantKind(t, err, board.Invalid)
			wantStatus(t, b, s.ID, board.Backlog)
		})
	}
	// The limits themselves are allowed.
	ask(t, b, actor, s.ID, board.NewQuestion{Text: strings.Repeat("x", 1000), Options: slices.Concat(opts(7), []string{strings.Repeat("é", 60)})})
}

// payloadMsg returns the refusal's message so a test can pin which diagnostic
// won, or check that the payload was not echoed back.
func payloadMsg(t *testing.T, err error) string {
	t.Helper()
	var be *board.Error
	if !errors.As(err, &be) {
		t.Fatalf("error = %v, want a board error", err)
	}
	return be.Msg
}

func TestAQuestionIsNotASerialisedPayload(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	before := readLog(t, b, s.ID)
	opts := []string{"Yes", "No"}
	cases := map[string]string{
		"an object envelope":   `{"text":"Which scheduler?"}`,
		"an array":             `["Queue", "Cron"]`,
		"a padded envelope":    "\n  {\"text\":\"Which scheduler?\"}  \n",
		"an empty inner text":  `{"text":""}`,
		"an oversized payload": `{"text":"` + strings.Repeat("x", 1001) + `"}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := b.AskQuestion("demo", actor, s.ID, board.NewQuestion{Text: text, Options: opts})
			wantKind(t, err, board.Invalid)
			// Every one of these is refused as a payload: even the oversized
			// one is caught by the shape rule, not by the size rule.
			if msg := payloadMsg(t, err); strings.Contains(msg, "at most") {
				t.Fatalf("refused by the size rule, not the payload rule: %q", msg)
			}
		})
	}

	// A refusal leaves no trace: still in the backlog, the log unchanged, and
	// a repeated bad ask fails the same way.
	wantStatus(t, b, s.ID, board.Backlog)
	if len(readLog(t, b, s.ID)) != len(before) {
		t.Fatal("a refused question wrote a log entry")
	}
	_, err := b.AskQuestion("demo", actor, s.ID, board.NewQuestion{Text: `{"text":"Which scheduler?"}`, Options: opts})
	wantKind(t, err, board.Invalid)
	if len(readLog(t, b, s.ID)) != len(before) {
		t.Fatal("a repeated refused question wrote a log entry")
	}

	// The refusal never echoes the payload back.
	_, err = b.AskQuestion("demo", actor, s.ID, board.NewQuestion{Text: `{"secret":"leakcheck-9f3"}`, Options: opts})
	wantKind(t, err, board.Invalid)
	if msg := payloadMsg(t, err); strings.Contains(msg, "leakcheck-9f3") {
		t.Fatalf("the refusal leaked the payload: %q", msg)
	}

	// Prose is plain words: braces mid-text pass, and a question that starts
	// with a double quote (a JSON-string lookalike) is asked and stored. Each
	// on a fresh story, since asking one puts that story on hold.
	for _, text := range []string{
		`Which of {"a":1} {"b":2} do you prefer?`,
		`"Queue" or "Cron"?`,
	} {
		story := addStory(t, b, board.NewStory{Title: "A"})
		got := ask(t, b, actor, story.ID, board.NewQuestion{Text: text, Options: opts})
		if got.Question == nil || got.Question.Text != text {
			t.Fatalf("prose %q not stored: %+v", text, got.Question)
		}
	}
}

func TestAnsweringByOptionLogsTheDecisionAndReturnsTheStoryToTheBacklogMarked(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Pick a scheduler")
	branch := "feature/x"
	if _, err := b.UpdateStory("demo", actor, s.ID, board.StoryPatch{Branch: &branch}); err != nil {
		t.Fatal(err)
	}
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	s = ask(t, b, "prog-a", s.ID, pick)
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	s, err := b.AnswerQuestion("demo", "tester", s.ID, option(1))
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != board.Backlog || s.HeldFrom != "" || s.HoldReason != "" || !s.AutoBuild || s.Branch != branch || s.TakenBy != "" {
		t.Fatalf("story %+v", s)
	}
	q := s.Question
	if q == nil || q.State != board.QuestionAnswered || q.Answer != "Cron job" || q.AnsweredBy != "tester" || q.AnsweredAt == "" {
		t.Fatalf("question %+v", q)
	}
	log := readLog(t, b, s.ID)
	decision, status := log[len(log)-2], log[len(log)-1]
	if decision.Kind != "decision" || decision.Actor != "tester" || decision.Text != "Use a queue or a cron job? → Cron job" ||
		decision.Reason != "Answered on the story page" {
		t.Fatalf("decision %+v", decision)
	}
	if status.Kind != "status" || status.From != board.OnHold || status.To != board.Backlog || status.Actor != "tester" {
		t.Fatalf("status entry %+v", status)
	}
	if len(got) != 1 || got[0].ID != s.ID {
		t.Fatalf("changes %v", got)
	}
	// It is a job again for a program.
	jobs, err := b.Jobs("demo", "prog-a")
	if err != nil || len(jobs.Build) != 1 || jobs.Build[0].Story != s.ID {
		t.Fatalf("jobs %+v, %v", jobs, err)
	}
}

func TestAnsweringInFreeText(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	ask(t, b, actor, s.ID, pick)
	s, err := b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Text: "  Neither: use the platform's scheduler\nwith a retry.  ", Via: board.ViaAPI})
	if err != nil {
		t.Fatal(err)
	}
	if s.Question.Answer != "Neither: use the platform's scheduler\nwith a retry." {
		t.Fatalf("answer %q", s.Question.Answer)
	}
	log := readLog(t, b, s.ID)
	if d := log[len(log)-2]; d.Reason != "Answered over the API" || !strings.HasSuffix(d.Text, "→ Neither: use the platform's scheduler\nwith a retry.") {
		t.Fatalf("decision %+v", d)
	}
}

func TestAnAnswerIsAnOptionOrTextAndPlain(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	ask(t, b, actor, s.ID, pick)
	two, minus := 2, -1
	cases := map[string]board.Answer{
		"nothing":        {},
		"blank text":     {Text: "   "},
		"both":           {Option: new(int), Text: "x"},
		"option too big": {Option: &two},
		"negative":       {Option: &minus},
		"too long":       {Text: strings.Repeat("x", 1001)},
		"control":        {Text: "a\x00b"},
	}
	for name, a := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := b.AnswerQuestion("demo", actor, s.ID, a)
			wantKind(t, err, board.Invalid)
			wantStatus(t, b, s.ID, board.OnHold)
		})
	}
	_, err := b.AnswerQuestion("demo", actor, s.ID, board.Answer{Text: strings.Repeat("é", 1000)})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAQuestionIsAnsweredOnce(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	ask(t, b, actor, s.ID, pick)
	if _, err := b.AnswerQuestion("demo", actor, s.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	before := len(readLog(t, b, s.ID))
	_, err := b.AnswerQuestion("demo", actor, s.ID, option(1))
	wantKind(t, err, board.Conflict)
	if len(readLog(t, b, s.ID)) != before {
		t.Fatal("the second answer wrote a log entry")
	}
	if got := wantStatus(t, b, s.ID, board.Backlog); got.Question.Answer != "Queue" {
		t.Fatalf("answer changed to %q", got.Question.Answer)
	}
}

func TestAnsweringAStoryWithNoQuestionOrNoStoryIsRefused(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	_, err := b.AnswerQuestion("demo", actor, s.ID, option(0))
	wantKind(t, err, board.Conflict)
	_, err = b.AnswerQuestion("demo", actor, "S-99", option(0))
	wantKind(t, err, board.NotFound)
	_, err = b.AnswerQuestion("nowhere", actor, s.ID, option(0))
	wantKind(t, err, board.NotFound)
}

func TestAnAnswerNamingAnotherQuestionIsRefused(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	first := ask(t, b, actor, s.ID, pick).Question.ID
	if _, err := b.AnswerQuestion("demo", actor, s.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	second := ask(t, b, actor, s.ID, board.NewQuestion{Text: "Again?", Options: []string{"Yes", "No"}})
	if second.Question.ID == first || second.Question.State != board.QuestionOpen || second.Question.Answer != "" {
		t.Fatalf("second question %+v after %q", second.Question, first)
	}
	stale := option(0)
	stale.Question = first
	_, err := b.AnswerQuestion("demo", actor, s.ID, stale)
	wantKind(t, err, board.Conflict)
	wantStatus(t, b, s.ID, board.OnHold)
	right := option(1)
	right.Question = second.Question.ID
	if got, err := b.AnswerQuestion("demo", actor, s.ID, right); err != nil || got.Question.Answer != "No" {
		t.Fatalf("answer %+v, %v", got.Question, err)
	}
}

func TestTwoAnswersAtOnceLetOneWin(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	ask(t, b, actor, s.ID, pick)
	results := make(chan error, 2)
	for i := range 2 {
		go func() {
			_, err := b.AnswerQuestion("demo", actor, s.ID, option(i))
			results <- err
		}()
	}
	wins := 0
	for range 2 {
		if err := <-results; err == nil {
			wins++
		} else {
			wantKind(t, err, board.Conflict)
		}
	}
	if wins != 1 {
		t.Fatalf("%d answers went through", wins)
	}
	decisions := 0
	for _, e := range readLog(t, b, s.ID) {
		if e.Kind == "decision" {
			decisions++
		}
	}
	if decisions != 1 {
		t.Fatalf("%d decisions logged", decisions)
	}
}

func TestAPersonMovingAStoryOutOfHoldWithdrawsItsOpenQuestion(t *testing.T) {
	for _, c := range []struct {
		name string
		from string
		to   board.StatusChange
	}{
		{"resuming to the backlog", board.Backlog, board.StatusChange{To: board.Backlog}},
		{"resuming to in progress", board.InProgress, board.StatusChange{To: board.InProgress}},
		{"closing", board.Backlog, board.StatusChange{To: board.Closed, Reason: "not needed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newWorkspace(t)
			s := marked(t, b, "A")
			if c.from == board.InProgress {
				setStatus(t, b, s.ID, board.StatusChange{To: board.InProgress})
			}
			q := ask(t, b, actor, s.ID, pick).Question
			got := setStatus(t, b, s.ID, c.to)
			if got.Question == nil || got.Question.State != board.QuestionWithdrawn || got.Question.ID != q.ID {
				t.Fatalf("question %+v", got.Question)
			}
			log := readLog(t, b, s.ID)
			if n := log[len(log)-1]; n.Kind != "note" || !strings.Contains(n.Text, "withdrawn") {
				t.Fatalf("last entry %+v", n)
			}
			_, err := b.AnswerQuestion("demo", actor, s.ID, option(0))
			wantKind(t, err, board.Conflict)
			if after := wantStatus(t, b, s.ID, c.to.To); after.Question.State != board.QuestionWithdrawn {
				t.Fatalf("question %+v", after.Question)
			}
		})
	}
}

func TestOrdinaryHoldAndResumeStillWorkAroundQuestions(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "A")
	// No question: hold and resume change nothing about questions.
	setStatus(t, b, s.ID, board.StatusChange{To: board.OnHold, Reason: "waiting"})
	got := setStatus(t, b, s.ID, board.StatusChange{To: board.Backlog})
	if got.Question != nil || !got.AutoBuild {
		t.Fatalf("story %+v", got)
	}
	// A question, answered; a later hold and resume leave the answer as it was.
	ask(t, b, actor, s.ID, pick)
	if _, err := b.AnswerQuestion("demo", actor, s.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	setStatus(t, b, s.ID, board.StatusChange{To: board.OnHold, Reason: "waiting"})
	got = setStatus(t, b, s.ID, board.StatusChange{To: board.Backlog})
	if got.Question.State != board.QuestionAnswered || got.Question.Answer != "Queue" {
		t.Fatalf("question %+v", got.Question)
	}
	// A hold that is not a question cannot be answered.
	setStatus(t, b, s.ID, board.StatusChange{To: board.OnHold, Reason: "waiting"})
	_, err := b.AnswerQuestion("demo", actor, s.ID, option(0))
	wantKind(t, err, board.Conflict)
}

func TestWhereListsOpenQuestionsFirstAmongWhatWaitsOnAPerson(t *testing.T) {
	b := newWorkspace(t)
	asked := addStory(t, b, board.NewStory{Title: "Needs a decision"})
	plain := addStory(t, b, board.NewStory{Title: "Plain hold"})
	answered := addStory(t, b, board.NewStory{Title: "Answered already"})
	propose(t, b, board.NewStory{Title: "Awaiting approval"})
	setStatus(t, b, plain.ID, board.StatusChange{To: board.OnHold, Reason: "later"})
	ask(t, b, actor, answered.ID, pick)
	if _, err := b.AnswerQuestion("demo", actor, answered.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	ask(t, b, actor, asked.ID, pick)

	w, err := b.Where("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Questions) != 1 || w.Questions[0].ID != asked.ID {
		t.Fatalf("questions %+v", w.Questions)
	}
	if len(w.OnHold) != 1 || w.OnHold[0].ID != plain.ID {
		t.Fatalf("on hold %+v: a story with an open question is listed under questions only", w.OnHold)
	}
	text := w.Text()
	i, j, k := strings.Index(text, "Questions for a person"), strings.Index(text, "On hold"), strings.Index(text, "Waiting for approval")
	if i < 0 || j < 0 || k < 0 || !(i < j && i < k) {
		t.Fatalf("text:\n%s", text)
	}
	for _, want := range []string{asked.ID + " Needs a decision", pick.Text, "Queue / Cron job"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
}

func TestWhereIsAsBeforeWithNoQuestions(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "A"})
	w, err := b.Where("demo")
	if err != nil || w.Questions == nil || len(w.Questions) != 0 || strings.Contains(w.Text(), "Questions") {
		t.Fatalf("where %+v, %v\n%s", w, err, w.Text())
	}
}

func TestQuestionsAreFoundByIDAndByMessageAndSentOnce(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "A"})
	other := addStory(t, b, board.NewStory{Title: "B"})
	ask(t, b, actor, other.ID, pick)
	q := ask(t, b, actor, s.ID, pick).Question

	pending, err := b.PendingQuestions()
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending %v, %v", pending, err)
	}
	if err := b.SetQuestionMessage("demo", s.ID, q.ID, 4711); err != nil {
		t.Fatal(err)
	}
	if got := wantStatus(t, b, s.ID, board.OnHold); got.Question.MessageID != 4711 {
		t.Fatalf("message %d", got.Question.MessageID)
	}
	if err := b.SetQuestionMessage("demo", s.ID, "stale", 1); err != nil {
		t.Fatalf("a stale id is ignored, not an error: %v", err)
	}
	if got := wantStatus(t, b, s.ID, board.OnHold); got.Question.MessageID != 4711 {
		t.Fatalf("a stale id changed the message to %d", got.Question.MessageID)
	}
	if pending, _ = b.PendingQuestions(); len(pending) != 1 || pending[0].ID != other.ID {
		t.Fatalf("pending %v: a sent open question is not pending", pending)
	}
	for name, find := range map[string]func() (board.Change, error){
		"id":      func() (board.Change, error) { return b.FindQuestion(q.ID, 0) },
		"message": func() (board.Change, error) { return b.FindQuestion("", 4711) },
	} {
		if c, err := find(); err != nil || c != (board.Change{Workspace: "demo", Kind: board.KindStory, ID: s.ID}) {
			t.Fatalf("by %s: %v, %v", name, c, err)
		}
	}
	_, err = b.FindQuestion("nope", 0)
	wantKind(t, err, board.NotFound)
	_, err = b.FindQuestion("", 1)
	wantKind(t, err, board.NotFound)
	_, err = b.FindQuestion("", 0)
	wantKind(t, err, board.NotFound)

	// Answered, a sent question is pending until its message shows that.
	if _, err := b.AnswerQuestion("demo", actor, s.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	if pending, _ = b.PendingQuestions(); len(pending) != 2 {
		t.Fatalf("pending %v", pending)
	}
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })
	if err := b.SetQuestionShownClosed("demo", s.ID, q.ID); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("bookkeeping announced %v", got)
	}
	if pending, _ = b.PendingQuestions(); len(pending) != 1 || pending[0].ID != other.ID {
		t.Fatalf("pending %v", pending)
	}
	// An answered question that was never sent is not pending.
	if _, err := b.AnswerQuestion("demo", actor, other.ID, option(0)); err != nil {
		t.Fatal(err)
	}
	if pending, _ = b.PendingQuestions(); len(pending) != 0 {
		t.Fatalf("pending %v", pending)
	}
}
