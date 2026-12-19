//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestMachineHandoffBackgroundJob(t *testing.T) {
	ctx := context.Background()
	store := scheduleStore(t)
	e, _, _ := setupHandoffFixture(t, store, "claude", "claude", "acceptEdits", proto.Session{
		SessionID: "agent01", Title: "Prepare notes", Status: proto.StatusIdle, State: proto.StateIdle,
	})
	manualTodo, err := e.s.createTodo(ctx, "Review the queue", "Finish reviewing the queue.", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.linkTodoAgent(ctx, manualTodo.ID, "box", "agent02", manualTodo.Title, "/code/app", "claude"); err != nil {
		t.Fatal(err)
	}
	e.sessions("box", proto.Session{SessionID: "agent01", Cwd: "/code/unavailable", Title: "Prepare notes", Agent: "claude", Launcher: "claude",
		PermissionMode: "acceptEdits", Status: proto.StatusIdle, State: proto.StateIdle},
		proto.Session{SessionID: "agent02", Cwd: "/code/app", Title: manualTodo.Title, Agent: "claude", Launcher: "claude",
			PermissionMode: "acceptEdits", Status: proto.StatusIdle, State: proto.StateIdle})
	e.f.devices = []Device{{ID: "box", Name: "Original computer"}, {ID: "server", Name: "Backup computer", Online: true, Reachable: true}}
	e.f.nodes["workspace.resolve"] = func(_ string, raw json.RawMessage) (any, error) {
		var input struct {
			Path string
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		return proto.Workspace{Cwd: input.Path, Available: input.Path != "/code/unavailable"}, nil
	}
	in := assistantwire.MachineHandoffRequest{
		RequestID: assistantwire.MachineHandoffRequestID(randomHex(16)), SourceMachineID: "box", TargetMachineID: "server",
		SessionIds: []wireids.SessionID{"agent02", "agent01"},
	}
	request, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	post := func(role string, body []byte) (FeedItem, assistantwire.MachineHandoffJob, int) {
		t.Helper()
		w := todoHandoffHTTPReq(t, e.s, "POST", "/api/v1/assistant/machine-handoffs", string(body), role)
		var item FeedItem
		var job assistantwire.MachineHandoffJob
		if w.Code == http.StatusAccepted {
			if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(item.Body, &job); err != nil {
				t.Fatal(err)
			}
		}
		return item, job, w.Code
	}
	if _, _, status := post(roleExtension, request); status != http.StatusForbidden {
		t.Fatalf("extension status %d", status)
	}
	badID := strings.Replace(string(request), in.RequestID.String(), "invalid-request-id", 1)
	if _, _, status := post("", []byte(badID)); status != http.StatusBadRequest {
		t.Fatalf("invalid request ID status %d", status)
	}
	bad := strings.Replace(string(request), "agent02", "agent01", 1)
	if _, _, status := post("", []byte(bad)); status != http.StatusBadRequest {
		t.Fatalf("duplicate Agent status %d", status)
	}
	item, job, status := post("", request)
	if status != http.StatusAccepted || item.ID != assistantwire.MachineHandoffFeedKind+"_"+in.RequestID.String() ||
		item.Conversation != "m1" || len(job.Items) != 2 || job.State != assistantwire.MachineHandoffStatePending {
		t.Fatalf("queued request: status=%d item=%+v job=%+v", status, item, job)
	}
	if job.Items[0].TodoID != wireids.TodoID(manualTodo.ID) {
		t.Fatalf("manual to-do was not queued: %+v", job.Items[0])
	}
	for _, it := range job.Items {
		if it.State != assistantwire.MachineHandoffItemStateWaitingForSource {
			t.Fatalf("offline item: %+v", it)
		}
	}
	if replay, _, status := post("", request); status != http.StatusAccepted || replay.ID != item.ID {
		t.Fatalf("duplicate request: status=%d item=%+v", status, replay)
	}
	replaced := strings.Replace(string(request), "agent02", "other-agent", 1)
	if _, _, status := post("", []byte(replaced)); status != http.StatusConflict {
		t.Fatalf("same request ID with a different selection: status=%d", status)
	}

	row, err := store.FeedItem(ctx, item.ID)
	if err != nil || row == nil {
		t.Fatalf("stored job=%+v, err=%v", row, err)
	}
	e.s.machineHandoff().AdvanceForTest(ctx, store, *row)
	if len(e.f.starts) != 0 {
		t.Fatalf("started work while the source was offline: %+v", e.f.starts)
	}

	e.f.devices[0].Online, e.f.devices[0].Reachable = true, true
	e.s.machineHandoff().AdvanceForTest(ctx, store, *row)
	reloaded, job, status := post("", request)
	if status != http.StatusAccepted || reloaded.ID != item.ID || !reloaded.At.Equal(row.At) ||
		job.State != assistantwire.MachineHandoffStateFinished || job.Moved != 1 || job.Failed != 1 ||
		job.Items[0].State != assistantwire.MachineHandoffItemStateMoved || job.Items[0].TargetSessionID == "" ||
		job.Items[1].Reason != assistantwire.MachineHandoffReasonWorkspaceUnavailable {
		t.Fatalf("updated summary: status=%d item=%+v job=%+v", status, reloaded, job)
	}
	if moved, ok := e.s.openTodoOfAgent("server", job.Items[0].TargetSessionID.String()); !ok || moved.ID != manualTodo.ID {
		t.Fatalf("replacement Agent is not linked to the manual to-do: %+v", moved)
	}
	if handoff := e.s.latestTodoContextHandoff(ctx, manualTodo.ID); handoff == nil || handoff.BriefRevision == "" {
		t.Fatalf("manual to-do handoff has no scope revision: %+v", handoff)
	}
	if len(e.f.starts) != 1 || len(e.f.sends) != 0 {
		t.Fatalf("got %d target starts and %d main sends", len(e.f.starts), len(e.f.sends))
	}
	updates, err := store.FeedPage(ctx, "m1", row.At, time.Now().Add(time.Second), time.Time{}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	updatesForMove := 0
	for _, update := range updates {
		if update.ID == row.ID {
			updatesForMove++
		}
	}
	if updatesForMove != 1 {
		t.Fatalf("reconnect feed returned %d updates for the move, want one", updatesForMove)
	}
	pending, err := store.PendingMachineHandoffs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, maybe := range pending {
		if maybe.ID == row.ID {
			t.Fatalf("a completed move is still scheduled: %+v", maybe)
		}
	}
}

func TestMachineHandoffInterruptedAttemptDoesNotRestartAgent(t *testing.T) {
	ctx := context.Background()
	store := scheduleStore(t)
	e := newThreadEnv(t, store)
	todo, err := e.s.createTaskTodo(ctx, "Review the notes", "Check the notes for omissions.", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.linkTodoAgent(ctx, todo.ID, "box", "interrupted-agent", todo.Title, "/code/notes", "claude"); err != nil {
		t.Fatal(err)
	}
	in := assistantwire.MachineHandoffRequest{
		RequestID: assistantwire.MachineHandoffRequestID(randomHex(16)), SourceMachineID: "box", TargetMachineID: "server",
		SessionIds: []wireids.SessionID{"interrupted-agent"},
	}
	item, _, err := e.s.machineHandoff().EnqueueForTest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	job := assistantwire.MachineHandoffJob{}
	if err := json.Unmarshal(item.Body, &job); err != nil {
		t.Fatal(err)
	}
	job.Items[0].State = assistantwire.MachineHandoffItemStateMoving
	job.Items[0].AttemptUntil = time.Now().Add(-time.Minute)
	row := db.FeedRow{ID: item.ID, Conversation: item.Conversation, At: item.At, Kind: item.Kind, Body: item.Body}
	if !e.s.machineHandoff().SaveStepForTest(ctx, store, &row, &job) {
		t.Fatal("could not persist the in-flight attempt")
	}
	// An expired lease with no delivery record is uncertain. The source must never be stopped or restarted by a retry.
	e.s.machineHandoff().AdvanceForTest(ctx, store, row)
	replayed, _, err := e.s.machineHandoff().EnqueueForTest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(replayed.Body, &job); err != nil {
		t.Fatal(err)
	}
	if job.Unconfirmed != 1 || job.State != assistantwire.MachineHandoffStateFinished || len(e.f.starts) != 0 {
		t.Fatalf("interrupted attempt=%+v, starts=%+v", job, e.f.starts)
	}
}
