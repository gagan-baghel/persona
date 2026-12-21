//go:build !assistant_shard || assistant_todo

package assistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// spaceCloseTest has a herdr workspace w1 on "mac" with two idle agents in it, and one agent of the same folder
// outside any terminal that is not running. Its node answers worktree.status (a linked worktree with two changed
// files) and worktree.delete (recorded).
type spaceCloseTest struct {
	*fleetTest
	rows    []proto.Session
	mu      sync.Mutex
	deletes []map[string]any
}

func newSpaceCloseTest(t *testing.T) *spaceCloseTest {
	t.Helper()
	ft := newFleetTest(t)
	ft.f.mu.Lock()
	ft.f.sessions["mac"] = nil // the fake hub reaches mac's node
	ft.f.mu.Unlock()
	at := time.Now().Add(-time.Hour).UTC()
	agent := func(id, pane string) proto.Session {
		return proto.Session{MachineID: "mac", SessionID: id, Agent: "claude", Title: id, Cwd: "/home/me/code/course",
			PaneID: pane, SpaceKind: "herdr", SpaceID: "w1", SpaceName: "course", WorkspaceID: "w1",
			Status: proto.StatusIdle, State: proto.StateIdle, StartedByPersona: true, UpdatedAt: at}
	}
	outside := proto.Session{MachineID: "mac", SessionID: "outside", Agent: "claude", Title: "outside", Cwd: "/home/me/code/course",
		Status: proto.StatusOffline, State: proto.StateIdle, UpdatedAt: at}
	st := &spaceCloseTest{fleetTest: ft, rows: []proto.Session{agent("a1", "w1:p1"), agent("a2", "w1:p2"), outside}}
	ft.d.setSessions("mac", st.rows)
	ft.f.answerNode("worktree.status", func(string, json.RawMessage) (any, error) {
		return proto.WorktreeStatus{Worktree: true, Branch: "feat", Dirty: 2}, nil
	})
	ft.f.answerNode("worktree.delete", func(_ string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		st.mu.Lock()
		st.deletes = append(st.deletes, p)
		st.mu.Unlock()
		if p["preview"] == true {
			return proto.WorktreeDeletePreview{WorkspaceID: "w1", Kind: "herdr", HostID: "local", Folder: true, CloseOnly: true, PreviewToken: "node-token"}, nil
		}
		return proto.WorktreeDeleteResult{WorkspaceID: "w1", Removed: true, State: "removed"}, nil
	})
	return st
}

func (st *spaceCloseTest) post(role string, body any) (int, map[string]any) {
	st.t.Helper()
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/machines/mac/spaces/close", bytes.NewReader(b))
	r.Header.Set(RoleHeader, role)
	st.s.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		st.t.Fatalf("answer: %v %s", err, w.Body)
	}
	return w.Code, out
}

func (st *spaceCloseTest) deleteCalls() []map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]map[string]any(nil), st.deletes...)
}

var spaceCloseAll = map[string]any{"preview": true, "sessions": []string{"a1", "a2", "outside"}, "workspace_id": "w1", "kind": "herdr"}

func outcomesOf(t *testing.T, body map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	agents, _ := body["agents"].([]any)
	for _, a := range agents {
		m, _ := a.(map[string]any)
		out[m["session_id"].(string)], _ = m["outcome"].(string)
	}
	return out
}

func TestSpaceClosePreviewSaysWhatHappens(t *testing.T) {
	st := newSpaceCloseTest(t)
	code, body := st.post(roleFull, spaceCloseAll)
	if code != http.StatusOK || body["ready"] != true || body["token"] == "" || body["expires_at"] == nil {
		t.Fatalf("preview: %d %+v", code, body)
	}
	if got := outcomesOf(t, body); got["a1"] != spaceCloseWillClose || got["a2"] != spaceCloseWillClose || got["outside"] != spaceCloseWillArchive {
		t.Fatalf("outcomes: %v", got)
	}
	ws, _ := body["workspace"].(map[string]any)
	if ws["action"] != spaceCloseWorkspaceClose || ws["kind"] != "herdr" || ws["path"] != "/home/me/code/course" ||
		ws["worktree"] != true || ws["branch"] != "feat" || ws["dirty"] != float64(2) {
		t.Fatalf("workspace: %+v", ws)
	}
	if len(retiredOf(st.fleetTest)) != 0 || len(archivedIDs(t, st.s)) != 0 || len(st.deleteCalls()) != 0 {
		t.Fatal("a preview changed something")
	}
}

func TestSpaceClosePreviewRefusesAStaleList(t *testing.T) {
	st := newSpaceCloseTest(t)
	// The workspace has an Agent the request does not name: the client's list is out of date.
	code, body := st.post(roleFull, map[string]any{"preview": true, "sessions": []string{"a1"}, "workspace_id": "w1", "kind": "herdr"})
	if code != http.StatusConflict || body["code"] != "space_changed" {
		t.Fatalf("stale list: %d %+v", code, body)
	}
	if code, _ := st.post("answer", spaceCloseAll); code != http.StatusForbidden {
		t.Fatalf("answer role previewed a close: %d", code)
	}
	if code, _ := st.post(roleFull, map[string]any{"preview": true}); code != http.StatusBadRequest {
		t.Fatalf("no Agents: %d", code)
	}
}

func TestSpaceCloseABusyAgentBlocksIt(t *testing.T) {
	st := newSpaceCloseTest(t)
	busy := append([]proto.Session(nil), st.rows...)
	busy[1].Status, busy[1].State = proto.StatusWorking, proto.StateWorking
	st.d.setSessions("mac", busy)
	code, body := st.post(roleFull, spaceCloseAll)
	if code != http.StatusOK || body["ready"] != false || body["token"] != nil {
		t.Fatalf("busy preview: %d %+v", code, body)
	}
	agents := body["agents"].([]any)
	if a := agents[1].(map[string]any); a["outcome"] != spaceCloseBlocked || a["reason"] == "" {
		t.Fatalf("busy agent: %+v", a)
	}
}

