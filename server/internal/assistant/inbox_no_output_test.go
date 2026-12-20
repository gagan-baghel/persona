//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func inboxRetryEvent(todo, key string) superviseSignal {
	return superviseSignal{Todo: todo, Kind: sigInbox, Key: key, Inbox: &prompts.SuperviseInbox{
		Item: "github:pr12", Title: "Review", Sender: "reviewer", Preview: "Please fix the interleaved batch.",
		Count: 1, URL: linkedPRURL + "#discussion_r123",
	}}
}

func inboxRetryService(t *testing.T, st Store) (*Service, *fakeHub, Todo) {
	t.Helper()
	s, f := newQuietServiceOn(t, st)
	f.inbox = newFakeInbox()
	turnInboxSignalsOn(t, s)
	s.superviseTimes.gather = time.Hour
	todo := startedTask(t, s, f)
	s.setTaskStage(context.Background(), todo.ID, "review", linkedPRURL)
	f.setSessions("box", turnRow(proto.StatusIdle, 1, ""))
	return s, f, todo
}

func inboxRetryTurn(s *Service, f *fakeHub, turn, prompt, answer string, rev int64, extra ...proto.Item) {
	ctx := context.Background()
	page := turnPage(turn, answer, true)
	page[0].Text = prompt
	end := page[len(page)-1]
	page = append(page[:len(page)-1], extra...)
	page = append(page, end)
	f.setItems(page...)
	f.setSessions("box", turnRow(proto.StatusWorking, rev, ""))
	s.taskWorking(ctx, "box", "s1", startRow{})
	f.setSessions("box", turnRow(proto.StatusDone, rev+1, answer))
	s.taskTurnSettled(ctx, "box", "s1")
}

func unhandledInboxSignals(s *Service) []superviseSignal {
	s.supervise.mu.Lock()
	defer s.supervise.mu.Unlock()
	var out []superviseSignal
	for _, g := range s.supervise.pending {
		if g.Kind == sigInbox && strings.Contains(g.Detail, "unhandled") {
			out = append(out, g)
		}
	}
	return out
}

func TestInboxNoOutputRetriesOnceThenNamesUnhandledEvent(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	before := len(sent)

	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("empty external turn: sends = %d, want %d (one redelivery)", got, before+1)
	}
	if got := unhandledInboxSignals(s); len(got) != 0 {
		t.Fatalf("escalated before the retry ended: %+v", got)
	}
	// A duplicate end, including a stale working edge, cannot spend the retry twice.
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	if got := len(sentToAgent(f)); got != before+1 || len(unhandledInboxSignals(s)) != 0 {
		t.Fatalf("duplicate end retried or escalated: sends=%d", got)
	}

	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("a third delivery was made: sends=%d", got)
	}
	signals := unhandledInboxSignals(s)
	if len(signals) != 1 {
		t.Fatalf("want one unhandled-event signal, got %+v", signals)
	}
	g := signals[0]
	if g.immediate() || g.Inbox == nil || g.Inbox.URL != linkedPRURL+"#discussion_r123" ||
		g.Inbox.Sender != "reviewer" || g.Inbox.ToAgent == "sent" {
		t.Fatalf("lost source or raised urgency on the failure signal: %+v", g)
	}
	s.superviseTimes.gather = time.Nanosecond
	s.sendDigest(context.Background())
	waitFor(t, "the source-bearing failure notice", func() bool { return len(f.notices()) > 0 })
	notice := strings.Join(f.notices(), "\n")
	for _, want := range []string{"unhandled", "review-1", "reviewer", linkedPRURL + "#discussion_r123"} {
		if !strings.Contains(notice, want) {
			t.Errorf("supervisor notice lacks %q: %s", want, notice)
		}
	}
	if todoNow(s, todo.ID).DoneAt != nil {
		t.Fatal("an empty external turn completed the task")
	}
}

func TestInboxNoOutputDoesNotRetryUnrelatedOwnerInput(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	inboxRetryTurn(s, f, "owner-stop", "Stop now; do not reply.", "", 10)
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("owner's silent stop was retried: sends=%d, want %d", got, before)
	}
	inboxRetryTurn(s, f, "owner-quotes-event", prompt+"\nStop now; do not reply.", "", 20)
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("owner's quoted event was mistaken for an external delivery: sends=%d", got)
	}
	// The unrelated turn must not acknowledge the event that is still pending.
	inboxRetryTurn(s, f, "external-empty", prompt, "", 30)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("unrelated input consumed the event: sends=%d, want %d", got, before+1)
	}
}

func TestInboxNoOutputSuccessfulTurnAcknowledgesOnlyItsEvent(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	first := sentToAgent(f)
	prompt1 := first[len(first)-1]
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-2"))
	sent := sentToAgent(f)
	prompt2, before := sent[len(sent)-1], len(sent)
	if prompt1 == prompt2 {
		t.Fatal("distinct source events have indistinguishable dispatch prompts")
	}
	inboxRetryTurn(s, f, "answered", prompt1, "I read the review and am fixing it.", 10)
	inboxRetryTurn(s, f, "second-empty", prompt2, "", 20)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("one answer acknowledged another event: sends=%d, want %d", got, before+1)
	}
	// Replaying the successful event cannot resurrect its retry.
	inboxRetryTurn(s, f, "answered-again", prompt1, "", 30)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("an acknowledged event was retried: sends=%d", got)
	}
}

func TestInboxNoOutputFailedRedeliveryNamesEvent(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	f.mu.Lock()
	f.failSend = errors.New("node refused redelivery")
	f.mu.Unlock()
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	signals := unhandledInboxSignals(s)
	if len(signals) != 1 || signals[0].Inbox.URL != linkedPRURL+"#discussion_r123" ||
		!strings.Contains(signals[0].Detail, "node refused redelivery") {
		t.Fatalf("redelivery failure lost its event: %+v", signals)
	}
	if got := len(sentToAgent(f)); got > before+1 {
		t.Fatalf("more than one redelivery was attempted: %d", got-before)
	}
}

