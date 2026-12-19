package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxautoagent"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInboxSlotAdmission(t *testing.T) {
	for _, tc := range []struct{ open, bound, deferred, looking, wake, want bool }{
		{false, true, false, true, true, false}, {true, false, false, true, true, false},
		{true, true, true, true, false, false}, {true, true, true, false, true, true},
		{true, true, false, true, true, true}, {true, true, false, false, false, false},
	} {
		sid := ""
		if tc.bound {
			sid = "session"
		}
		if got := inboxreconcile.OccupiesSlot(tc.open, sid, tc.deferred, tc.looking, tc.wake); got != tc.want {
			t.Errorf("%+v: occupied=%v", tc, got)
		}
	}
	var c inboxreconcile.Closures[string]
	var q inboxautoagent.HardBrakeQueue
	for _, commit := range []bool{false, true} {
		c.Begin("item", true)
		c.Begin("item", false)
		c.Stage("item", inboxautoagent.NewHardBrakeTarget("item", "merged", "server", "old", "", ""))
		done := c.Decision("item")
		if !c.Held("item") || c.Finish("item", commit, &q) != commit || c.Held("item") || c.Finish("item", true, &q) {
			t.Fatal("pending slot must be released once, only on commit")
		}
		select {
		case <-done:
		default:
			t.Fatal("blocked start")
		}
		if _, ok := q.Take("item"); ok != commit {
			t.Fatal("uncommitted stop or missing committed stop")
		}
	}
}

func slotItem(id, sid string, now time.Time) map[string]any {
	a := map[string]any{"of": "m1", "state": assistant.AgentQueued}
	it := map[string]any{"source": "example-chat", "kind": assistant.KindDM, "id": id, "tier": assistant.TierAction, "last": "m1", "triaged_at": "m1", "context": "Example", "updated_at": now, "started_at": now, "agent": a}
	if sid != "" {
		a["machine_id"], a["session_id"], a["state"], a["started_at"], a["processing_turn"] = "server", sid, assistant.AgentRunning, now, "old-turn"
		it["handling"] = map[string]any{"state": assistant.HandlingLooking, "owner": assistant.HandlingOwner}
	}
	return it
}

func slotPost(s *assistant.Service, route, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+route, strings.NewReader(body))
	r.Header.Set(assistant.RoleHeader, "full")
	r.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(rec, r)
	return rec
}

func slotRequest(t *testing.T, s *assistant.Service, route, body string) {
	t.Helper()
	if rec := slotPost(s, route, body); rec.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d %s", route, rec.Code, rec.Body.String())
	}
}

func slotHub(n int) *reopenGroupTestHub {
	return newReopenGroupTestHub(w.InboxConfig{Agent: w.InboxAgentConfig{Enabled: true, Concurrency: n}}, proto.Session{MachineID: "server", SessionID: "work", Assistant: true, Status: proto.StatusWorking})
}

func slotService(t *testing.T, hub assistant.Hub, st assistant.Store) *assistant.Service {
	return assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})
}

func TestInboxSlotReload(t *testing.T) {
	for _, tc := range []string{"closed", "merged", "legacy", "wake-slot", "queued", "due", "deferred", "combined", "multiple"} {
		t.Run(tc, func(t *testing.T) {
			now := time.Now().UTC()
			st := &failingReconcileStore{}
			old := slotItem("old", "old-session", now)
			a := old["agent"].(map[string]any)
			old["done_at"] = now
			switch tc {
			case "merged":
				delete(old, "done_at")
				old["merged_into"] = "survivor"
			case "legacy":
				delete(old, "handling")
			case "wake-slot":
				old["handling"].(map[string]any)["state"] = assistant.HandlingAgent
				a["wake_slot"] = true
			case "queued":
				a["state"] = assistant.AgentQueued
				a["wake"] = true
			}
			seedInboxItemJSON(t, st, old)
			n := 1
			if tc == "multiple" {
				n = 2
				live := slotItem("live", "live-session", now)
				live["agent"].(map[string]any)["wake_slot"] = true
				seedInboxItemJSON(t, st, live)
			}
			wake := tc == "deferred" || tc == "due" || tc == "combined"
			next := slotItem("next", "", now)
			if wake {
				next = slotItem("next", "work", now)
				next["handling"].(map[string]any)["state"] = assistant.HandlingWaiting
				agent := next["agent"].(map[string]any)
				agent["state"] = assistant.AgentSkipped
				if tc != "deferred" {
					next["follow"] = map[string]any{"who": "Example", "next": "Check", "check_at": now.Add(-time.Minute)}
				}
				if tc != "due" {
					agent["deferred_at"] = now.Add(-time.Minute)
					agent["pending"] = []map[string]any{{"name": prompts.NoteNewMessages, "context": "Example", "deferred": true}}
				}
			}
			seedInboxItemJSON(t, st, next)
			h := slotHub(n)
			s := slotService(t, h, st)
			triggerInboxPass(t, t.Context(), s, 1)
			waitUntil(t, 4*time.Second, "next item", func() bool {
				got := readStoredInboxItem(t, st, "next")
				if wake {
					return got.Agent.ProcessingTurn != "old-turn" && !got.Agent.Wake && got.Agent.DeferredAt == nil
				}
				return got.Agent.SessionID != ""
			})
			h.mu.Lock()
			defer h.mu.Unlock()
			if wake && (h.sendCalls != 1 || h.startCalls != 0) || !wake && h.startCalls != 1 {
				t.Fatalf("sends=%d starts=%d", h.sendCalls, h.startCalls)
			}
			if tc == "combined" && readStoredInboxItem(t, st, "next").Follow.Checks != 1 {
				t.Fatal("due check was lost")
			}
		})
	}
}

