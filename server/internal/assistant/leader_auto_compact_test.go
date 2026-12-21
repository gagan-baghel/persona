//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A direction lead conversation (assistant.leaders) is held to the same
// post-turn automatic compaction as the main conversation. #15318 delivered
// main_compact_window with a lead's messages, but the settled post-turn check
// still matched cfg.Main alone, so a lead woken every few minutes by
// supervision digests never got the reliable turn-end compaction. These tests
// pin the leader inclusion and the ordinary-side-chat exclusion.
func TestLeaderAutoCompactTurnSettled(t *testing.T) {
	ctx := context.Background()
	mainID := "claude-leader-main-1111-2222-3333-444455555555"
	leadID := "claude-leader-2222-3333-4444-5555-666677778888"
	sideID := "claude-leader-side-3333-4444-5555-666677778899"

	for _, tc := range []struct {
		name      string
		leader    bool
		tokens    int32
		wantCalls int32
	}{
		{"leader over threshold", true, 350_000, 1},
		{"leader below threshold", true, 250_000, 0},
		{"ordinary side chat over threshold", false, 350_000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _, _ := newMainAutoCompactTestFixture(t, mainID)
			leaders := []string(nil)
			if tc.leader {
				leaders = []string{leadID}
			}
			setSettings(t, s, func(v *Settings) { v.Leaders = leaders })

			var mu sync.Mutex
			var compactIDs []string
			var calls atomic.Int32
			f.answerNode(DeviceAssistantCompact, func(_ string, raw json.RawMessage) (any, error) {
				calls.Add(1)
				var p map[string]any
				_ = json.Unmarshal(raw, &p)
				mu.Lock()
				compactIDs = append(compactIDs, p["session_id"].(string))
				mu.Unlock()
				return map[string]any{"ok": true}, nil
			})

			id := leadID
			if !tc.leader {
				id = sideID
			}
			f.setSessions("server", proto.Session{
				SessionID: id, Assistant: true, Agent: "claude", Launcher: "claude",
				Status: proto.StatusDone, Rev: 30, ContextTokens: tc.tokens, ContextWindow: 1_048_576,
			})
			s.noteMainAutoCompactTurnEnded(ctx, "server", id)
			s.mainAutoCompactTurnSettled(ctx, "server", id)

			if got := calls.Load(); got != tc.wantCalls {
				t.Fatalf("compact calls=%d, want %d", got, tc.wantCalls)
			}
			if tc.wantCalls == 1 {
				mu.Lock()
				defer mu.Unlock()
				if len(compactIDs) != 1 || compactIDs[0] != id {
					t.Fatalf("compact targets=%v, want [%s]", compactIDs, id)
				}
			}
		})
	}
}

// Every manager-owned send into a current lead carries the authoritative is_leader attestation
// and the idle compaction policy the node gates on; an ordinary side chat carries neither even
// if a caller supplied is_leader (the manager overwrites it).
func TestLeaderAutoCompactPolicyAndRoleGoWithSends(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	mainID := "lead-wire-main-1111-2222-3333-444455555555"
	leadID := "lead-wire-lead-2222-3333-4444-5555-666677778888"
	sideID := "lead-wire-side-3333-4444-5555-6666-777788889999"
	setSettings(t, s, func(v *Settings) {
		v.MachineID, v.Main, v.MainMachineID = "server", mainID, "server"
		v.Leaders = []string{leadID}
	})
	f.setSessions("server",
		proto.Session{SessionID: mainID, Assistant: true},
		proto.Session{SessionID: leadID, Assistant: true},
		proto.Session{SessionID: sideID, Assistant: true},
	)

	lastParams := func(method string) map[string]any {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		for i := len(f.calls) - 1; i >= 0; i-- {
			if f.calls[i].Method == method {
				var p map[string]any
				if err := json.Unmarshal(f.calls[i].Params, &p); err != nil {
					t.Fatal(err)
				}
				return p
			}
		}
		t.Fatalf("no %s call", method)
		return nil
	}

	if err := s.call(ctx, "server", DeviceSessionSend, map[string]any{"session_id": leadID, "text": "digest"}, nil); err != nil {
		t.Fatal(err)
	}
	leadP := lastParams(DeviceSessionSend)
	if leadP["is_leader"] != true {
		t.Fatalf("lead send is_leader = %v, want true", leadP["is_leader"])
	}
	if leadP["idle_compaction"] == nil {
		t.Fatal("lead send missing idle_compaction policy")
	}

	// A caller cannot self-attest the leader role for a side conversation.
	if err := s.call(ctx, "server", DeviceSessionSend, map[string]any{"session_id": sideID, "text": "hi", "is_leader": true}, nil); err != nil {
		t.Fatal(err)
	}
	sideP := lastParams(DeviceSessionSend)
	if _, ok := sideP["is_leader"]; ok {
		t.Fatalf("side send must drop caller is_leader: %v", sideP["is_leader"])
	}
	if sideP["idle_compaction"] != nil {
		t.Fatalf("side send must not carry idle_compaction: %v", sideP["idle_compaction"])
	}

	// The main conversation keeps its policy but is_leader stays absent (it is is_main).
	if err := s.call(ctx, "server", DeviceSessionSend, map[string]any{"session_id": mainID, "text": "hi"}, nil); err != nil {
		t.Fatal(err)
	}
	mainP := lastParams(DeviceSessionSend)
	if mainP["is_main"] != true || mainP["idle_compaction"] == nil {
		t.Fatalf("main send lost its main policy: %v", mainP)
	}
	if _, ok := mainP["is_leader"]; ok {
		t.Fatalf("main must not carry is_leader: %v", mainP["is_leader"])
	}
}

// The real TurnEnded -> settle scheduling path must arm a leader too, not only
// the direct settled helper.
func TestLeaderAutoCompactThroughTurnEnded(t *testing.T) {
	ctx := context.Background()
	mainID := "claude-leader-e2e-main-4444-5555-6666-777788889999"
	leadID := "claude-leader-e2e-5555-6666-7777-888899990000"
	s, f, _, _ := newMainAutoCompactTestFixture(t, mainID)
	setSettings(t, s, func(v *Settings) { v.Leaders = []string{leadID} })

	var compacts atomic.Int32
	f.answerNode(DeviceAssistantCompact, func(string, json.RawMessage) (any, error) {
		compacts.Add(1)
		return map[string]any{"ok": true}, nil
	})
	f.setSessions("server", proto.Session{
		SessionID: leadID, Assistant: true, Agent: "claude", Launcher: "claude",
		Status: proto.StatusDone, Rev: 31, ContextTokens: 360_000, ContextWindow: 1_048_576,
	})

	s.TurnEnded(ctx, SessionRef{MachineID: "server", SessionID: leadID})
	waitFor(t, "leader turn end triggered auto-compaction", func() bool { return compacts.Load() == 1 })
}