func TestInboxNoOutputRedeliveryFeedFailureWaitsForActualTurn(t *testing.T) {
	for _, answer := range []string{"I read the review and am fixing it.", ""} {
		name := "answered"
		if answer == "" {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var failFeed atomic.Bool
			var feedFailures atomic.Int32
			base := repositorystore.New(todoTestDB(t))
			st := &storeOver{Store: base, appendFeed: func(ctx context.Context, row db.FeedRow) error {
				if failFeed.Load() && row.Kind == feedRouted {
					feedFailures.Add(1)
					return errors.New("routed feed unavailable")
				}
				return base.AppendFeed(ctx, row)
			}}
			s, f, todo := inboxRetryService(t, st)
			g := inboxRetryEvent(todo.ID, "review-1")
			s.inboxToAgent(ctx, g)
			sent := sentToAgent(f)
			prompt, before := sent[len(sent)-1], len(sent)
			id := namedClientID("task inbox\n" + todo.ID + "\n" + g.Key)
			failFeed.Store(true)
			inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
			if got := len(sentToAgent(f)); got != before+1 || feedFailures.Load() != 1 {
				t.Fatalf("redelivery not accepted before the feed failed: sends=%d, feed failures=%d",
					got, feedFailures.Load())
			}
			if got := unhandledInboxSignals(s); len(got) != 0 {
				t.Fatalf("accepted redelivery was reported as failed before its turn ended: %+v", got)
			}
			// Reload the pending event to check the persisted outcome, not just a queued notice.
			s.tasks.turns.mu.Lock()
			s.tasks.turns.loaded = false
			s.tasks.turns.mu.Unlock()
			s.superviseWatch(ctx, time.Now())
			var ledger struct {
				Events map[string]struct {
					Retried bool   `json:"retried"`
					Failure string `json:"failure"`
				} `json:"inbox_events"`
			}
			if _, err := st.Setting(ctx, taskTurnsKey, &ledger); err != nil {
				t.Fatal(err)
			}
			event, pending := ledger.Events[id]
			if !pending || !event.Retried || event.Failure != "" || len(unhandledInboxSignals(s)) != 0 {
				t.Fatal("feed failure discarded the event or persisted a false delivery failure")
			}
			inboxRetryTurn(s, f, "retry-result", prompt, answer, 20)
			if got := len(sentToAgent(f)); got != before+1 {
				t.Fatalf("feed failure spent another retry: sends=%d, want %d", got, before+1)
			}
			signals := unhandledInboxSignals(s)
			if answer != "" {
				ledger.Events = nil
				if _, err := st.Setting(ctx, taskTurnsKey, &ledger); err != nil {
					t.Fatal(err)
				}
				if len(signals) != 0 || len(ledger.Events) != 0 {
					t.Fatalf("the retry's answer did not acknowledge its event: %+v", signals)
				}
			} else if len(signals) != 1 || signals[0].Inbox.URL != g.Inbox.URL ||
				signals[0].Inbox.Sender != g.Inbox.Sender ||
				!strings.Contains(signals[0].Detail, "produced no output") {
				t.Fatalf("the retry's empty result did not name the unhandled event: %+v", signals)
			}
		})
	}
}

func TestInboxNoOutputRetryBudgetSurvivesLedgerReload(t *testing.T) {
	s, f, todo := inboxRetryService(t, todoTestDB(t))
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	// Force the next completion to read its provenance and attempt from Postgres.
	s.tasks.turns.mu.Lock()
	s.tasks.turns.loaded = false
	s.tasks.turns.mu.Unlock()
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	if got := len(sentToAgent(f)); got != before+1 || len(unhandledInboxSignals(s)) != 1 {
		t.Fatalf("reload forgot the retry budget: sends=%d, failures=%d", got, len(unhandledInboxSignals(s)))
	}
}

func TestInboxNoOutputExplicitStopDoesNotAcknowledgeEvent(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	inboxRetryTurn(s, f, "stopped", prompt, "", 10,
		proto.Item{Kind: proto.KindNotice, Role: "system", Text: userStoppedNotice})
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("explicit stop was retried: sends=%d", got)
	}
	inboxRetryTurn(s, f, "resumed-empty", prompt, "", 20)
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("explicit stop acknowledged an unhandled event: sends=%d", got)
	}
}

func TestInboxNoOutputFailuresRemainDistinctAndRecoverable(t *testing.T) {
	s, f, todo := inboxRetryService(t, todoTestDB(t))
	for i, key := range []string{"review-1", "review-2"} {
		s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, key))
		sent := sentToAgent(f)
		prompt := sent[len(sent)-1]
		inboxRetryTurn(s, f, key+"-empty-1", prompt, "", int64(i*20+10))
		inboxRetryTurn(s, f, key+"-empty-2", prompt, "", int64(i*20+20))
	}
	if got := unhandledInboxSignals(s); len(got) != 2 {
		t.Fatalf("one unhandled source absorbed another: %+v", got)
	}
	s.supervise.mu.Lock()
	clear(s.supervise.pending)
	s.supervise.mu.Unlock()
	s.tasks.turns.mu.Lock()
	s.tasks.turns.loaded = false
	s.tasks.turns.mu.Unlock()
	s.superviseWatch(context.Background(), time.Now())
	if got := unhandledInboxSignals(s); len(got) != 2 {
		t.Fatalf("reload lost the source-bearing failures: %+v", got)
	}
}

