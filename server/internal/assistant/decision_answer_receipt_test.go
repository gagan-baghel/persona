//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func askRyokanDecision(t *testing.T, s *Service, f *fakeHub, id string) {
	t.Helper()
	waitsForReview(t, s, f, id, "Three ryokan fit the dates.")
	reviewTask(t, s, id, ryokanDecision())
}

func recordedDecisionFixture(t *testing.T) (*Service, *fakeHub, Todo, *db.DB, acceptAsk) {
	t.Helper()
	database := todoTestDB(t)
	s, f, todo := newDecisionAnswerServiceOn(t, database)
	askRyokanDecision(t, s, f, todo.ID)
	a := askOf(s, todo.ID)
	if a == nil {
		t.Fatal("no decision ask")
	}
	return s, f, todo, database, *a
}

func decisionRowsForRound(t *testing.T, database *db.DB, id string, a acceptAsk) []db.TodoDecisionRow {
	t.Helper()
	rows, err := database.ListTodoDecisions(context.Background(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	askID := decisionReceiptKey(a.AskedAt)
	return slices.DeleteFunc(rows, func(row db.TodoDecisionRow) bool { return row.AskID != askID })
}

func assertDecisionRecorded(t *testing.T, s *Service, database *db.DB, todoID string, a acceptAsk) {
	t.Helper()
	rows := decisionRowsForRound(t, database, todoID, a)
	if len(rows) != 1 {
		t.Fatalf("round decisions: %+v", rows)
	}
	if got := askOf(s, todoID); got == nil || got.AcceptedAt.IsZero() || got.Answer == nil {
		t.Fatalf("ask receipt not settled: %+v", got)
	}
	if state := todoNow(s, todoID).Supervision.State; state == reviewNeedsUser {
		t.Fatalf("supervision still needs_user")
	}
	if listedAsk(t, s, todoID) != nil {
		t.Fatal("answered ask still listed")
	}
}

func TestRecordedDecisionRetryKeepsOriginalChoice(t *testing.T) {
	_, f, todo, database, a := recordedDecisionFixture(t)
	key := decisionReceiptKey(a.AskedAt)
	row := db.TodoDecisionRow{ID: "dec_first", TodoID: todo.ID, AskID: key, Question: a.Reason,
		Choice: a.Recommend, Source: db.DecisionManual, SourceMessage: key, CreatedAt: decisionNow()}
	if ok, err := database.InsertTodoDecision(t.Context(), row); err != nil || !ok {
		t.Fatalf("decision fixture: %v, %v", ok, err)
	}
	s := newServiceOn(t, f, database)
	s.replayPendingDecisionAnswers(t.Context(), 0)
	for _, body := range []string{`{"option":"Kaede"}`, `{"text":"Choose another hotel"}`} {
		rec := answerTodoAsk(s, todo.ID, key, body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "answer_recorded") || len(sentToAgent(f)) != 0 || askOf(s, todo.ID).Answer != nil {
			t.Fatalf("conflicting reply: HTTP %d, sends %q", rec.Code, sentToAgent(f))
		}
	}
	if rec := answerAsk(s, todo.ID, map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("matching retry: %d %s", rec.Code, rec.Body)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
	got, sends := askOf(s, todo.ID).Answer, sentToAgent(f)
	if got.Choice != row.Choice || got.Answer != row.Choice || len(sends) != 1 || sends[0] != got.RelayText || !strings.Contains(sends[0], row.Choice) {
		t.Fatalf("receipt %+v, sends %q", got, sends)
	}
}

func TestRecordedDecisionDeliverySuccess(t *testing.T) {
	s, f, todo, database, a := recordedDecisionFixture(t)
	if rec := answerAsk(s, todo.ID, map[string]string{}); rec.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
	if got := askOf(s, todo.ID).Answer; got.Delivery != decisionAnswerSent || got.FeedItemID == "" {
		t.Fatalf("delivery receipt: %+v", got)
	}
	if sends := len(sentToAgent(f)); sends != 1 {
		t.Fatalf("agent sends: %d, want 1", sends)
	}
}

func TestRecordedDecisionUnknownKeepsReceiptAndRetryIsIdempotent(t *testing.T) {
	s, f, todo, database, a := recordedDecisionFixture(t)
	failSends(f, context.DeadlineExceeded)
	rec := answerAsk(s, todo.ID, map[string]string{})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("unknown accept: %d %s", rec.Code, rec.Body)
	}
	var reply map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply["delivered"] != "pending" {
		t.Fatalf("pending reply: %s", rec.Body)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
	if got := askOf(s, todo.ID).Answer; got.Delivery != decisionAnswerPending {
		t.Fatalf("delivery receipt: %+v", got)
	}

	// A repeated click returns the same durable receipt and never inserts a second decision or starts another send.
	before := len(sentToAgent(f))
	again := answerAsk(s, todo.ID, map[string]string{})
	if again.Code != http.StatusAccepted {
		t.Fatalf("repeat accept: %d %s", again.Code, again.Body)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
	if sends := len(sentToAgent(f)); sends != before {
		t.Fatalf("repeat caused a send: %d -> %d", before, sends)
	}

	failSends(f, nil)
	f.answerNode(proto.MethodSessionEchoStatus, func(string, json.RawMessage) (any, error) {
		return proto.SessionEchoStatus{State: proto.EchoKnownUnseen}, nil
	})
	f.mu.Lock()
	f.hello.TodoAnswerDelivery = true // the hub settles the receipts of the writes answered pending (#25289)
	f.mu.Unlock()
	s.scheduleDecisionAnswer(todo.ID, a.AskedAt)
	waitFor(t, "recorded decision delivery", func() bool {
		got := askOf(s, todo.ID)
		return got != nil && got.Answer != nil && got.Answer.Delivery == decisionAnswerSent
	})
	waitFor(t, "the hub told how the answer went", func() bool { return len(answerDeliveriesTold(f)) > 0 })
	want := assistantwire.TodoAnswerDelivery{Ref: decisionAnswerSendKey(todo.ID, a.AskedAt), Delivered: "yes"}
	for _, told := range answerDeliveriesTold(f) {
		if told != want {
			t.Fatalf("told the hub %+v, want %+v", told, want)
		}
	}
	if sends := len(sentToAgent(f)); sends != before+1 {
		t.Fatalf("retry sends: %d -> %d", before, sends)
	}
	third := answerAsk(s, todo.ID, map[string]string{})
	if third.Code != http.StatusOK {
		t.Fatalf("sent replay: %d %s", third.Code, third.Body)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
}

func TestRecordedDecisionRecoveryAfterRestart(t *testing.T) {
	s, f, todo, database, a := recordedDecisionFixture(t)
	failSends(f, context.DeadlineExceeded)
	if rec := answerAsk(s, todo.ID, map[string]string{}); rec.Code != http.StatusAccepted {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	failSends(f, nil)
	restarted := newServiceOn(t, f, database)
	restarted.replayPendingDecisionAnswers(context.Background(), 2*decisionSweepEvery)
	waitFor(t, "restarted decision delivery", func() bool {
		got := askOf(restarted, todo.ID)
		return got != nil && got.Answer != nil && got.Answer.Delivery == decisionAnswerSent
	})
	assertDecisionRecorded(t, restarted, database, todo.ID, a)
	if told := answerDeliveriesTold(f); len(told) != 0 { // a hub whose hello does not take it is told nothing
		t.Fatalf("told an older hub %+v", told)
	}
}

// answerDeliveriesTold is what f was told of recorded answers' deliveries (todo.answer_delivery), in order.
func answerDeliveriesTold(f *fakeHub) []assistantwire.TodoAnswerDelivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []assistantwire.TodoAnswerDelivery
	for _, e := range f.told {
		var d assistantwire.TodoAnswerDelivery
		if e.event == assistantwire.EventTodoAnswerDelivery && json.Unmarshal(e.params, &d) == nil {
			out = append(out, d)
		}
	}
	return out
}

func TestRecordedFreeTextRecoveryStaysADirectOwnerMessage(t *testing.T) {
	s, f, todo, database, a := recordedDecisionFixture(t)
	text := "Use the smaller rollout and watch the error budget"
	round := viewRound(t, s, todo.ID, askDecisionPrefix)
	raw, _ := json.Marshal(map[string]string{"text": text})
	failSends(f, errors.New("temporary network break"))
	rec := answerTodoAsk(s, todo.ID, askDecisionPrefix+round, string(raw))
	if rec.Code != http.StatusOK {
		t.Fatalf("record text: %d %s", rec.Code, rec.Body)
	}
	if got := askOf(s, todo.ID).Answer; got == nil || got.Answer != "" || got.Delivery != decisionAnswerPending {
		t.Fatalf("free-text receipt: %+v", got)
	}
	failSends(f, nil)
	if err := s.deliverRecordedDecision(context.Background(), todo.ID, a.AskedAt); err != nil {
		t.Fatal(err)
	}
	assertDecisionRecorded(t, s, database, todo.ID, a)
	feedBody, rawBody := latestRoutedForTodo(t, s, todo.Origin, todo.ID)
	if feedBody.Text != text || feedBody.Relay != "" || feedBody.Answer != "" {
		t.Fatalf("retry changed the owner's words into a relay: %+v", feedBody)
	}
	if _, found := rawBody["relay"]; found {
		t.Fatalf("direct retry feed has relay marker: %v", rawBody)
	}
}

func TestRecordedRecoverySkipsASendAlreadyInFlight(t *testing.T) {
	s, f, todo, _, _ := recordedDecisionFixture(t)
	inFlight := make(chan struct{})
	release := make(chan struct{})
	f.mu.Lock()
	f.beforeSend = func() {
		close(inFlight)
		<-release
	}
	f.mu.Unlock()

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- answerAsk(s, todo.ID, map[string]string{}) }()
	<-inFlight
	// The periodic sweep must not be able to claim this round while its first send is still blocked.
	key := decisionAnswerSendKey(todo.ID, askOf(s, todo.ID).AskedAt)
	if s.beginDecisionAnswerSend(key) {
		s.endDecisionAnswerSend(key)
		close(release)
		t.Fatal("recovery could claim a round whose initial send is still in flight")
	}
	close(release)
	if rec := <-done; rec.Code != http.StatusOK {
		t.Fatalf("first send: %d %s", rec.Code, rec.Body)
	}
}

// A refusal by the Agent's computer that typed nothing is answered as that refusal, the answer kept (recorded), on the
// first answer and on its replay: never as pending, which the hub would tell the app as on its way (#25289).
func TestBlockedAsksRouteAnswerIsARecordedRefusal(t *testing.T) {
	s, f, todo, _, a := recordedDecisionFixture(t)
	failSends(f, &rpc.Error{Code: "dialog_open", Message: "a dialog is open"})
	asked := ownAsk{todo: todo.ID, kind: assistantwire.OwnerAskKindDecision, round: a.AskedAt.Format(timeKeyLayout)}
	for attempt := 0; attempt < 2; attempt++ {
		out := assistantwire.TodoAskAnswered{}
		err := s.answerDecision(context.Background(), asked, assistantwire.TodoAskAnswer{Option: "Ryokan Hanami"}, &out)
		if !errors.As(err, new(recordedRefusal)) || out.Delivered != "" {
			t.Fatalf("answer %d: %v, delivered %q; want a recorded refusal", attempt+1, err, out.Delivered)
		}
		rec := httptest.NewRecorder()
		s.writeAnswerError(rec, httptest.NewRequest("POST", "/", nil), todo.ID, err)
		var reply map[string]any
		if json.Unmarshal(rec.Body.Bytes(), &reply) != nil || rec.Code != http.StatusLocked || reply["code"] != "dialog_open" ||
			reply["delivered"] != "none" || reply["recorded"] != true {
			t.Fatalf("answer %d: %d %s", attempt+1, rec.Code, rec.Body)
		}
	}
	if got := askOf(s, todo.ID).Answer; got == nil || got.Delivery != decisionAnswerBlocked {
		t.Fatalf("the answer is not kept: %+v", got)
	}
}

func TestRecordedDecisionConfirmedWriteNeverRedelivers(t *testing.T) {
	st := &writeFailStore{DB: todoTestDB(t)}
	s, f, todo := newDecisionAnswerServiceOn(t, overrideDB(st.DB, st))
	askRyokanDecision(t, s, f, todo.ID)
	a := askOf(s, todo.ID)
	st.failRouted.Store(true)
	rec := answerTodoAsk(s, todo.ID, askDecisionPrefix+a.AskedAt.Format(timeKeyLayout), `{"text":"Ryokan Hanami, please"}`)
	var out assistantwire.TodoAskAnswered
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Delivered != "" {
		t.Fatalf("confirmed write: %d %s", rec.Code, rec.Body)
	}
	if got := askOf(s, todo.ID).Answer; got == nil || got.Delivery != decisionAnswerSent || got.NeedsReconcile {
		t.Fatalf("confirmed write left pending/reconcile: %+v", got)
	}
	if sends := len(sentToAgent(f)); sends != 1 {
		t.Fatalf("initial sends = %d, want 1", sends)
	}
	st.failRouted.Store(false)
	f.answerNode(proto.MethodSessionEchoStatus, func(string, json.RawMessage) (any, error) {
		return proto.SessionEchoStatus{State: proto.EchoKnownUnseen}, nil
	})
	if err := s.deliverRecordedDecision(context.Background(), todo.ID, a.AskedAt); err != nil {
		t.Fatal(err)
	}
	if sends := len(sentToAgent(f)); sends != 1 {
		t.Fatalf("recovery resent confirmed answer: %d sends", sends)
	}
	s.waitWorkEvents()
}

// releaseTodoAgent releases the one agent link task id has: taskAgents then resolves none of its agents, while the
// stored link stays in t.Agents (a released link is kept, the task's history).
func releaseTodoAgent(t *testing.T, s *Service, id string) {
	t.Helper()
	s.todos.mu.Lock()
	defer s.todos.mu.Unlock()
	cur, ok := s.todos.todos[id]
	if !ok || len(cur.Agents) != 1 {
		t.Fatalf("task %s's links: %+v", id, cur)
	}
	released := time.Now()
	cur.Agents[0].ReleasedAt = &released
	delete(s.todos.activeBySession, [2]string{cur.Agents[0].MachineID, cur.Agents[0].SessionID})
}

// A receipt may have reached the Agent and needs reconciling before another send. Its task's only agent was released
// meanwhile: t.Agents still names it, taskAgents no longer lists it. The echo then asked that released agent's
// session with the empty list its guard had just approved, and the index past the end of pickTaskAgent took the whole
// manager process down — a background goroutine, no recover (#27079). With no agent left to ask there is no answer
// either way, so the receipt stays pending, never a claim of delivery.
func TestRecordedDecisionEchoWithoutALiveAgentKeepsTheReceiptPending(t *testing.T) {
	s, f, todo, _, a := recordedDecisionFixture(t)
	// An answer whose transport result is in doubt: it may have reached the Agent, so it must reconcile first.
	failSends(f, &rpc.Error{Code: devicewire.CodeDeadline, Message: "the node did not answer in time"})
	if rec := answerAsk(s, todo.ID, map[string]string{}); rec.Code != http.StatusAccepted {
		t.Fatalf("uncertain accept: %d %s", rec.Code, rec.Body)
	}
	if got := askOf(s, todo.ID).Answer; got == nil || got.Delivery != decisionAnswerPending || !got.NeedsReconcile {
		t.Fatalf("receipt after an uncertain send: %+v", got)
	}
	sent := len(sentToAgent(f))

	releaseTodoAgent(t, s, todo.ID)
	if agents := s.taskAgents(context.Background(), todoNow(s, todo.ID)); len(agents) != 0 {
		t.Fatalf("the released agent is still resolved: %+v", agents)
	}
	if err := s.deliverRecordedDecision(context.Background(), todo.ID, a.AskedAt); err != nil {
		t.Fatalf("delivery with no agent to ask: %v", err)
	}
	if got := askOf(s, todo.ID).Answer; got == nil || got.Delivery != decisionAnswerPending || !got.NeedsReconcile {
		t.Fatalf("receipt after an unanswerable echo: %+v", got)
	}
	if got := len(sentToAgent(f)); got != sent {
		t.Fatalf("an unanswerable echo sent the answer anyway: %d -> %d sends", sent, got)
	}
}
