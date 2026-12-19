package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// A plan handoff starts a new Agent on the same to-do while its owner decision is still the live round. The start
// transition must not invalidate that round: the answer is recorded and goes to the Agent that now does the work.
func TestDecisionAnswerSurvivesAgentHandoff(t *testing.T) {
	for _, option := range []string{"Wait for Monday", "Ship Friday"} { // own option and the recommendation's claim path
		t.Run(option, func(t *testing.T) {
			st, s, f, todo, asked, replacement, sentBefore := handoffDecisionTask(t)
			rec := answerDecisionOption(s, todo.ID, asked.AskedAt, option)
			if rec.Code != http.StatusOK {
				t.Fatalf("answer after handoff: %d %s", rec.Code, rec.Body.String())
			}
			rows, err := st.ListTodoDecisions(context.Background(), todo.ID, false)
			if err != nil || len(rows) != 1 || rows[0].Choice != option {
				t.Fatalf("answer not recorded on the to-do: %+v, %v", rows, err)
			}
			f.mu.Lock()
			var delivered []map[string]any
			for _, msg := range f.agentSent[sentBefore:] {
				if msg["session_id"] == replacement {
					delivered = append(delivered, msg)
				}
			}
			f.mu.Unlock()
			if len(delivered) != 1 || !strings.Contains(delivered[0]["text"].(string), option) {
				t.Fatalf("answer was not relayed to replacement %s: %+v", replacement, delivered)
			}
		})
	}
}

// handoffDecisionTask raises a decision and performs a real continues handoff, returning the replacement session.
func handoffDecisionTask(t *testing.T) (*db.DB, *Service, *fakeHub, Todo, acceptAsk, string, int) {
	t.Helper()
	st := todoTestDB(t)
	s, f, todos := newBatchDecisionEnvForStore(t, st)
	todo := todos[0]
	raiseDecision(t, s, f, todo, todos, releaseDecision())
	asked, ok := s.askCopy(todo.ID)
	if !ok || asked.AskedAt.IsZero() {
		t.Fatal("the decision ask did not open")
	}
	before, err := st.ReadTodoState(context.Background(), todo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.State.ExecutionState != "waiting_owner" || before.State.AskID == "" {
		t.Fatalf("decision was not persisted as the current owner ask: %+v", before.State)
	}
	sentBefore := len(f.agentSent)
	if _, err := s.toolTaskPlan(context.Background(), "conv1", continuesArgs(todo.ID)); err != nil {
		t.Fatalf("continues: %v", err)
	}
	replacement := waitReplacementAgent(t, s, todo.ID)
	f.mu.Lock()
	f.sessions["box"] = []proto.Session{{SessionID: replacement, MachineID: "box", Cwd: "/code/app", Agent: "claude",
		Status: proto.StatusIdle, State: proto.StateUnread, UpdatedAt: time.Now()}}
	f.mu.Unlock()
	after, err := st.ReadTodoState(context.Background(), todo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State.RunEpoch != before.State.RunEpoch+1 {
		t.Fatalf("handoff did not advance the run epoch: before %d after %d", before.State.RunEpoch, after.State.RunEpoch)
	}
	return st, s, f, todo, asked, replacement, sentBefore
}

func TestDecisionTextAnswerAfterHandoff(t *testing.T) {
	st, s, f, todo, asked, replacement, sentBefore := handoffDecisionTask(t)
	askID := projection.DecisionAskID(asked.AskedAt)
	body, _ := json.Marshal(map[string]string{"text": "Wait until Monday and then deploy"})
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todo.ID+"/asks/"+url.PathEscape(askID)+"/answer", strings.NewReader(string(body)))
	ownerAppHeaders(r)
	s.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("text answer after handoff: %d %s", rec.Code, rec.Body.String())
	}
	rows, err := st.ListTodoDecisions(context.Background(), todo.ID, false)
	if err != nil || len(rows) != 1 || rows[0].Choice != "Wait until Monday and then deploy" {
		t.Fatalf("text answer not recorded: %+v, %v", rows, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, msg := range f.agentSent[sentBefore:] {
		if msg["session_id"] == replacement && strings.Contains(msg["text"].(string), "Wait until Monday and then deploy") {
			return
		}
	}
	t.Fatalf("text answer did not reach %s", replacement)
}

// A genuinely superseded round is still refused, but the accept route answers like the asks route: 409 ask_stale with
// the current row, so the web card reconciles itself instead of showing a retryable delivery failure.
func TestStaleDecisionAcceptReturnsConflictWithRow(t *testing.T) {
	st := todoTestDB(t)
	s, f, todos := newBatchDecisionEnvForStore(t, st)
	todo := todos[0]
	raiseDecision(t, s, f, todo, todos, releaseDecision())
	asked, _ := s.askCopy(todo.ID)
	if _, _, err := s.updateSupervision(context.Background(), todo.ID, func(v *Supervision) bool {
		v.State = reviewRework
		v.Reviews = append(v.Reviews, TaskReview{At: time.Now().UTC(), Verdict: reviewRework, Note: "new work"})
		return true
	}); err != nil {
		t.Fatal(err)
	}
	s.supersedeDecision(context.Background(), todo.ID, "superseded by rework")

	rec := answerDecisionOption(s, todo.ID, asked.AskedAt, "Wait for Monday")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale answer: got %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "ask_stale" || body["delivered"] != "none" || body["todo"] == nil {
		t.Fatalf("stale conflict did not carry the current row: %s", rec.Body.String())
	}
}

// While a plan takeover is starting, its predecessor links are already released. A decision answer must wait for
// that start and then use the Agent it brought up, not start a successor or give up immediately.
func TestDecisionRelayWaitsForOngoingHandoff(t *testing.T) {
	st := todoTestDB(t)
	s, f, todos := newBatchDecisionEnvForStore(t, st)
	todo := todos[0]
	raiseDecision(t, s, f, todo, todos, releaseDecision())
	start := &taskStart{done: make(chan struct{})}
	s.tasks.mu.Lock()
	s.tasks.reusing[todo.ID] = true
	s.tasks.taking[todo.ID] = start
	s.tasks.mu.Unlock()
	replacement := proto.Session{MachineID: "box", SessionID: "s-handoff", Cwd: "/code/app", Agent: "claude"}
	result := make(chan error, 1)
	go func() {
		_, err := s.routeAfterStart(context.Background(), todo.Origin, todo.ID,
			"Wait for Monday", routedRelay, "Wait for Monday", nil, start)
		result <- err
	}()
	s.endTaskStart(todo.ID, start, replacement)
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("relay after the handoff start: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the relay did not resume after the handoff start")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.agentSent) == 0 || f.agentSent[len(f.agentSent)-1]["session_id"] != replacement.SessionID {
		t.Fatalf("the waiting relay did not reach %s: %+v", replacement.SessionID, f.agentSent)
	}
}

func answerDecisionOption(s *Service, id string, askedAt time.Time, option string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"asked_at": askedAt.UTC().Format(timeKeyLayout), "option": option})
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+id+"/accept", strings.NewReader(string(body)))
	ownerAppHeaders(r)
	s.ServeHTTP(rec, r)
	return rec
}