func TestInboxNoOutputModelErrorStillRetries(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	page := turnPage("api-error", "", true)
	page[0].Text = prompt
	f.setItems(page...)
	f.setSessions("box", turnRow(proto.StatusWorking, 10, ""))
	s.taskWorking(context.Background(), "box", "s1", startRow{})
	row := turnRow(proto.StatusDone, 11, "")
	row.TurnError = "API Error: upstream returned no output"
	f.setSessions("box", row)
	s.taskTurnSettled(context.Background(), "box", "s1")
	if got := len(sentToAgent(f)); got != before+1 {
		t.Fatalf("an empty API-error turn was not redelivered once: sends=%d", got)
	}
}

func TestInboxNoOutputDuplicateDispatchDoesNotResend(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	g := inboxRetryEvent(todo.ID, "review-1")
	s.inboxToAgent(context.Background(), g)
	before := len(sentToAgent(f))
	s.inboxToAgent(context.Background(), g)
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("duplicate source was delivered again: sends=%d, want %d", got, before)
	}
}

func TestInboxNoOutputRetryLeavesAPRTheTaskMadeAReference(t *testing.T) {
	store := repositorystore.New(todoTestDB(t))
	s, f, todo := inboxRetryService(t, store)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	linkPRs(t, store, todo.ID, repository.LinkRoleReference, linkedPRURL)
	if inboxRetryTurn(s, f, "empty-1", sent[len(sent)-1], "", 10); len(sentToAgent(f)) != len(sent) {
		t.Fatalf("an empty turn was redelivered after the task made its PR a reference: sends=%d, want %d", len(sentToAgent(f)), len(sent))
	}
}

func TestInboxNoOutputRetryRespectsAnOwnerWait(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	page := turnPage("empty-owner-wait", "", true)
	page[0].Text = prompt
	f.setItems(page...)
	f.setSessions("box", turnRow(proto.StatusWorking, 10, ""))
	s.taskWorking(context.Background(), "box", "s1", startRow{})
	if _, _, err := s.updateSupervision(context.Background(), todo.ID, func(v *Supervision) bool {
		v.State = reviewNeedsUser
		return true
	}); err != nil {
		t.Fatal(err)
	}
	f.setSessions("box", turnRow(proto.StatusDone, 11, ""))
	s.taskTurnSettled(context.Background(), "box", "s1")
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("automatic retry bypassed an owner wait: sends=%d, want %d", got, before)
	}
}

func TestInboxNoOutputPersistenceFailureStillNamesEvent(t *testing.T) {
	var fail atomic.Bool
	base := repositorystore.New(todoTestDB(t))
	st := &storeOver{Store: base, putSetting: func(ctx context.Context, key string, value any) error {
		if fail.Load() && key == taskTurnsKey {
			return errors.New("retry ledger unavailable")
		}
		return base.PutSetting(ctx, key, value)
	}}
	s, f, todo := inboxRetryService(t, st)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	fail.Store(true)
	inboxRetryTurn(s, f, "empty-write-failed", prompt, "", 10)
	if got := len(sentToAgent(f)); got != before {
		t.Fatalf("redelivered without a persisted retry budget: sends=%d", got)
	}
	signals := unhandledInboxSignals(s)
	if len(signals) != 1 || signals[0].Inbox.Sender != "reviewer" || !strings.Contains(signals[0].Detail, "could not be saved") {
		t.Fatalf("ledger failure lost its source-bearing fallback: %+v", signals)
	}
	fail.Store(false)
}

func TestInboxNoOutputEscalationDedupPersistsPerSource(t *testing.T) {
	for _, delivery := range []supervisionDelivery{digestDelivery, leaderDelivery} {
		t.Run(fmt.Sprint(delivery), func(t *testing.T) {
			st := &memStore{}
			ctx, now := context.Background(), time.Now()
			for i, tc := range []struct {
				todo, source, route string
				want                int
			}{
				{"todo_example", "review-a@v1", "unhandled", 1},
				{"todo_example", "review-b@v1", "unhandled", 1},
				{"todo_example", "ordinary-message", "sent", 1},
				{"todo_example", "review-a@v1", "unhandled", 0},
				{"todo_example", "review-b@v1", "unhandled", 0},
				{"todo_example", "ordinary-message", "sent", 1},
				{"todo_example", "review-a@v2", "unhandled", 1},
				{"todo_other", "review-a@v1", "unhandled", 1},
			} {
				// Each pass restarts the manager after ordinary deduplication expires.
				s, _ := newQuietServiceOn(t, st)
				e := prompts.SuperviseEntry{ID: tc.todo, Kind: sigInbox,
					Machine: fmt.Sprintf("machine-%d", i), AgentID: fmt.Sprintf("agent-%d", i),
					Last: fmt.Sprintf("A later task reply %d.", i)}
				g := inboxRetryEvent(tc.todo, tc.source)
				g.Inbox.ToAgent = tc.route
				g.Detail = fmt.Sprintf("External event unhandled: failure detail %d.", i)
				g.To = fmt.Sprintf("supervisor-%d", i)
				out, _, _, err := s.reserveSupervisionDelivery(ctx, []prompts.SuperviseEntry{e},
					[]superviseSignal{g}, now.Add(time.Duration(i)*time.Hour), delivery)
				if err != nil || len(out) != tc.want {
					t.Errorf("pass %d (%+v): %d entries, %v; want %d", i, tc, len(out), err, tc.want)
				}
			}
			var history map[string]superviseFingerprint
			if ok, err := st.Setting(ctx, superviseDedupKey, &history); err != nil || !ok {
				t.Fatalf("read durable event fingerprints: %v, %v", ok, err)
			}
			if len(history) != 4 {
				t.Errorf("want four independent event fingerprints, got %+v", history)
			}
			for key, seen := range history {
				if seen.Todo == "" {
					t.Errorf("event fingerprint is not bounded by its open task: %s = %+v", key, seen)
				}
			}
		})
	}
}

