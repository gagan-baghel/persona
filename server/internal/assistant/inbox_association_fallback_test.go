//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestInboxAssociationOutboundChatWakesTaskAgent(t *testing.T) {
	t.Run("message still in chat", func(t *testing.T) { testInboxAssociationOutboundChat(t, false) })
	t.Run("recalled message", func(t *testing.T) { testInboxAssociationOutboundChat(t, true) })
}

func testInboxAssociationOutboundChat(t *testing.T, recalled bool) {
	t.Helper()
	ctx := t.Context()
	store := &replyLedger{memStore: &memStore{}}
	s, f := newQuietServiceOn(t, store)
	forwardInbox(t, s, f, nil)
	if _, err := s.updateSettings(ctx, func(v *Settings) error {
		v.ChatReplyRelay = models.BoolPtr(true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	todo := agentTask(t, s, f)
	ref := todo.Agents[0]
	now := time.Now()
	store.rows = []db.SentAsUser{{Connector: connector.Lark, At: now.Add(-time.Minute),
		Target: replyJSON(t, map[string]string{"method": "POST", "path": "/conversations/test-chat/messages"}),
		Origin: replyJSON(t, SessionRef{MachineID: ref.MachineID, SessionID: ref.SessionID})}}
	if recalled {
		recalledAt := now.Add(-30 * time.Second)
		store.rows[0].RecalledAt = &recalledAt
	}
	it := &InboxItem{ID: "chat:new", Kind: KindGroup, Source: migratedConnectorID, Last: "reply-2",
		Preview: "The requested numbers are ready.", UpdatedAt: now,
		Group: &InboxGroup{Connector: migratedConnectorID, Thread: "chat:test-chat"}}
	s.inbox.mu.Lock()
	s.inbox.items[it.ID] = it
	s.inbox.mu.Unlock()
	before := len(sentToAgent(f))
	s.forwardInboxToTodos(ctx)
	s.forwardInboxToTodos(ctx)
	if recalled {
		if got := len(sentToAgent(f)) - before; got != 0 || it.TodoForward != nil {
			t.Fatalf("recalled outbound message triggered %d deliveries and receipt %+v", got, it.TodoForward)
		}
		return
	}
	if got := len(sentToAgent(f)) - before; got != 1 {
		t.Fatalf("previous outbound chat credit: sent %d times, want one", got)
	}
	if it.TodoForward == nil || it.TodoForward.Status != TodoForwardSent || it.TodoForward.TodoID != todo.ID {
		t.Fatalf("missing delivery to the task that wrote into the chat: %+v", it.TodoForward)
	}
}

func TestInboxAssociationJudgeOnlyWakesEvidencedHighConfidence(t *testing.T) {
	for _, tc := range []struct {
		name, confidence, quote string
	}{
		{"high confidence", "high", "The rollout completed"},
		{"low confidence", "low", "The rollout completed"},
		{"high confidence without inbox evidence", "high", "Missing from the original message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, f := newQuietService(t)
			in := forwardInbox(t, s, f, nil)
			turnInboxSignalsOn(t, s)
			todo := agentTask(t, s, f)
			raw, err := json.Marshal(map[string]string{"task_id": todo.ID, "evidence": "Complete the rollout",
				"confidence": tc.confidence, "event_evidence": tc.quote})
			if err != nil {
				t.Fatal(err)
			}
			model, calls := captureModel(t, string(raw))
			in.model = model
			it := &InboxItem{ID: "event:test", Kind: KindMention, Source: "example", Last: "reply-2",
				Preview: "The rollout completed and needs confirmation.", UpdatedAt: time.Now(), Agent: &InboxAgent{State: AgentQueued}}
			s.inbox.mu.Lock()
			s.inbox.items[it.ID] = it
			s.inbox.mu.Unlock()
			tasks := []prompts.InboxTask{{ID: todo.ID, Title: "Complete the rollout", State: "active"}}
			if !s.linkTaskFor(ctx, it, tasks, nil) || it.Agent.TodoID != "" {
				t.Fatalf("expected the Inbox judge to keep TodoID empty for a suggested link: %+v", it.Agent)
			}
			if call := onlyCall(t, calls()); !strings.Contains(call.System, "event_evidence") {
				t.Fatal("the existing Inbox judge was not asked for confidence")
			}
			before := len(sentToAgent(f))
			s.forwardInboxToTodos(ctx)
			s.forwardInboxToTodos(ctx)
			s.superviseInbox(ctx, []*InboxItem{it}, nil)
			done := true
			if _, err := s.editTodo(ctx, todo.ID, db.TodoEdit{Done: &done}); err != nil {
				t.Fatal(err)
			}
			s.fileTaskDone(ctx, []*InboxItem{it})
			if got := len(sentToAgent(f)) - before; got != 0 {
				t.Fatalf("suggested judge link triggered %d Agent deliveries, want 0", got)
			}
			if it.TodoForward != nil || len(pendingKinds(s, todo.ID)) != 0 || !it.open() {
				t.Fatalf("suggested judge match triggered automation: fwd=%+v pending=%v open=%t", it.TodoForward, pendingKinds(s, todo.ID), it.open())
			}
			it.Agent.TodoID = todo.ID
			s.fileTaskDone(ctx, []*InboxItem{it})
			if it.open() {
				t.Fatal("confirmed link did not auto-file when its task finished")
			}
		})
	}
}

func TestInboxAssociationJudgePromptGolden(t *testing.T) {
	for _, tc := range []struct{ name, language string }{{"en", "English"}, {"ja", "日本語"}, {"zh", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			golden(t, "inbox_judge_routing."+tc.name, prompts.RenderInboxJudge(prompts.InboxJudge{
				Language: tc.language, Owner: "Example owner", Routing: true,
			}))
		})
	}
}
