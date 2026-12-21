package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"

	"github.com/nwverse/persona/integrations/traex/internal/fakenode"
)

func TestMapResolution(t *testing.T) {
	cases := []struct {
		name    string
		res     wireResolution
		want    ApprovalDecision
		wantErr bool
	}{
		{name: "allow", res: wireResolution{Allow: boolPtr(true)}, want: DecisionAccept},
		{name: "approve", res: wireResolution{Approve: boolPtr(true)}, want: DecisionAccept},
		{name: "deny explicit false", res: wireResolution{Allow: boolPtr(false), Message: "no"}, want: DecisionDecline},
		{name: "cancel flag", res: wireResolution{Cancel: true}, want: DecisionCancel},
		{name: "cancel action", res: wireResolution{Action: "cancel"}, want: DecisionCancel},
		{name: "dismiss declines", res: wireResolution{Dismiss: true}, want: DecisionDecline},
		{name: "empty fails closed", res: wireResolution{}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := mapResolution(tc.res)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error for undecidable resolution")
				}
				if got != DecisionDecline {
					t.Fatalf("undecidable decision = %d, want fail-closed decline", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decision = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestApprovalInteractionIDStable(t *testing.T) {
	req := &appserver.ApprovalRequest{TurnID: "turn-1", ItemID: "cmd-1"}
	id1 := approvalInteractionID(req)
	id2 := approvalInteractionID(req)
	if id1 == "" || id1 != id2 {
		t.Fatalf("interaction id not stable: %q %q", id1, id2)
	}
	if id1 != "traex-turn-1-cmd-1" {
		t.Fatalf("id = %q", id1)
	}
}

func TestMapResolutionWireAlwaysAndFeedback(t *testing.T) {
	cases := []struct {
		name       string
		wireJSON   string
		want       ApprovalDecision
		wantReason string
	}{
		{
			name:     "allow always maps to accept for session",
			wireJSON: `{"allow":true,"always":true}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "approve always maps to accept for session",
			wireJSON: `{"approve":true,"always":true}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "allow with always_allow choice maps to accept for session",
			wireJSON: `{"allow":true,"always_allow":{"scope":"session"}}`,
			want:     DecisionAcceptSession,
		},
		{
			name:     "allow with null always_allow stays one-shot accept",
			wireJSON: `{"allow":true,"always_allow":null}`,
			want:     DecisionAccept,
		},
		{
			name:       "deny with always still declines and preserves feedback",
			wireJSON:   `{"allow":false,"always":true,"feedback":"use --dry-run instead"}`,
			want:       DecisionDecline,
			wantReason: "use --dry-run instead",
		},
		{
			name:       "deny preserves feedback reason",
			wireJSON:   `{"allow":false,"feedback":"avoid modifying production"}`,
			want:       DecisionDecline,
			wantReason: "avoid modifying production",
		},
		{
			name:       "deny falls back to receipt_message",
			wireJSON:   `{"allow":false,"receipt_message":"denied by owner"}`,
			want:       DecisionDecline,
			wantReason: "denied by owner",
		},
		{
			name:       "dismiss preserves reason",
			wireJSON:   `{"dismiss":true,"reason":"dismissed_in_chat"}`,
			want:       DecisionDecline,
			wantReason: "dismissed_in_chat",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var res wireResolution
			if err := json.Unmarshal([]byte(tc.wireJSON), &res); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, reason, err := mapResolution(res)
			if err != nil {
				t.Fatalf("mapResolution: unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decision = %d, want %d", got, tc.want)
			}
			if reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
		})
	}
}

func TestNodeApproverPublishesInventoryAndPreservesPayloads(t *testing.T) {
	home := t.TempDir()
	sockDir, err := os.MkdirTemp("/tmp", "traex-approval-wire-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	var captured []map[string]any
	var node *fakenode.Node
	node = fakenode.Start(t, fakenode.Options{
		Dir: sockDir,
		OnRequest: func(method string, params json.RawMessage) (any, error) {
			if method != interactionCreateMethod {
				return nil, fmt.Errorf("unexpected method %s", method)
			}
			var body struct {
				Interaction map[string]any `json:"interaction"`
			}
			if err := json.Unmarshal(params, &body); err != nil {
				return nil, err
			}
			sid, _ := body.Interaction["session_id"].(string)
			// Enforce the real node contract (server/internal/node/runtimes_events.go):
			// runtime.sessions listing sid must arrive before interaction.create.
			listed := false
			for _, ev := range node.EventsNamed(runtimesdk.EventRuntimeSessions) {
				var snap runtimesdk.SessionsEvent
				if json.Unmarshal(ev.Params, &snap) != nil {
					continue
				}
				for _, row := range snap.Sessions {
					if row.SessionID == sid {
						listed = true
					}
				}
			}
			if !listed {
				return nil, fmt.Errorf("session %s is not listed by this runtime", sid)
			}
			captured = append(captured, body.Interaction)
			return map[string]any{"allow": true}, nil
		},
	})

	d, err := New(Config{
		Home:         home,
		SocketPath:   node.SocketPath,
		PollInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
	})
	if err := d.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	readyCtx, readyCancel := context.WithTimeout(ctx, 5*time.Second)
	defer readyCancel()
	if _, err := d.WaitReady(readyCtx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	// Simulate a newly started session whose first turn asks for approval
	// before handleStart's trailing PushSnapshot or the periodic poller runs.
	const (
		nodeSID  = "node-first-turn"
		threadID = "thread-first-turn"
	)
	d.identity.Bind(nodeSID, threadID, true, ownedStarted)
	st := d.stateFor(nodeSID)
	d.mu.Lock()
	st.AppThread = threadID
	st.CWD = "/work/repo"
	st.owned = true
	d.mu.Unlock()

	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	defer callCancel()

	// 1. Command approval on unlisted fresh session.
	dec, _, err := d.nodeApprover(callCtx, threadID, &appserver.ApprovalRequest{
		ThreadID: threadID,
		TurnID:   "turn-1",
		ItemID:   "cmd-1",
		Cwd:      "/work/repo",
		Command:  json.RawMessage(`"go test ./..."`),
		Reason:   "verify unit tests",
	})
	if err != nil || dec != DecisionAccept {
		t.Fatalf("command nodeApprover = (%d, %v), want (Accept, nil)", dec, err)
	}

	// 2. File-change approval carries Edit tool_name, tool_use_id, paths/file_changes, and reason.
	dec, _, err = d.nodeApprover(callCtx, threadID, &appserver.ApprovalRequest{
		ThreadID:    threadID,
		TurnID:      "turn-1",
		ItemID:      "edit-1",
		Cwd:         "/work/repo",
		GrantRoot:   "/work/repo",
		Reason:      "patch handler",
		FileChanges: map[string]json.RawMessage{"a.go": json.RawMessage(`{"type":"update"}`)},
	})
	if err != nil || dec != DecisionAccept {
		t.Fatalf("fileChange nodeApprover = (%d, %v), want (Accept, nil)", dec, err)
	}

	// 3. Permissions approval carries permissions tool_name, tool_use_id, permissions tool_input, and reason.
	dec, _, err = d.nodeApprover(callCtx, threadID, &appserver.ApprovalRequest{
		ThreadID:    threadID,
		TurnID:      "turn-1",
		ItemID:      "perm-1",
		Cwd:         "/work/repo",
		Reason:      "fetch upstream spec",
		Permissions: json.RawMessage(`{"network":["example.com"]}`),
	})
	if err != nil || dec != DecisionAccept {
		t.Fatalf("permissions nodeApprover = (%d, %v), want (Accept, nil)", dec, err)
	}

	if len(captured) != 3 {
		t.Fatalf("captured %d interactions, want 3", len(captured))
	}

	// Verify command card.
	if captured[0]["tool_use_id"] != "cmd-1" {
		t.Fatalf("command tool_use_id = %v, want cmd-1", captured[0]["tool_use_id"])
	}
	if sum, _ := captured[0]["summary"].(string); !strings.Contains(sum, "go test ./...") || !strings.Contains(sum, "verify unit tests") {
		t.Fatalf("command summary = %q, want command + reason", sum)
	}

	// Verify file-change card.
	if captured[1]["tool_use_id"] != "edit-1" || captured[1]["tool_name"] != "Edit" {
		t.Fatalf("fileChange card = %+v, want tool_use_id=edit-1 tool_name=Edit", captured[1])
	}
	if captured[1]["tool_input"] == nil {
		t.Fatalf("fileChange tool_input is nil: %+v", captured[1])
	}
	if sum, _ := captured[1]["summary"].(string); !strings.Contains(sum, "a.go") || !strings.Contains(sum, "patch handler") {
		t.Fatalf("fileChange summary = %q, want path + reason", sum)
	}

	// Verify permissions card.
	if captured[2]["tool_use_id"] != "perm-1" || captured[2]["tool_name"] != "permissions" {
		t.Fatalf("permissions card = %+v, want tool_use_id=perm-1 tool_name=permissions", captured[2])
	}
	if captured[2]["tool_input"] == nil {
		t.Fatalf("permissions tool_input is nil: %+v", captured[2])
	}
	if sum, _ := captured[2]["summary"].(string); !strings.Contains(sum, "fetch upstream spec") {
		t.Fatalf("permissions summary = %q, want reason", sum)
	}
}