func TestInboxNoOutputEscalationReplayAfterRestartDoesNotNotifyTwice(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	st := todoTestDB(t)
	s, f, todo := inboxRetryService(t, st)
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	failure := unhandledInboxSignals(s)[0]
	if failure.immediate() || failure.level() != supervisionTriage {
		t.Fatal("an unhandled external event must retain default supervision urgency")
	}
	if !s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{failure}, "", now.Add(-2*time.Hour), time.Time{}) {
		t.Fatal("first escalation was not delivered")
	}
	if got := f.notices(); len(got) != 1 || !strings.Contains(got[0], failure.Inbox.URL) ||
		!strings.Contains(got[0], failure.Inbox.Sender) {
		t.Fatalf("first escalation lost its source: %q", got)
	}
	ordinary := inboxRetryEvent(todo.ID, "ordinary-message")
	s.updateSupervisePending(func(pending map[string]superviseSignal) { pending[ordinary.id()] = ordinary })
	if !s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{ordinary}, "", now.Add(-time.Hour), time.Time{}) {
		t.Fatal("ordinary Inbox delivery was blocked")
	}

	restarted, again := newQuietServiceOn(t, st)
	turnInboxSignalsOn(t, restarted)
	restarted.superviseTimes.gather = time.Hour
	if err := restarted.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	again.setSessions("box", turnRow(proto.StatusDone, 100, "A later, unrelated reply."))
	restarted.recoverTaskInboxEvents(ctx)
	recovered := unhandledInboxSignals(restarted)
	if len(recovered) != 1 || recovered[0].Key != failure.Key {
		t.Fatalf("failed event was not recovered from Postgres: %+v", recovered)
	}
	restarted.deliverDigest(ctx, restarted.settings(ctx), "conv1", recovered, "", now, time.Time{})
	if got := again.notices(); len(got) != 0 {
		t.Fatalf("restart and ordinary Inbox delivery repeated an escalation: %q", got)
	}
	if got := sentToAgent(again); len(got) != 0 {
		t.Fatalf("recovery spent another automatic retry: %q", got)
	}
}

func TestInboxNoOutputEscalationDoesNotBlameReplacementAgent(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	ctx, now := context.Background(), time.Now()
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	failure := unhandledInboxSignals(s)[0]
	if failure.Machine != "box" || failure.Session != "s1" {
		t.Errorf("unhandled source lost its original recipient: %+v", failure)
	}
	inboxRetryPeer(t, s, todo, "replacement")
	s.todos.mu.Lock()
	s.todos.todos[todo.ID].Agents[0].ReleasedAt = &now
	s.todos.mu.Unlock()
	replacement := turnRow(proto.StatusDone, 100, "I handled the review after a manual handoff.")
	replacement.SessionID = "replacement"
	f.setSessions("box", replacement)
	e, ok := s.digestEntry(ctx, failure, "")
	if !ok || e.AgentID != "s1" || e.Machine != "box" || e.Last != "" {
		t.Fatalf("old failed source was attributed to its replacement or a different turn's reply: %+v, %v", e, ok)
	}
}

func TestInboxNoOutputEscalationFailedDispatchDoesNotConsumeNotice(t *testing.T) {
	var queueDown atomic.Bool
	base := todoTestDB(t)
	st := &storeOver{Store: base, setting: func(ctx context.Context, key string, value any) (bool, error) {
		if key == relayKey && queueDown.Load() {
			return false, errors.New("synthetic queue admission failure")
		}
		return base.Setting(ctx, key, value)
	}, putSetting: func(ctx context.Context, key string, value any) error {
		if key == relayKey && queueDown.Load() {
			return errors.New("synthetic queue admission failure")
		}
		return base.PutSetting(ctx, key, value)
	}}
	s, f, todo := inboxRetryService(t, st)
	ctx, now := context.Background(), time.Now()
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	failure := unhandledInboxSignals(s)[0]
	queueDown.Store(true)
	f.mu.Lock()
	f.failAssistant = errors.New("synthetic supervisor dispatch failure")
	f.mu.Unlock()
	if s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{failure}, "", now, time.Time{}) {
		t.Fatal("failed dispatch and queue admission consumed the escalation")
	}
	queueDown.Store(false)
	f.mu.Lock()
	f.failAssistant = nil
	f.mu.Unlock()
	if !s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{failure}, "", now.Add(time.Hour), time.Time{}) ||
		len(f.notices()) != 1 {
		t.Fatalf("the failed escalation could not be delivered later: %q", f.notices())
	}
	e, ok := s.digestEntry(ctx, failure, "")
	if !ok {
		t.Fatal("failed event disappeared before acknowledgment")
	}
	s.supervise.dedup = nil
	out, _, _, err := s.reserveSupervision(ctx, []prompts.SuperviseEntry{e}, []superviseSignal{failure}, now.Add(2*time.Hour))
	if err != nil || len(out) != 0 {
		t.Fatalf("accepted retry of the supervisor notice was not durable: %d, %v", len(out), err)
	}
}