func waitReplacementAgent(t *testing.T, s *Service, id string) string {
	t.Helper()
	var replacement string
	waitFor(t, "the replacement Agent on "+id, func() bool {
		for _, a := range todoNow(s, id).Agents {
			if a.ReleasedAt == nil && a.SessionID != longAgent && a.SessionID != "" {
				replacement = a.SessionID
				return true
			}
		}
		return false
	})
	return replacement
}

// newBatchDecisionEnvForStore starts one supervised task on the caller's database.
func newBatchDecisionEnvForStore(t *testing.T, st *db.DB) (*Service, *fakeHub, []Todo) {
	t.Helper()
	s, f := newQuietServiceOn(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	f.judge = `{"verdict":"done","reason":"Ready for a decision."}`
	// The predecessor is stopped, as a continuation requires, and its session row is listed as stopped.
	f.setSessions("box", proto.Session{SessionID: longAgent, MachineID: "box", Cwd: "/code/app", Agent: "claude",
		Status: proto.StatusInterrupted, State: proto.StateUnread, UpdatedAt: time.Now()})
	args, _ := json.Marshal(map[string]any{"tasks": []map[string]any{{
		"title": "Handoff decision", "prompt": "Implement the handoff.", "machine": "box", "cwd": "/code/app",
		"readonly": true, "why": "The example project is here.", "done_when": []string{"Tests pass"}, "expect_minutes": 30,
	}}})
	if _, err := s.toolTaskPlan(context.Background(), "conv1", args); err != nil {
		t.Fatal(err)
	}
	var id string
	waitFor(t, "the first agent link", func() bool {
		s.todos.mu.RLock()
		defer s.todos.mu.RUnlock()
		for todoID, td := range s.todos.todos {
			if len(td.Agents) == 1 {
				id = todoID
				return true
			}
		}
		return false
	})
	return s, f, []Todo{todoNow(s, id)}
}
