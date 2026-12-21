package db

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func a2aWaitingTestRow(id, request, target string) A2ARow {
	return A2ARow{
		ID: id, Owner: "session:machine/source", Request: request, Context: "context",
		TargetMachine: "machine", TargetSession: target, SourceMachine: "machine", SourceSession: "source",
		State: "submitted", Body: json.RawMessage(`{"events":[{"kind":"message","state":"submitted","delivery":"queued"}]}`),
	}
}

func a2aWaitingTestCreate(t *testing.T, d *DB, id, request, target, wantState string) *A2ARow {
	t.Helper()
	row, err := d.A2ACreate(context.Background(), a2aWaitingTestRow(id, request, target))
	if err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
	if row.State != wantState {
		t.Fatalf("create %s state = %s, want %s", id, row.State, wantState)
	}
	return row
}

func a2aWaitingTestTransition(t *testing.T, d *DB, row *A2ARow, state, wantState string) *A2ARow {
	t.Helper()
	row.State = state
	var body struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(row.Body, &body); err != nil {
		t.Fatalf("decode %s body: %v", row.ID, err)
	}
	body.Events = append(body.Events, map[string]any{"kind": "status", "state": state})
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode %s body: %v", row.ID, err)
	}
	row.Body = encoded
	revision := row.Revision
	now := time.Now().UTC()
	var next *time.Time
	if state == "submitted" || state == "working" {
		next = &now
	}
	ok, err := d.A2AUpdate(context.Background(), row, now, next)
	if err != nil || !ok {
		t.Fatalf("update %s to %s: ok=%v err=%v", row.ID, state, ok, err)
	}
	if row.State != wantState || row.Revision != revision+1 {
		t.Fatalf("update %s returned state=%s revision=%d, want %s/%d", row.ID, row.State, row.Revision, wantState, revision+1)
	}
	stored, err := d.A2AGet(context.Background(), row.ID)
	if err != nil || stored == nil {
		t.Fatalf("get %s: row=%v err=%v", row.ID, stored, err)
	}
	if stored.State != wantState {
		t.Fatalf("update %s to %s stored state = %s, want %s", row.ID, state, stored.State, wantState)
	}
	return stored
}

func TestA2AWaitingStatesDoNotBlockNewWork(t *testing.T) {
	d := open(t)
	for _, waiting := range []string{"input_required", "auth_required"} {
		t.Run(waiting, func(t *testing.T) {
			target := "target-new-" + waiting
			head := a2aWaitingTestCreate(t, d, "head-"+waiting, "request-head-"+waiting, target, "submitted")
			head = a2aWaitingTestTransition(t, d, head, waiting, waiting)

			a2aWaitingTestCreate(t, d, "next-"+waiting, "request-next-"+waiting, target, "submitted")
			storedHead, err := d.A2AGet(context.Background(), head.ID)
			if err != nil || storedHead.State != waiting {
				t.Fatalf("parked head = %+v, err=%v; want state %s", storedHead, err, waiting)
			}
		})
	}
}

func TestA2AEnteringInputWaitPromotesAlreadyQueuedWork(t *testing.T) {
	d := open(t)
	target := "target-promote-on-wait"
	head := a2aWaitingTestCreate(t, d, "wait-head", "wait-head-request", target, "submitted")
	next := a2aWaitingTestCreate(t, d, "wait-next", "wait-next-request", target, "queued")

	head = a2aWaitingTestTransition(t, d, head, "input_required", "input_required")
	storedNext, err := d.A2AGet(context.Background(), next.ID)
	if err != nil || storedNext.State != "submitted" {
		t.Fatalf("queued successor = %+v, err=%v; want submitted", storedNext, err)
	}
}

func TestA2AWorkingTaskStillSerializesTarget(t *testing.T) {
	d := open(t)
	target := "target-working"
	head := a2aWaitingTestCreate(t, d, "working-head", "working-head-request", target, "submitted")
	head = a2aWaitingTestTransition(t, d, head, "working", "working")
	next := a2aWaitingTestCreate(t, d, "working-next", "working-next-request", target, "queued")

	head = a2aWaitingTestTransition(t, d, head, "completed", "completed")
	storedNext, err := d.A2AGet(context.Background(), next.ID)
	if err != nil || storedNext.State != "submitted" {
		t.Fatalf("successor after completion = %+v, err=%v; want submitted", storedNext, err)
	}
}

func TestA2AParkedTaskAnswerResumesAndCompletes(t *testing.T) {
	d := open(t)
	target := "target-resume"
	head := a2aWaitingTestCreate(t, d, "resume-head", "resume-head-request", target, "submitted")
	head = a2aWaitingTestTransition(t, d, head, "input_required", "input_required")

	head = a2aWaitingTestTransition(t, d, head, "submitted", "submitted")
	head = a2aWaitingTestTransition(t, d, head, "working", "working")
	a2aWaitingTestTransition(t, d, head, "completed", "completed")
}

func TestA2AParkedAnswerQueuesBehindRunningTask(t *testing.T) {
	d := open(t)
	for _, tc := range []struct {
		waiting, resume, promoted string
	}{
		{waiting: "input_required", resume: "submitted", promoted: "submitted"},
		{waiting: "auth_required", resume: "working", promoted: "working"},
	} {
		t.Run(tc.waiting, func(t *testing.T) {
			target := "target-resume-busy-" + tc.waiting
			head := a2aWaitingTestCreate(t, d, "busy-parked-"+tc.waiting, "busy-parked-request-"+tc.waiting, target, "submitted")
			head = a2aWaitingTestTransition(t, d, head, tc.waiting, tc.waiting)
			running := a2aWaitingTestCreate(t, d, "busy-running-"+tc.waiting, "busy-running-request-"+tc.waiting, target, "submitted")
			running = a2aWaitingTestTransition(t, d, running, "working", "working")

			head = a2aWaitingTestTransition(t, d, head, tc.resume, "queued")
			running = a2aWaitingTestTransition(t, d, running, "completed", "completed")
			storedHead, err := d.A2AGet(context.Background(), head.ID)
			if err != nil || storedHead.State != tc.promoted {
				t.Fatalf("resumed task after running task completed = %+v, err=%v; want %s", storedHead, err, tc.promoted)
			}
			if storedHead.State == "submitted" {
				storedHead = a2aWaitingTestTransition(t, d, storedHead, "working", "working")
			}
			a2aWaitingTestTransition(t, d, storedHead, "completed", "completed")
		})
	}
}

func TestA2AWaitingParticipants(t *testing.T) {
	d := open(t)
	row := a2aWaitingTestCreate(t, d, "sample", "request", "worker", "submitted")
	a2aWaitingTestTransition(t, d, row, "input_required", "input_required")
	refs := []A2AParticipant{{"session:machine/source", "machine", "source"}, {"session:machine/worker", "machine", "worker"}, {"session:other/worker", "other", "worker"}}
	got, err := d.A2AWaitingParticipants(t.Context(), refs)
	if err != nil || len(got) != 2 || !slices.Contains(got, refs[0]) || !slices.Contains(got, refs[1]) {
		t.Fatal(got, err)
	}
}