func TestInboxNoOutputEscalationRechecksSourceInsteadOfQueuingStaleNotice(t *testing.T) {
	ctx := context.Background()
	st := todoTestDB(t)
	s, f, todo := inboxRetryService(t, st)
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	failure := unhandledInboxSignals(s)[0]
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server",
		Assistant: true, Status: proto.StatusWorking})
	ordinary := inboxRetryEvent(todo.ID, "ordinary-message")
	s.updateSupervisePending(func(pending map[string]superviseSignal) { pending[ordinary.id()] = ordinary })
	if !s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{ordinary}, "", time.Now(), time.Time{}) ||
		s.queuedFor("conv1") != 1 {
		t.Fatal("ordinary Inbox notice did not queue behind the supervisor's turn")
	}
	if s.deliverDigest(ctx, s.settings(ctx), "conv1", []superviseSignal{failure}, "", time.Now(), time.Time{}) ||
		s.queuedFor("conv1") != 1 {
		t.Fatal("an unhandled source was consumed by a rendered queue instead of awaiting revalidation")
	}
	idle := proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}
	f.setSessions("server", idle)
	s.drainRelays("server", []proto.Session{idle})
	waitFor(t, "the ordinary notice to drain", func() bool { return s.queuedFor("conv1") == 0 })
	restarted, again := newQuietServiceOn(t, st)
	turnInboxSignalsOn(t, restarted)
	restarted.superviseTimes.gather = time.Hour
	// Match sendDigest's serialization while this test forces an immediate delivery. A restart timer may win the race,
	// but it cannot run beside the explicit call and produce a second notice.
	restarted.supervise.digestMu.Lock()
	defer restarted.supervise.digestMu.Unlock()
	restarted.supervise.dedupMu.Lock()
	defer restarted.supervise.dedupMu.Unlock()
	if err := restarted.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.recoverTaskInboxEvents(ctx)
	recovered := unhandledInboxSignals(restarted)
	delivered := true
	if len(again.notices()) == 0 {
		if len(recovered) != 1 {
			t.Fatalf("a supervisor becoming available after restart lost its source-bearing notice: recovered=%d", len(recovered))
		}
		delivered = restarted.deliverDigest(ctx, restarted.settings(ctx), "conv1", recovered, "", time.Now(), time.Time{})
	}
	if !delivered || len(again.notices()) != 1 {
		t.Fatalf("a supervisor becoming available after restart did not deliver exactly one source-bearing notice: recovered=%d delivered=%v notices=%d queued=%d", len(recovered), delivered, len(again.notices()), restarted.queuedFor("conv1"))
	}
}

func TestInboxNoOutputEscalationDedupPrunesClosedTasks(t *testing.T) {
	s, _ := newQuietServiceOn(t, &memStore{})
	ctx, now := context.Background(), time.Now()
	failure := inboxRetryEvent("todo_closed", "review-1")
	failure.Inbox.ToAgent = "unhandled"
	e := prompts.SuperviseEntry{ID: failure.Todo, Kind: sigInbox}
	if out, _, _, err := s.reserveSupervision(ctx, []prompts.SuperviseEntry{e}, []superviseSignal{failure}, now); err != nil || len(out) != 1 {
		t.Fatalf("initial escalation reservation = %d, %v", len(out), err)
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	s.todos.mu.Lock()
	s.todos.todos[failure.Todo] = &Todo{ID: failure.Todo, DoneAt: &now}
	s.todos.mu.Unlock()
	s.pruneAllStoppedDedup(ctx)
	var history map[string]superviseFingerprint
	if _, err := s.store().Setting(ctx, superviseDedupKey, &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 0 {
		t.Fatalf("closed task retained its event fingerprint: %+v", history)
	}
}

func TestInboxNoOutputRecoveryContinuesPastAnUnreadableRecipient(t *testing.T) {
	for _, answer := range []string{"", "Handled the review."} {
		name := "retry"
		if answer != "" {
			name = "acknowledge"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, f, todo := inboxRetryService(t, todoTestDB(t))
			s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "unreadable-review"))
			todo = inboxRetryPeer(t, s, todo, "s2")
			first, second := turnRow(proto.StatusIdle, 10, ""), turnRow(proto.StatusIdle, 20, answer)
			second.SessionID, second.UpdatedAt = "s2", first.UpdatedAt.Add(time.Minute)
			f.setSessions("box", first, second)
			s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "later-review"))
			sent := sentToAgent(f)
			prompt, before := sent[len(sent)-1], len(sent)
			if inboxRetryLastSession(f) != "s2" {
				t.Fatal("the later event did not reach its recorded recipient")
			}
			todo = inboxRetryPeer(t, s, todo, "s3")
			peer := turnRow(proto.StatusWorking, 30, "")
			peer.SessionID, peer.UpdatedAt = "s3", second.UpdatedAt.Add(time.Minute)
			var firstReads, secondReads atomic.Int32
			var retryEnded atomic.Bool
			f.answerNode(DeviceSessionItems, func(_ string, params json.RawMessage) (any, error) {
				var p struct {
					Session string `json:"session_id"`
				}
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				if p.Session == "s1" {
					firstReads.Add(1)
					return nil, errors.New("the first recipient's transcript is unavailable")
				}
				if p.Session != "s2" {
					return nil, errors.New("an unrelated working peer must not be read")
				}
				secondReads.Add(1)
				turn := "later-empty"
				if retryEnded.Load() {
					turn = "later-retry-empty"
				}
				page := turnPage(turn, answer, true)
				page[0].Text = prompt
				return map[string]any{"items": page}, nil
			})
			f.setSessions("box", first, second, peer)
			s.tasks.turns.mu.Lock()
			s.tasks.turns.loaded = false
			s.tasks.turns.mu.Unlock()
			s.watchTurn(ctx, todo, []proto.Session{first, second, peer})
			turnsQuiet(t, s, todo.ID)
			if firstReads.Load() == 0 || secondReads.Load() == 0 {
				t.Fatalf("one failed read starved a later recipient: first=%d, later=%d", firstReads.Load(), secondReads.Load())
			}
			if answer != "" {
				if s.taskInboxRecipient(ctx, todo.ID, "box", "s2") || !s.taskInboxRecipient(ctx, todo.ID, "box", "s1") {
					t.Fatal("the later reply did not acknowledge only its own event")
				}
				if len(sentToAgent(f)) != before {
					t.Fatal("acknowledging the later event spent another send")
				}
				return
			}
			if len(sentToAgent(f)) != before+1 || inboxRetryLastSession(f) != "s2" {
				t.Fatal("the later empty turn did not retry its original recipient")
			}
			reads := firstReads.Load()
			s.tasks.turns.mu.Lock()
			for key, retry := range s.tasks.turns.retry {
				if retry.look.Session == "s1" {
					retry.at = time.Now().Add(time.Hour)
					s.tasks.turns.retry[key] = retry
				}
			}
			s.tasks.turns.mu.Unlock()
			retryEnded.Store(true)
			second.Rev++
			f.setSessions("box", first, second, peer)
			s.watchTurn(ctx, todo, []proto.Session{first, second, peer})
			turnsQuiet(t, s, todo.ID)
			failures := unhandledInboxSignals(s)
			if firstReads.Load() != reads || len(failures) != 1 || failures[0].Session != "s2" {
				t.Fatalf("one recipient's backoff hid another's completion: first reads=%d, failures=%+v", firstReads.Load(), failures)
			}
			if len(sentToAgent(f)) != before+1 {
				t.Fatal("recovery spent more than the one automatic retry")
			}
		})
	}
}