func TestSpaceCloseConfirmClosesAgentsThenTheWorkspace(t *testing.T) {
	st := newSpaceCloseTest(t)
	_, preview := st.post(roleFull, spaceCloseAll)
	code, body := st.post(roleFull, map[string]any{"token": preview["token"]})
	if code != http.StatusOK || body["undo_token"] == "" || body["undo_expires_at"] == nil {
		t.Fatalf("confirm: %d %+v", code, body)
	}
	if got := outcomesOf(t, body); got["a1"] != archiveCloseClosed || got["a2"] != archiveCloseClosed || got["outside"] != archiveCloseNotRunning {
		t.Fatalf("outcomes: %v", got)
	}
	if ws, _ := body["workspace"].(map[string]any); ws["action"] != spaceCloseWorkspaceDone {
		t.Fatalf("workspace: %+v", ws)
	}
	if got := archivedIDs(t, st.s); !got["a1"] || !got["a2"] || !got["outside"] {
		t.Fatalf("archived: %v", got)
	}
	calls := st.deleteCalls()
	if len(calls) != 2 || calls[0]["preview"] != true || calls[1]["preview_token"] != "node-token" ||
		calls[0]["close_only"] != true || calls[1]["close_only"] != true || calls[1]["kind"] != "herdr" {
		t.Fatalf("worktree.delete: %+v", calls)
	}
	// A token is spent once.
	if code, body := st.post(roleFull, map[string]any{"token": preview["token"]}); code != http.StatusGone || body["code"] != "preview_expired" {
		t.Fatalf("token used twice: %d %+v", code, body)
	}
	// Undo restores every Agent the close archived, once.
	code, undone := st.post(roleFull, map[string]any{"undo_token": body["undo_token"]})
	if restored, _ := undone["restored"].([]any); code != http.StatusOK || len(restored) != 3 {
		t.Fatalf("undo: %d %+v", code, undone)
	}
	if got := archivedIDs(t, st.s); len(got) != 0 {
		t.Fatalf("still archived after undo: %v", got)
	}
	if code, body := st.post(roleFull, map[string]any{"undo_token": body["undo_token"]}); code != http.StatusGone || body["code"] != "undo_expired" {
		t.Fatalf("undo twice: %d %+v", code, body)
	}
}

func TestSpaceCloseConfirmChecksAgain(t *testing.T) {
	st := newSpaceCloseTest(t)
	_, preview := st.post(roleFull, spaceCloseAll)
	busy := append([]proto.Session(nil), st.rows...)
	busy[0].Status, busy[0].State = proto.StatusWorking, proto.StateWorking
	st.d.setSessions("mac", busy)
	if code, body := st.post(roleFull, map[string]any{"token": preview["token"]}); code != http.StatusConflict || body["code"] != "agent_busy" {
		t.Fatalf("busy since the preview: %d %+v", code, body)
	}
	if len(retiredOf(st.fleetTest)) != 0 || len(archivedIDs(t, st.s)) != 0 || len(st.deleteCalls()) != 0 {
		t.Fatal("a refused confirmation changed something")
	}
	// Another Agent joined the workspace since the preview.
	st.d.setSessions("mac", st.rows)
	_, preview = st.post(roleFull, spaceCloseAll)
	joined := append(append([]proto.Session(nil), st.rows...), st.rows[0])
	joined[3].SessionID, joined[3].PaneID = "a3", "w1:p3"
	st.d.setSessions("mac", joined)
	if code, body := st.post(roleFull, map[string]any{"token": preview["token"]}); code != http.StatusConflict || body["code"] != "space_changed" {
		t.Fatalf("joined since the preview: %d %+v", code, body)
	}
}

func TestSpaceCloseKeepsTheWorkspaceWhileAnAgentStaysOpen(t *testing.T) {
	st := newSpaceCloseTest(t)
	_, preview := st.post(roleFull, spaceCloseAll)
	st.f.mu.Lock()
	st.f.retireErr = &rpc.Error{Code: "not_retirable", Message: "this session belongs to another tool"}
	st.f.mu.Unlock()
	code, body := st.post(roleFull, map[string]any{"token": preview["token"]})
	if code != http.StatusOK {
		t.Fatalf("confirm: %d %+v", code, body)
	}
	if got := outcomesOf(t, body); got["a1"] != archiveCloseRefused || got["a2"] != archiveCloseRefused {
		t.Fatalf("outcomes: %v", got)
	}
	ws, _ := body["workspace"].(map[string]any)
	if ws["action"] != spaceCloseWorkspaceKeep || ws["reason"] == "" || len(st.deleteCalls()) != 0 {
		t.Fatalf("workspace closed under an open Agent: %+v %v", ws, st.deleteCalls())
	}
}

func TestSpaceCloseLeavesOtherEnginesWorkspacesOpen(t *testing.T) {
	st := newSpaceCloseTest(t)
	code, body := st.post(roleFull, map[string]any{"preview": true, "sessions": []string{"a1", "a2"}, "workspace_id": "w1", "kind": "orca"})
	ws, _ := body["workspace"].(map[string]any)
	if code != http.StatusOK || body["ready"] != true || ws["action"] != spaceCloseWorkspaceKeep || ws["reason"] == "" {
		t.Fatalf("orca workspace: %d %+v", code, body)
	}
	_, done := st.post(roleFull, map[string]any{"token": body["token"]})
	if done["workspace"] != nil || len(st.deleteCalls()) != 0 {
		t.Fatalf("an Orca workspace was closed: %+v", done)
	}
}
