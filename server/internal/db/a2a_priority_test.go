package db

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestParseA2ACreateMeta(t *testing.T) {
	if m := parseA2ACreateMeta(nil); m.urgent() || m.PriorityQueue || m.UrgentInterrupt || m.QueueAlertMinutes != 0 {
		t.Fatalf("empty body meta = %+v, want zero", m)
	}
	raw := json.RawMessage(`{"priority":"urgent","priority_queue":true,"urgent_interrupt":true,"interrupt":true,"queue_alert_minutes":10}`)
	m := parseA2ACreateMeta(raw)
	if !m.urgent() || !m.PriorityQueue || !m.UrgentInterrupt || !m.Interrupt || m.QueueAlertMinutes != 10 {
		t.Fatalf("parsed urgent meta = %+v", m)
	}
	ownerOnly := parseA2ACreateMeta(json.RawMessage(`{"owner_authorized":true}`))
	if !ownerOnly.urgent() {
		t.Fatalf("owner_authorized meta must be urgent: %+v", ownerOnly)
	}
	normal := parseA2ACreateMeta(json.RawMessage(`{"priority":"normal"}`))
	if normal.urgent() {
		t.Fatalf("normal meta must not be urgent: %+v", normal)
	}
}

func TestA2APriorityQueueAndUnsentHeadPreemption(t *testing.T) {
	d := open(t)
	ctx := context.Background()

	mkBody := func(priority string, ownerAuth, prioQ bool) json.RawMessage {
		b, _ := json.Marshal(map[string]any{
			"wake":             true,
			"priority":         priority,
			"owner_authorized": ownerAuth,
			"priority_queue":   prioQ,
			"events":           []map[string]any{{"seq": 1, "message_id": "m", "kind": "message", "delivery": "queued"}},
		})
		return b
	}

	// 1. Default-off (priority_queue=false): strictly FIFO promotion.
	baseRow := func(id, req, target string, body json.RawMessage) A2ARow {
		return A2ARow{
			ID: id, Owner: "session:mac/src", Request: req, Context: "ctx",
			TargetMachine: "mac", TargetSession: target, SourceMachine: "mac", SourceSession: "src",
			State: "submitted", Body: body,
		}
	}
	t1, err := d.A2ACreate(ctx, baseRow("fifo-1", "r1", "t-fifo", mkBody("", false, false)))
	if err != nil || t1.State != "submitted" {
		t.Fatalf("fifo-1 = %+v, %v", t1, err)
	}
	t2, err := d.A2ACreate(ctx, baseRow("fifo-2", "r2", "t-fifo", mkBody("", false, false)))
	if err != nil || t2.State != "queued" {
		t.Fatalf("fifo-2 = %+v, %v", t2, err)
	}
	t3, err := d.A2ACreate(ctx, baseRow("fifo-3", "r3", "t-fifo", mkBody("p0", true, false)))
	if err != nil || t3.State != "queued" {
		t.Fatalf("fifo-3 (priority_queue=false) = %+v, %v", t3, err)
	}
	t1.State = "completed"
	if ok, err := d.A2AUpdate(ctx, t1, time.Now().UTC(), nil); err != nil || !ok {
		t.Fatalf("complete fifo-1: ok=%v err=%v", ok, err)
	}
	got2, _ := d.A2AGet(ctx, "fifo-2")
	got3, _ := d.A2AGet(ctx, "fifo-3")
	if got2.State != "submitted" || got3.State != "queued" {
		t.Fatalf("default-off promotion broke FIFO: fifo-2=%s fifo-3=%s", got2.State, got3.State)
	}

	// 2. Opt-in priority_queue=true: urgent preempts unsent normal submitted head atomically,
	// and terminal completion promotes p0/owner_authorized > urgent > normal (FIFO within tier).
	n1, err := d.A2ACreate(ctx, baseRow("pq-n1", "pn1", "t-pq", mkBody("", false, true)))
	if err != nil || n1.State != "submitted" {
		t.Fatalf("pq-n1 = %+v, %v", n1, err)
	}
	u1, err := d.A2ACreate(ctx, baseRow("pq-u1", "pu1", "t-pq", mkBody("urgent", false, true)))
	if err != nil || u1.State != "submitted" {
		t.Fatalf("urgent should preempt unsent normal head: pq-u1=%+v err=%v", u1, err)
	}
	demoted, _ := d.A2AGet(ctx, "pq-n1")
	if demoted.State != "queued" {
		t.Fatalf("pq-n1 state = %s, want queued after urgent head preemption", demoted.State)
	}
	// While u1 is active (submitted urgent), queue u2 (urgent) then p0 (p0).
	u2, err := d.A2ACreate(ctx, baseRow("pq-u2", "pu2", "t-pq", mkBody("urgent", false, true)))
	if err != nil || u2.State != "queued" {
		t.Fatalf("pq-u2 = %+v, %v", u2, err)
	}
	p0, err := d.A2ACreate(ctx, baseRow("pq-p0", "pp0", "t-pq", mkBody("p0", false, true)))
	if err != nil || p0.State != "queued" {
		t.Fatalf("pq-p0 = %+v, %v", p0, err)
	}
	// Complete u1 -> p0 promotes first ahead of u2 and n1!
	u1.State = "completed"
	if ok, err := d.A2AUpdate(ctx, u1, time.Now().UTC(), nil); err != nil || !ok {
		t.Fatalf("complete pq-u1: ok=%v err=%v", ok, err)
	}
	gotP0, _ := d.A2AGet(ctx, "pq-p0")
	gotU2, _ := d.A2AGet(ctx, "pq-u2")
	if gotP0.State != "submitted" || gotU2.State != "queued" {
		t.Fatalf("after u1 complete: p0=%s u2=%s, want submitted/queued", gotP0.State, gotU2.State)
	}
	// Complete p0 -> u2 promotes next ahead of n1!
	gotP0.State = "completed"
	if ok, err := d.A2AUpdate(ctx, gotP0, time.Now().UTC(), nil); err != nil || !ok {
		t.Fatalf("complete pq-p0: ok=%v err=%v", ok, err)
	}
	gotU2, _ = d.A2AGet(ctx, "pq-u2")
	gotN1, _ := d.A2AGet(ctx, "pq-n1")
	if gotU2.State != "submitted" || gotN1.State != "queued" {
		t.Fatalf("after p0 complete: u2=%s n1=%s, want submitted/queued", gotU2.State, gotN1.State)
	}
}