func flushInboxRecoveryDigest(s *Service) {
	b := &s.supervise
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	for id, g := range b.pending {
		g.At = time.Now().Add(-2 * time.Hour)
		b.pending[id] = g
	}
	b.last = time.Time{}
	b.mu.Unlock()
	s.sendDigest(context.Background())
}

func TestInboxNoOutputUnconfirmedNoticeSurvivesAnOwnerWait(t *testing.T) {
	ctx := context.Background()
	s, f, todo := inboxRetryService(t, todoTestDB(t))
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "review-owner-wait"))
	sent := sentToAgent(f)
	inboxRetryTurn(s, f, "empty-before-wait", sent[len(sent)-1], "", 10)
	sends := len(sentToAgent(f))
	// Model a manager stopped after reserving the retry but before saving its outcome.
	if err := s.updateTaskInboxEvents(ctx, func(events map[string]taskInboxEvent) bool {
		for id, event := range events {
			if event.Todo == todo.ID && event.Retried {
				event.Failure = inboxRetryUnconfirmed
				event.RetryAt = time.Now().Add(-6 * time.Minute)
				events[id] = event
				return true
			}
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	s.recoverTaskInboxEvents(ctx)
	pending := unhandledInboxSignals(s)
	if len(pending) != 1 || pending[0].immediate() {
		t.Fatalf("the expired unconfirmed send lost its default-urgency source: %+v", pending)
	}
	failure := pending[0]
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		v.State = reviewNeedsUser
		return true
	}); err != nil {
		t.Fatal(err)
	}
	flushInboxRecoveryDigest(s)
	if len(f.notices()) != 0 {
		t.Fatal("the unconfirmed event bypassed the owner's decision wait")
	}
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		v.State = ""
		return true
	}); err != nil {
		t.Fatal(err)
	}
	s.recoverTaskInboxEvents(ctx)
	pending = unhandledInboxSignals(s)
	if len(pending) != 1 || pending[0].Key != failure.Key {
		t.Fatalf("the early sent marker permanently consumed an owner-held source: %+v", pending)
	}
	flushInboxRecoveryDigest(s)
	notices := f.notices()
	if len(notices) != 1 || !strings.Contains(notices[0], failure.Inbox.URL) ||
		!strings.Contains(notices[0], failure.Inbox.Sender) {
		t.Fatalf("the resolved owner wait lost the source-bearing escalation: %q", notices)
	}
	s.recoverTaskInboxEvents(ctx)
	flushInboxRecoveryDigest(s)
	if len(f.notices()) != 1 || len(sentToAgent(f)) != sends {
		t.Fatal("restoring the source repeated its escalation or spent another retry")
	}
}

func inboxRetryPeer(t *testing.T, s *Service, todo Todo, sid string) Todo {
	t.Helper()
	if err := s.linkTodoAgent(context.Background(), todo.ID, "box", sid, "Peer", "/code/app", "codex"); err != nil {
		t.Fatal(err)
	}
	return todoNow(s, todo.ID)
}

