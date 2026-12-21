package larkxdm

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type workspaceTestHost struct {
	testHost
	appCalls   int
	stopCalls  []string
	checkOK    bool
	readText   string
	readErr    error
	lastMethod string
}

func (h *workspaceTestHost) AppCall(_ context.Context, app, method string, params, out any) error {
	h.lastMethod = app + "/" + method
	if method == "plugins.larkx_dm_workspace" {
		h.appCalls++
		var req assistantwire.LarkxWorkspaceRequest
		if b, _ := json.Marshal(params); json.Unmarshal(b, &req) == nil && req.Action == "check" {
			if h.checkOK {
				return nil
			}
			return errors.New("revision mismatch")
		}
		if h.readErr != nil {
			return h.readErr
		}
		if out != nil {
			if r, ok := out.(*assistantwire.LarkxWorkspaceResponse); ok {
				r.Text = h.readText
			}
		}
		return nil
	}
	// Audit and other app calls are best-effort no-ops.
	return nil
}

func (h *workspaceTestHost) StopGuestSession(_ context.Context, machine, session string) bool {
	h.stopCalls = append(h.stopCalls, machine+"/"+session)
	return true
}

func newWorkspaceTestService(t *testing.T) (*Service, *workspaceTestHost, *record) {
	t.Helper()
	h := &workspaceTestHost{testHost: testHost{store: &testStore{}}, checkOK: true, readText: "live evidence"}
	s := &Service{}
	s.Bind(h)
	rec := &record{Key: "u_guest/oc_dm", ChatID: "oc_dm", SenderID: "u_guest", MachineID: "mac",
		SessionID: "sess_dm", RequestID: "om_1", State: stateAsked, Mode: "all_confirm",
		Review: "rules", At: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
		WorkspaceRevision: "rev-1"}
	b := s.larkxDMBook()
	b.records = map[string]*record{rec.Key: rec}
	b.loaded = true
	if err := b.save(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	return s, h, rec
}

func wsArgs(t *testing.T, reqID, resource string) json.RawMessage {
	t.Helper()
	// A valid short log window so Parse passes.
	args, err := json.Marshal(map[string]any{
		"request_id": reqID, "resource": resource, "keyword": "ok",
		"start": "2026-12-15T15:00:00+08:00", "end": "2026-12-15T15:10:00+08:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func TestWorkspaceReadReturnsEvidenceAndResetsFailure(t *testing.T) {
	s, h, rec := newWorkspaceTestService(t)
	res := s.WorkspaceRead(context.Background(), rec.Key, rec.SessionID, "workspace_log_read", wsArgs(t, rec.RequestID, "the_next_space"))
	if res.IsError || len(res.Content) != 1 || res.Content[0].Text != "live evidence" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if rec.WorkspaceCalls != 1 || rec.WorkspaceFailures != 0 {
		t.Fatalf("calls=%d failures=%d", rec.WorkspaceCalls, rec.WorkspaceFailures)
	}
	if h.appCalls != 1 {
		t.Fatalf("expected one read app call, got %d", h.appCalls)
	}
}

func TestWorkspaceWideWindowIsRejectedAndCounted(t *testing.T) {
	s, _, rec := newWorkspaceTestService(t)
	args, _ := json.Marshal(map[string]any{
		"request_id": rec.RequestID, "resource": "dwork", "keyword": "12-10",
		"start": "2026-12-10T00:00:00+08:00", "end": "2026-12-15T23:59:59+08:00",
	})
	res := s.WorkspaceRead(context.Background(), rec.Key, rec.SessionID, "workspace_log_read", args)
	if !res.IsError {
		t.Fatalf("wide window should be rejected: %+v", res)
	}
	if rec.WorkspaceFailures != 1 {
		t.Fatalf("failure not counted: %d", rec.WorkspaceFailures)
	}
}

func TestWorkspaceCircuitOpensAfterThreeFailures(t *testing.T) {
	s, _, rec := newWorkspaceTestService(t)
	rec.WorkspaceFailures = MaxConsecutiveWorkspaceFailures
	res := s.WorkspaceRead(context.Background(), rec.Key, rec.SessionID, "workspace_log_read", wsArgs(t, rec.RequestID, "r"))
	if !res.IsError || !containsText(res, "circuit is open") {
		t.Fatalf("expected circuit-open result, got %+v", res)
	}
}

func TestRevokeWorkspaceStopsGuestWhenRevisionInvalid(t *testing.T) {
	s, h, rec := newWorkspaceTestService(t)
	h.checkOK = false
	err := s.RevokeWorkspace(context.Background(), assistantwire.LarkxWorkspaceRevoke{
		SenderID: assistantwire.LarkxDMSenderID(rec.SenderID), ChatID: assistantwire.LarkxDMRequestChatID(rec.ChatID),
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != stateDeclined || rec.Reason != "workspace_revoked" {
		t.Fatalf("record not declined: %+v", rec)
	}
	if len(h.stopCalls) != 1 || h.stopCalls[0] != "mac/sess_dm" {
		t.Fatalf("stop calls=%v", h.stopCalls)
	}
}

func TestReconcileWorkspaceStopsFiltersByMachine(t *testing.T) {
	s, h, rec := newWorkspaceTestService(t)
	rec.WorkspaceStopPending = true
	if err := s.ReconcileWorkspaceStops(context.Background(), "other-mac"); err != nil {
		t.Fatal(err)
	}
	if len(h.stopCalls) != 0 {
		t.Fatalf("other machine must not be stopped: %v", h.stopCalls)
	}
	if err := s.ReconcileWorkspaceStops(context.Background(), "mac"); err != nil {
		t.Fatal(err)
	}
	if len(h.stopCalls) != 1 || rec.WorkspaceStopPending {
		t.Fatalf("reconcile did not clear pending: stops=%v pending=%v", h.stopCalls, rec.WorkspaceStopPending)
	}
}

func containsText(r proto.ToolResult, sub string) bool {
	for _, c := range r.Content {
		if len(c.Text) >= len(sub) && indexOfStr(c.Text, sub) >= 0 {
			return true
		}
	}
	return false
}

func indexOfStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