func TestInboxSlotCommitAndUndo(t *testing.T) {
	for _, mode := range []string{"done", "legacy", "merge", "done-failure", "merge-failure"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now().UTC()
			base := &failingReconcileStore{}
			old := slotItem("old", "work", now.Add(-time.Second))
			if mode == "legacy" {
				delete(old, "handling")
				a := old["agent"].(map[string]any)
				a["wake_slot"], a["back"], a["attempts"], a["retry_after"] = true, "waiting", 2, now
			}
			merge := strings.HasPrefix(mode, "merge")
			fail := strings.HasSuffix(mode, "failure")
			route, body := "old/done", `{"done":true}`
			if merge {
				route, body = "merge", `{"items":[{"id":"old"},{"id":"survivor"}]}`
				old["merged_from"] = []map[string]any{{"id": "nested"}}
				old["suggestion"] = map[string]any{"kind": assistant.SuggestReply, "text": "Preserve me", "version": 1}
				old["agent"].(map[string]any)["draft"] = "Preserve me"
				child := slotItem("nested", "nested-session", now)
				child["merged_into"] = "old"
				seedInboxItemJSON(t, base, child)
				sv := slotItem("survivor", "survivor-session", now)
				sv["handling"].(map[string]any)["state"] = assistant.HandlingDone
				sv["agent"].(map[string]any)["state"] = assistant.AgentSkipped
				seedInboxItemJSON(t, base, sv)
			}
			seedInboxItemJSON(t, base, old)
			seedInboxItemJSON(t, base, slotItem("next", "", now))
			st := &hookedFilingStore{failingReconcileStore: base, onPut: func(id string, data []byte) error {
				if fail && id == "old" {
					return errors.New("write failed")
				}
				return nil
			}}
			hub := slotHub(1)
			s := slotService(t, hub, st)
			if fail {
				if rec := slotPost(s, route, body); rec.Code == http.StatusOK {
					t.Fatal("failure hidden")
				}
				got := readStoredInboxItem(t, base, "old")
				if got.DoneAt != nil || got.MergedInto != "" || got.Agent.State != assistant.AgentRunning || got.Handling.State != assistant.HandlingLooking {
					t.Fatalf("lost live row: %+v", got)
				}
				if merge && (len(readStoredInboxItem(t, base, "survivor").MergedFrom) != 0 || readStoredInboxItem(t, base, "nested").MergedInto != "old") {
					t.Fatal("partial merge persisted")
				}
				st.mu.Lock()
				st.onPut = nil
				st.mu.Unlock()
			}
			slotRequest(t, s, route, body)
			// No collection, explicit retry or timer should be needed.
			waitUntil(t, 4*time.Second, "committed slot release", func() bool { return readStoredInboxItem(t, base, "next").Agent.SessionID != "" })
			got := readStoredInboxItem(t, base, "old")
			if got.Agent.State == assistant.AgentRunning || got.Agent.StartedAt != nil || got.Handling != nil && got.Handling.State == assistant.HandlingLooking || got.Agent.RetryAfter != nil || got.Agent.Back != "" || got.Agent.WakeSlot {
				t.Fatalf("old turn active: %+v", got.Agent)
			}
			if merge {
				if got.MergedInto != "survivor" || got.Suggestion == nil || got.Agent.Draft != "Preserve me" || readStoredInboxItem(t, base, "nested").MergedInto != "survivor" || readStoredInboxItem(t, base, "survivor").Agent.SessionID != "survivor-session" {
					t.Fatal("merge lost history or survivor")
				}
				slotRequest(t, s, "merge/undo", `{"id":"survivor"}`)
			} else {
				slotRequest(t, s, "old/done", `{"done":false}`)
			}
			got = readStoredInboxItem(t, base, "old")
			if got.MergedInto != "" || got.DoneAt != nil || got.Agent.ProcessingTurn == "old-turn" || got.Agent.WakeSlot || got.Agent.Wake || got.Agent.State == assistant.AgentQueued {
				t.Fatalf("undo restored stale work: %+v", got.Agent)
			}
		})
	}
}

type lateSlotHub struct {
	*reopenGroupTestHub
	started chan struct{}
	resume  chan struct{}
	result  error
}

func (h *lateSlotHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceAssistantSend {
		select {
		case h.started <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		<-h.resume
		if h.result != nil {
			return nil, h.result
		}
	}
	return h.reopenGroupTestHub.DeviceCall(ctx, call)
}

func slotSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for slot transition")
	}
}