func inboxRetryPages(f *fakeHub, pages map[string][]proto.Item) {
	f.answerNode(DeviceSessionItems, func(_ string, params json.RawMessage) (any, error) {
		var p struct {
			Session string `json:"session_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return map[string]any{"items": pages[p.Session]}, nil
	})
}

func inboxRetryLastSession(f *fakeHub) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.agentSent) > 0 {
		sid, _ := f.agentSent[len(f.agentSent)-1]["session_id"].(string)
		return sid
	}
	return ""
}

func TestInboxNoOutputRetryPinsTheOriginalRecipient(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	todo = inboxRetryPeer(t, s, todo, "s2")
	peer := turnRow(proto.StatusDone, 2, "Unrelated work.")
	peer.SessionID, peer.UpdatedAt = "s2", time.Now().Add(-time.Minute)
	first := turnRow(proto.StatusDone, 11, "")
	first.State = proto.StateIdle // the older unread peer wins pickTaskAgent's ordinary priority
	page := turnPage("empty-1", "", true)
	page[0].Text = prompt
	inboxRetryPages(f, map[string][]proto.Item{"s1": page, "s2": turnPage("peer", "Unrelated work.", true)})
	f.setSessions("box", first, peer)
	s.taskWorking(context.Background(), "box", "s1", startRow{})
	s.taskTurnSettled(context.Background(), "box", "s1")
	if len(sentToAgent(f)) != before+1 || inboxRetryLastSession(f) != "s1" {
		t.Fatalf("retry changed recipients: sends=%d, last recipient=%q", len(sentToAgent(f)), inboxRetryLastSession(f))
	}
}

func TestInboxNoOutputUnavailableRecipientDoesNotRerouteToPeer(t *testing.T) {
	for _, missing := range []bool{false, true} {
		name := "stopped"
		if missing {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			s, f, todo := inboxRetryService(t, nil)
			s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
			sent := sentToAgent(f)
			prompt, before := sent[len(sent)-1], len(sent)
			inboxRetryPeer(t, s, todo, "s2")
			first := turnRow(proto.StatusDone, 11, "")
			first.State = proto.StateIdle
			peer := turnRow(proto.StatusDone, 2, "Unrelated work.")
			peer.SessionID, peer.UpdatedAt = "s2", first.UpdatedAt.Add(-time.Minute)
			page := turnPage("empty-1", "", true)
			page[0].Text = prompt
			f.setItems(page...)
			f.setSessions("box", first, peer)
			stopped := first
			stopped.Status, stopped.State = proto.StatusOffline, proto.StateOffline
			f.readHooks = receiptHooks{after: func(int) {
				if missing {
					f.setSessions("box", peer)
				} else {
					f.setSessions("box", stopped, peer)
				}
			}}
			s.taskWorking(context.Background(), "box", "s1", startRow{})
			s.taskTurnSettled(context.Background(), "box", "s1")
			failures := unhandledInboxSignals(s)
			if len(sentToAgent(f)) != before || len(failures) != 1 ||
				failures[0].Inbox.URL != linkedPRURL+"#discussion_r123" {
				t.Fatalf("unavailable recipient rerouted to a peer instead of reporting its event: sends=%d, failures=%+v",
					len(sentToAgent(f)), failures)
			}
		})
	}
}

func TestInboxNoOutputSettlementReadsTheTriggeringRecipient(t *testing.T) {
	for _, peerStatus := range []string{proto.StatusIdle, proto.StatusWorking} {
		t.Run(peerStatus, func(t *testing.T) {
			s, f, todo := inboxRetryService(t, nil)
			s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
			sent := sentToAgent(f)
			prompt, before := sent[len(sent)-1], len(sent)
			inboxRetryPeer(t, s, todo, "s2")
			first := turnRow(proto.StatusDone, 11, "")
			peer := turnRow(peerStatus, 20, "Unrelated work.")
			peer.SessionID, peer.UpdatedAt = "s2", first.UpdatedAt.Add(time.Minute)
			page := turnPage("empty-1", "", true)
			page[0].Text = prompt
			inboxRetryPages(f, map[string][]proto.Item{"s1": page, "s2": turnPage("peer", "Unrelated work.", true)})
			f.setSessions("box", first, peer)
			s.taskWorking(context.Background(), "box", "s1", startRow{})
			s.taskTurnSettled(context.Background(), "box", "s1")
			if len(sentToAgent(f)) != before+1 || inboxRetryLastSession(f) != "s1" {
				t.Fatalf("the peer's newer transcript hid the empty event turn: sends=%d, recipient=%q",
					len(sentToAgent(f)), inboxRetryLastSession(f))
			}
		})
	}
}

func TestInboxNoOutputRecoveryVisitsEachRecordedRecipient(t *testing.T) {
	for _, peerStatus := range []string{proto.StatusIdle, proto.StatusWorking} {
		t.Run(peerStatus, func(t *testing.T) {
			s, f, todo := inboxRetryService(t, todoTestDB(t))
			s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
			sent := sentToAgent(f)
			prompt1 := sent[len(sent)-1]
			todo = inboxRetryPeer(t, s, todo, "s2")
			first := turnRow(proto.StatusIdle, 10, "")
			second := turnRow(proto.StatusIdle, 20, "")
			second.SessionID, second.UpdatedAt = "s2", first.UpdatedAt.Add(time.Minute)
			f.setSessions("box", first, second)
			s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-2"))
			sent = sentToAgent(f)
			prompt2, before := sent[len(sent)-1], len(sent)
			if inboxRetryLastSession(f) != "s2" {
				t.Fatal("second event fixture did not reach its distinct recipient")
			}
			todo = inboxRetryPeer(t, s, todo, "s3")
			peer := turnRow(peerStatus, 30, "Unrelated work.")
			peer.SessionID, peer.UpdatedAt = "s3", second.UpdatedAt.Add(time.Minute)
			pages := map[string][]proto.Item{
				"s1": turnPage("empty-1", "", true),
				"s2": turnPage("empty-2", "", true),
				"s3": turnPage("peer", "Unrelated work.", true),
			}
			pages["s1"][0].Text, pages["s2"][0].Text = prompt1, prompt2
			inboxRetryPages(f, pages)
			f.setSessions("box", first, second, peer)
			s.tasks.turns.mu.Lock()
			s.tasks.turns.loaded = false
			s.tasks.turns.mu.Unlock()
			for range 3 {
				s.watchTurn(context.Background(), todo, []proto.Session{first, second, peer})
				waitFor(t, "the recovery pass", func() bool {
					s.tasks.turns.mu.Lock()
					defer s.tasks.turns.mu.Unlock()
					return !s.tasks.turns.recovering[todo.ID]
				})
			}
			if got := len(sentToAgent(f)); got != before+2 {
				t.Fatalf("recovery looked only at the newest peer: sends=%d, want %d", got, before+2)
			}
		})
	}
}

func TestInboxNoOutputEarlierStopDoesNotHideTheRetryResult(t *testing.T) {
	for _, answer := range []string{"I handled the review.", ""} {
		name := "answered"
		if answer == "" {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			s, f, todo := inboxRetryService(t, nil)
			s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
			sent := sentToAgent(f)
			prompt, before := sent[len(sent)-1], len(sent)
			inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
			earlier := turnPage("stopped", "", false)
			earlier[0].Text = prompt
			earlier = append(earlier, proto.Item{ID: "old-stop", Kind: proto.KindNotice, Text: userStoppedNotice})
			page := turnPage("retry-result", answer, true)
			page[0].Text = prompt
			f.setItems(append(earlier, page...)...)
			f.setSessions("box", turnRow(proto.StatusWorking, 20, ""))
			s.taskWorking(context.Background(), "box", "s1", startRow{})
			f.setSessions("box", turnRow(proto.StatusDone, 21, answer))
			s.taskTurnSettled(context.Background(), "box", "s1")
			if len(sentToAgent(f)) != before+1 {
				t.Fatal("an earlier stop caused another redelivery")
			}
			if answer == "" {
				if got := unhandledInboxSignals(s); len(got) != 1 || !strings.Contains(got[0].Detail, "produced no output") {
					t.Fatalf("an earlier stop hid the empty retry: %+v", got)
				}
			} else {
				s.tasks.turns.mu.Lock()
				raw, err := json.Marshal(s.tasks.turns.doc)
				s.tasks.turns.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), `"inbox_events"`) {
					t.Fatal("an earlier stop prevented the answer from acknowledging its event")
				}
			}
		})
	}
}

func TestInboxNoOutputRecoveryRetriesTheRecipientAfterAReadFailure(t *testing.T) {
	s, f, todo := inboxRetryService(t, nil)
	s.inboxToAgent(context.Background(), inboxRetryEvent(todo.ID, "review-1"))
	sent := sentToAgent(f)
	prompt, before := sent[len(sent)-1], len(sent)
	todo = inboxRetryPeer(t, s, todo, "s2")
	first := turnRow(proto.StatusIdle, 10, "")
	peer := turnRow(proto.StatusIdle, 20, "")
	peer.SessionID, peer.UpdatedAt = "s2", first.UpdatedAt.Add(time.Minute)
	page := turnPage("empty-1", "", true)
	page[0].Text = prompt
	var reads atomic.Int32
	f.answerNode(DeviceSessionItems, func(_ string, params json.RawMessage) (any, error) {
		var p struct {
			Session string `json:"session_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		if p.Session == "s1" {
			if reads.Add(1) == 2 {
				return nil, errors.New("the transcript's settlement read failed")
			}
			return map[string]any{"items": page}, nil
		}
		return map[string]any{"items": turnPage("peer", "Unrelated work.", true)}, nil
	})
	f.setSessions("box", first, peer)
	key := turnRecoveryKey{Todo: todo.ID, Machine: first.MachineID, Session: first.SessionID}
	for pass := range 2 {
		if pass == 1 {
			s.tasks.turns.mu.Lock()
			retry := s.tasks.turns.retry[key]
			retry.at = time.Now().Add(-time.Second)
			s.tasks.turns.retry[key] = retry
			s.tasks.turns.mu.Unlock()
		}
		s.watchTurn(context.Background(), todo, []proto.Session{first, peer})
		waitFor(t, "the recovery pass", func() bool {
			s.tasks.turns.mu.Lock()
			defer s.tasks.turns.mu.Unlock()
			return !s.tasks.turns.recovering[todo.ID]
		})
		if pass == 0 && len(sentToAgent(f)) != before {
			t.Fatal("a refused settlement used the sweep's stale read to spend the retry")
		}
	}
	if len(sentToAgent(f)) != before+1 || reads.Load() < 4 {
		t.Fatalf("closed-row cache hid the recipient after a transient read failure: sends=%d, reads=%d",
			len(sentToAgent(f)), reads.Load())
	}
}