func TestInboxSlotLateStart(t *testing.T) {
	for _, mode := range []string{"done", "merge", "timeout", "rollback", "rollback-timeout"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now().UTC()
			base := &failingReconcileStore{}
			seedInboxItemJSON(t, base, slotItem("old", "", now.Add(-time.Second)))
			if mode == "merge" {
				sv := slotItem("survivor", "other", now)
				sv["handling"].(map[string]any)["state"] = assistant.HandlingDone
				sv["agent"].(map[string]any)["state"] = assistant.AgentSkipped
				seedInboxItemJSON(t, base, sv)
			}
			h := &lateSlotHub{slotHub(1), make(chan struct{}, 2), make(chan struct{}), nil}
			timeout := strings.HasSuffix(mode, "timeout")
			rollback := strings.HasPrefix(mode, "rollback")
			if timeout {
				h.result = context.DeadlineExceeded
			}
			saved := make(chan struct{}, 4)
			entered, resume := make(chan struct{}), make(chan struct{})
			st := &hookedFilingStore{failingReconcileStore: base, onPut: func(id string, data []byte) error {
				if id != "old" {
					return nil
				}
				var row assistant.InboxItem
				if err := json.Unmarshal(data, &row); err != nil {
					return err
				}
				if rollback && row.DoneAt != nil {
					close(entered)
					<-resume
					return errors.New("archive rejected")
				}
				if row.DoneAt != nil || row.MergedInto != "" || row.Agent.SessionID != "" || row.Agent.RetryAfter != nil {
					saved <- struct{}{}
				}
				return nil
			}}
			s := slotService(t, h, st)
			triggerInboxPass(t, t.Context(), s, 1)
			slotSignal(t, h.started)
			if rollback {
				result := make(chan int, 1)
				go func() { result <- slotPost(s, "old/done", `{"done":true}`).Code }()
				slotSignal(t, entered)
				close(h.resume)
				close(resume)
				if <-result == http.StatusOK {
					t.Fatal("archive unexpectedly succeeded")
				}
			} else {
				if mode == "merge" {
					slotRequest(t, s, "merge", `{"items":[{"id":"old"},{"id":"survivor"}]}`)
				} else {
					slotRequest(t, s, "old/done", `{"done":true}`)
				}
				slotSignal(t, saved)
				close(h.resume)
			}
			// Observe the start-result write, not just the closure that preceded it.
			slotSignal(t, saved)
			waitUntil(t, 4*time.Second, "start result", func() bool {
				got := readStoredInboxItem(t, base, "old")
				if rollback {
					if timeout {
						return got.Agent.State == assistant.AgentQueued && got.Agent.RetryAfter != nil
					}
					return got.Agent.SessionID != "" && got.Handling != nil && got.Handling.State == assistant.HandlingLooking
				}
				return (got.DoneAt != nil || got.MergedInto != "") && got.Agent.State == assistant.AgentSkipped && got.Agent.SessionID == "" && got.Agent.RetryAfter == nil && got.Agent.StartedAt == nil
			})
			if len(h.started) != 0 {
				t.Fatal("repeated an unknown start")
			}
		})
	}
}

func TestInboxSlotLateWakeReceipt(t *testing.T) {
	for _, mode := range []string{"reopen", "undo"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now().UTC()
			base := &failingReconcileStore{}
			old := slotItem("old", "work", now.Add(-time.Second))
			a := old["agent"].(map[string]any)
			a["wake"] = true
			a["pending"] = []map[string]any{{"name": prompts.NoteNewMessages, "context": "Example"}}
			seedInboxItemJSON(t, base, old)
			if mode == "undo" {
				sv := slotItem("survivor", "other", now)
				sv["agent"].(map[string]any)["state"] = assistant.AgentSkipped
				sv["handling"].(map[string]any)["state"] = assistant.HandlingDone
				seedInboxItemJSON(t, base, sv)
			}
			entered, resume, receipt := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
			h := slotHub(1)
			h.onSend = func(string) { entered <- struct{}{}; <-resume }
			st := &hookedFilingStore{failingReconcileStore: base}
			s := slotService(t, h, st)
			triggerInboxPass(t, t.Context(), s, 1)
			slotSignal(t, entered)
			if mode == "undo" {
				slotRequest(t, s, "merge", `{"items":[{"id":"old"},{"id":"survivor"}]}`)
				slotRequest(t, s, "merge/undo", `{"id":"survivor"}`)
			} else {
				slotRequest(t, s, "old/done", `{"done":true}`)
				slotRequest(t, s, "old/done", `{"done":false}`)
			}
			before := readStoredInboxItem(t, base, "old")
			st.mu.Lock()
			st.onPut = func(id string, data []byte) error {
				if id == "old" {
					var it assistant.InboxItem
					if err := json.Unmarshal(data, &it); err != nil {
						return err
					}
					if it.Agent.StartedAt != nil || it.Agent.ProcessingTurn != before.Agent.ProcessingTurn || it.Agent.Wake {
						t.Error("old delivery rewrote the new turn")
					}
					select {
					case receipt <- struct{}{}:
					default:
					}
				}
				return nil
			}
			st.mu.Unlock()
			close(resume)
			slotSignal(t, receipt)
		})
	}
}