func TestInboxNoOutputFailureStaysSeparateFromOrdinaryInboxThroughRecovery(t *testing.T) {
	ctx := context.Background()
	s, f, todo := inboxRetryService(t, todoTestDB(t))
	f.mu.Lock()
	f.failSend = errors.New("initial event could not be delivered")
	f.mu.Unlock()
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "initial-failure"))
	f.mu.Lock()
	f.failSend = nil
	f.mu.Unlock()
	s.inboxToAgent(ctx, inboxRetryEvent(todo.ID, "later-review"))
	sent := sentToAgent(f)
	prompt := sent[len(sent)-1]
	inboxRetryTurn(s, f, "empty-1", prompt, "", 10)
	inboxRetryTurn(s, f, "empty-2", prompt, "", 20)
	failures := unhandledInboxSignals(s)
	if len(failures) != 1 {
		t.Fatalf("initial-delivery failure absorbed the later unhandled event: %+v", failures)
	}
	failure := failures[0]
	ordinary := inboxRetryEvent(todo.ID, "ordinary-message")
	ordinary.Inbox.URL, ordinary.Inbox.Sender = linkedPRURL+"#issuecomment_456", "another-sender"
	s.signal(ordinary)
	for _, merged := range [][]superviseSignal{
		mergeSignals([]superviseSignal{failure}, []superviseSignal{ordinary}),
		mergeSignals([]superviseSignal{ordinary}, []superviseSignal{failure}),
	} {
		if len(merged) != 2 || merged[0].id() == merged[1].id() {
			t.Fatalf("queued signal merge folded the unhandled event into ordinary Inbox: %+v", merged)
		}
	}
	s.restoreDigest([]superviseSignal{failure, ordinary}, time.Now(), time.Time{})
	s.supervise.mu.Lock()
	delete(s.supervise.pending, failure.id()) // lose the undelivered failure across recovery
	s.supervise.sent[ordinary.id()] = failure.Key
	s.supervise.mu.Unlock()
	s.tasks.turns.mu.Lock()
	s.tasks.turns.loaded = false
	s.tasks.turns.mu.Unlock()
	s.superviseWatch(ctx, time.Now())
	if got := unhandledInboxSignals(s); len(got) != 1 || got[0].id() == ordinary.id() ||
		got[0].Inbox.URL != failure.Inbox.URL || got[0].Inbox.Sender != failure.Inbox.Sender {
		t.Fatalf("ordinary sent state suppressed or replaced recovered failure: %+v", got)
	}
	s.superviseTimes.gather = time.Nanosecond
	s.sendDigest(ctx)
	waitFor(t, "the recovered source-bearing notice", func() bool {
		for _, notice := range f.notices() {
			if strings.Contains(notice, "unhandled") && strings.Contains(notice, "later-review") &&
				strings.Contains(notice, failure.Inbox.URL) && strings.Contains(notice, failure.Inbox.Sender) {
				return true
			}
		}
		return false
	})
}
