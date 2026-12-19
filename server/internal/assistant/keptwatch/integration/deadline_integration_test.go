package integration_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/keptwatch"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// These tests cover PR-B's wake_by deadline behavior end to end through the real assistant.Service tool path and
// the in-memory durable store harness shared with integration_test.go. The production floor MinWakeBy is 1m; the
// tests shorten that variable (the same test knob convention as keptwatch.Window) and use second-scale deadlines
// so the real durable timers fire quickly and deterministically under -race.

func shortDeadlineFloor(t *testing.T) {
	t.Helper()
	old := keptwatch.MinWakeBy
	keptwatch.MinWakeBy = 10 * time.Millisecond
	t.Cleanup(func() { keptwatch.MinWakeBy = old })
}

func deadlineIdleSession(id string) proto.Session {
	return proto.Session{SessionID: id, MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: id}
}

func deadlineWorkingSession(id string) proto.Session {
	return proto.Session{SessionID: id, MachineID: "server", Assistant: true, Status: proto.StatusWorking, Title: id}
}

func newDeadlineService(t *testing.T, sessions ...proto.Session) (*assistant.Service, *quietTestHub, *instrumentedLaterStore) {
	t.Helper()
	st := newInstrumentedLaterStore()
	svc, hub := newTestService(st, sessions...)
	return svc, hub, st
}

func deadlineToolSend(t *testing.T, svc *assistant.Service, from, argsJSON string) string {
	t.Helper()
	res := svc.Tool(context.Background(), assistant.ToolCall{
		MachineID: "server", SessionID: from, Name: "conversation_send",
		Arguments: json.RawMessage(argsJSON),
	})
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("conversation_send %s failed: %+v", argsJSON, res)
	}
	return res.Content[0].Text
}

func deadlineFanoutWaits(t *testing.T, st *instrumentedLaterStore) []schedule.DelayedWait {
	t.Helper()
	var doc schedule.DelayedWaitDoc
	ok, err := st.Setting(context.Background(), schedule.DelayedWaitsKey, &doc)
	if err != nil {
		t.Fatalf("read delayed waits: %v", err)
	}
	if !ok {
		return nil
	}
	var out []schedule.DelayedWait
	for _, w := range doc.Waits {
		if w.Kind == schedule.DelayedFanoutWake {
			out = append(out, w)
		}
	}
	return out
}

func hubSendCount(h *quietTestHub, sid string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sent[sid])
}

func hubSentContains(h *quietTestHub, sid, marker string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, text := range h.sent[sid] {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func hubMarkerSendCount(h *quietTestHub, sid, marker string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, text := range h.sent[sid] {
		if strings.Contains(text, marker) {
			n++
		}
	}
	return n
}

// waitUntilDeadline polls with a ticker (no time.Sleep, so the sleep ratchet stays at zero for this file).
func waitUntilDeadline(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", msg)
		}
	}
}

func gracePasses(d time.Duration) { <-time.After(d) }

// An unread wake_by message fires the target exactly once at the deadline, persists wake_at/not_before, and
// clears the Later row and the durable wait. Both wake:false+wake_by and omitted wake behave the same.
func TestWakeByFiresOnceWhenTargetStaysIdle(t *testing.T) {
	shortDeadlineFloor(t)

	t.Run("wake false plus wake_by", func(t *testing.T) {
		svc, hub, st := newDeadlineService(t, deadlineIdleSession("main"), deadlineIdleSession("lead3"))
		answer := deadlineToolSend(t, svc, "main",
			`{"id":"lead3","text":"bt2 deadline hello one","wake":false,"wake_by":"1s"}`)
		if !strings.Contains(answer, "Kept for") || !strings.Contains(answer, "wake deadline") {
			t.Fatalf("deadline receipt missing the deadline promise: %q", answer)
		}
		rows := st.itemsForConv("lead3")
		if len(rows) != 1 || !rows[0].DeferredWake || rows[0].LookBy.IsZero() {
			t.Fatalf("row must be a deferred deadline with LookBy: %+v", rows)
		}
		if !strings.Contains(string(rows[0].Payload), `"wake_at"`) || strings.Contains(string(rows[0].Payload), `"no_wake":true`) {
			t.Fatalf("payload must carry wake_at and not no_wake: %s", rows[0].Payload)
		}
		waits := deadlineFanoutWaits(t, st)
		if len(waits) != 1 || waits[0].Fanout.Target != "lead3" || waits[0].Fanout.NotBefore.IsZero() {
			t.Fatalf("deadline durable wait wrong: %+v", waits)
		}

		waitUntilDeadline(t, 10*time.Second, func() bool {
			return hubSentContains(hub, "lead3", "bt2 deadline hello one")
		}, "deadline wake delivery")
		waitUntilDeadline(t, 5*time.Second, func() bool {
			return len(st.itemsForConv("lead3")) == 0 && len(deadlineFanoutWaits(t, st)) == 0
		}, "Later row and delayed wait cleared after promotion")
		gracePasses(500 * time.Millisecond)
		if n := hubSendCount(hub, "lead3"); n != 1 {
			t.Fatalf("lead3 received %d sends, want exactly 1", n)
		}
	})

	t.Run("wake omitted with wake_by", func(t *testing.T) {
		svc, hub, st := newDeadlineService(t, deadlineIdleSession("main"), deadlineIdleSession("lead4"))
		answer := deadlineToolSend(t, svc, "main",
			`{"id":"lead4","text":"bt2 deadline hello two","wake_by":"1s"}`)
		if !strings.Contains(answer, "wake deadline") {
			t.Fatalf("omitted-wake receipt wrong: %q", answer)
		}
		waitUntilDeadline(t, 10*time.Second, func() bool {
			return hubSentContains(hub, "lead4", "bt2 deadline hello two")
		}, "omitted-wake deadline delivery")
		waitUntilDeadline(t, 5*time.Second, func() bool {
			return len(st.itemsForConv("lead4")) == 0
		}, "Later row cleared")
		gracePasses(500 * time.Millisecond)
		if n := hubSendCount(hub, "lead4"); n != 1 {
			t.Fatalf("lead4 received %d sends, want exactly 1", n)
		}
	})
}

// If the target wakes naturally before the deadline (here via another conversation's send, the same
// withRelayLater carry path a scheduled/manager dispatch uses), the deadline message is piggybacked and the
// durable wait is cancelled; after the deadline passes there is no second, empty wake.
func TestWakeByAutoCancelledOnNaturalWake(t *testing.T) {
	shortDeadlineFloor(t)
	svc, hub, st := newDeadlineService(t,
		deadlineIdleSession("main"), deadlineIdleSession("lead1"), deadlineIdleSession("lead3"))

	deadlineToolSend(t, svc, "main",
		`{"id":"lead3","text":"bt3 deadline from main","wake_by":"2s"}`)
	// A different conversation wakes lead3 immediately; its send carries the kept deadline message.
	deadlineToolSend(t, svc, "lead1", `{"id":"lead3","text":"bt3 natural ping"}`)

	waitUntilDeadline(t, 10*time.Second, func() bool {
		return hubSentContains(hub, "lead3", "bt3 deadline from main") &&
			hubSentContains(hub, "lead3", "bt3 natural ping")
	}, "natural wake carrying the deadline message")
	waitUntilDeadline(t, 5*time.Second, func() bool {
		return len(deadlineFanoutWaits(t, st)) == 0
	}, "deadline wait cancelled by the natural consumption")
	// Outlive the 2s deadline: a failed cancellation would fire a second wake.
	gracePasses(2600 * time.Millisecond)
	if n := hubSendCount(hub, "lead3"); n != 1 {
		t.Fatalf("lead3 sends after natural wake = %d, want 1 (zero double-wake)", n)
	}
	if rows := st.itemsForConv("lead3"); len(rows) != 0 {
		t.Fatalf("deadline row not consumed by the natural wake: %+v", rows)
	}
}

// Multiple deadline messages for one (sender, target) share one wait shortened to the
// earliest deadline and coalesce into a single wake that carries the later message; across senders, the earlier
// sender's wake carries and cancels the other sender's deadline wait (one wake for the target).
func TestWakeByMultiMessageShortenAndCoalesce(t *testing.T) {
	shortDeadlineFloor(t)

	t.Run("same sender shortens and coalesces", func(t *testing.T) {
		svc, hub, st := newDeadlineService(t, deadlineIdleSession("main"), deadlineIdleSession("lead3"))
		deadlineToolSend(t, svc, "main", `{"id":"lead3","text":"bt4 first later deadline","wake_by":"3s"}`)
		deadlineToolSend(t, svc, "main", `{"id":"lead3","text":"bt4 second earlier deadline","wake_by":"1s"}`)

		waits := deadlineFanoutWaits(t, st)
		if len(waits) != 1 {
			t.Fatalf("same pair must share one wait, got %d: %+v", len(waits), waits)
		}
		waitUntilDeadline(t, 10*time.Second, func() bool {
			return hubSentContains(hub, "lead3", "bt4 second earlier deadline") &&
				hubSentContains(hub, "lead3", "bt4 first later deadline")
		}, "coalesced wake carrying both deadline messages")
		waitUntilDeadline(t, 5*time.Second, func() bool {
			return len(st.itemsForConv("lead3")) == 0 && len(deadlineFanoutWaits(t, st)) == 0
		}, "all rows and the re-armed wait settled")
		gracePasses(700 * time.Millisecond)
		if n := hubSendCount(hub, "lead3"); n != 1 {
			t.Fatalf("lead3 sends = %d, want one coalesced wake", n)
		}
	})

	t.Run("different senders merge and cancel", func(t *testing.T) {
		svc, hub, st := newDeadlineService(t,
			deadlineIdleSession("main"), deadlineIdleSession("lead1"), deadlineIdleSession("lead3"))
		deadlineToolSend(t, svc, "main", `{"id":"lead3","text":"bt4 sender A deadline","wake_by":"2s"}`)
		deadlineToolSend(t, svc, "lead1", `{"id":"lead3","text":"bt4 sender B deadline","wake_by":"4s"}`)

		waitUntilDeadline(t, 10*time.Second, func() bool {
			return hubSentContains(hub, "lead3", "bt4 sender A deadline") &&
				hubSentContains(hub, "lead3", "bt4 sender B deadline")
		}, "A's wake carrying B's later deadline message")
		waitUntilDeadline(t, 5*time.Second, func() bool {
			return len(deadlineFanoutWaits(t, st)) == 0
		}, "both sender waits cancelled")
		// Outlive B's 4s deadline.
		gracePasses(4200 * time.Millisecond)
		if n := hubSendCount(hub, "lead3"); n != 1 {
			t.Fatalf("lead3 sends across senders = %d, want exactly 1", n)
		}
	})
}

// A deadline that matures while the target is running a turn promotes into relayState.Queue and waits
// (drainRelays busy gate); once the target is idle and a drain is triggered, the message is delivered once.
func TestWakeByDeadlineHitsBusyTargetAndDrainsOnIdle(t *testing.T) {
	shortDeadlineFloor(t)
	svc, hub, st := newDeadlineService(t,
		deadlineIdleSession("main"), deadlineIdleSession("lead1"), deadlineWorkingSession("lead3"))

	deadlineToolSend(t, svc, "main", `{"id":"lead3","text":"bt6 busy marker","wake_by":"1s"}`)

	// The deadline matures while lead3 is Working: the message must be queued, not sent.
	waitUntilDeadline(t, 10*time.Second, func() bool {
		return strings.Contains(string(st.relaySettingRaw()), "bt6 busy marker")
	}, "promoted message persisted into relay queue")
	gracePasses(800 * time.Millisecond)
	if n := hubSendCount(hub, "lead3"); n != 0 {
		t.Fatalf("busy target received %d sends before idle, want 0", n)
	}

	// Target turns idle; a new relay into it triggers drainRelays and the queued deadline message goes out.
	hub.mu.Lock()
	hub.sessions = []proto.Session{
		deadlineIdleSession("main"), deadlineIdleSession("lead1"), deadlineIdleSession("lead3"),
	}
	hub.mu.Unlock()
	deadlineToolSend(t, svc, "lead1", `{"id":"lead3","text":"bt6 idle trigger"}`)

	waitUntilDeadline(t, 10*time.Second, func() bool {
		return hubSentContains(hub, "lead3", "bt6 busy marker")
	}, "queued deadline delivered after target idle")
	if n := hubMarkerSendCount(hub, "lead3", "bt6 busy marker"); n != 1 {
		t.Fatalf("busy-deferred marker delivered %d times, want 1", n)
	}
}

// Persistence across a manager rebuild: the relay row with wake_at and the durable wait with
// not_before survive in the shared store; a freshly built Service on the same store hydrates them and cancels the
// wait when the target wakes naturally (the schedule package test covers RestoreDelayedWaits re-arming).
func TestWakeBySurvivesManagerRebuildAndCancels(t *testing.T) {
	shortDeadlineFloor(t)
	svc1, hub1, st := newDeadlineService(t, deadlineIdleSession("main"), deadlineIdleSession("lead3"))
	// A long deadline so svc1's own timer does not fire during the test; the records are what the rebuild reads.
	deadlineToolSend(t, svc1, "main", `{"id":"lead3","text":"bt7 durable across restart","wake_by":"2h"}`)

	rows := st.itemsForConv("lead3")
	if len(rows) != 1 || !strings.Contains(string(rows[0].Payload), `"wake_at"`) {
		t.Fatalf("durable wake_by row missing: %+v", rows)
	}
	waits := deadlineFanoutWaits(t, st)
	if len(waits) != 1 || waits[0].Fanout.NotBefore.IsZero() {
		t.Fatalf("durable deadline wait missing NotBefore: %+v", waits)
	}

	// Rebuild the manager on the same durable store (the existing harness's restart pattern).
	svc2, hub2 := newTestService(st, deadlineIdleSession("main"), deadlineIdleSession("lead3"))
	deadlineToolSend(t, svc2, "main", `{"id":"lead3","text":"bt7 natural after rebuild","wake":true}`)

	waitUntilDeadline(t, 10*time.Second, func() bool {
		return hubSentContains(hub2, "lead3", "bt7 durable across restart") &&
			hubSentContains(hub2, "lead3", "bt7 natural after rebuild")
	}, "rebuilt manager carries the durable deadline message")
	waitUntilDeadline(t, 5*time.Second, func() bool {
		return len(deadlineFanoutWaits(t, st)) == 0 && len(st.itemsForConv("lead3")) == 0
	}, "rebuilt manager settles and cancels the durable wait")
	gracePasses(300 * time.Millisecond)
	if n := hubSendCount(hub1, "lead3"); n != 0 {
		t.Fatalf("first manager's long deadline timer produced %d sends during the test", n)
	}
}

// A deadline promotion that hits the permanent hop cap is refused without retrying forever: the wait is
// completed, the message stays in Later with DeferredWake cleared and its deadline-anchored LookBy, and a
// wake_refused kept note is recorded for the sender; the receiver is not woken.
func TestWakeByRefusedByHopLimitRecordsNotice(t *testing.T) {
	shortDeadlineFloor(t)
	st := newInstrumentedLaterStore()
	// relayMaxHops is 3 in package assistant; seed the sender's hop ledger at the cap with a fresh At (hop memory is 1h).
	relayBlob, err := json.Marshal(map[string]any{
		"hops": map[string]any{
			"main": map[string]any{"hop": 3, "at": time.Now().UTC().Format(time.RFC3339)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	st.seedRawSetting(testRelaySettingKey, relayBlob)
	svc, hub := newTestService(st, deadlineIdleSession("main"), deadlineIdleSession("lead3"))

	deadlineToolSend(t, svc, "main", `{"id":"lead3","text":"bt8 hop refusal marker","wake_by":"1s"}`)

	waitUntilDeadline(t, 10*time.Second, func() bool {
		return len(deadlineFanoutWaits(t, st)) == 0
	}, "refused deadline wait completed without retry loop")
	gracePasses(500 * time.Millisecond)

	if n := hubSendCount(hub, "lead3"); n != 0 {
		t.Fatalf("hop-refused deadline woke the receiver %d times", n)
	}
	rows := st.itemsForConv("lead3")
	if len(rows) != 1 {
		t.Fatalf("refused message must stay kept, rows=%d", len(rows))
	}
	if rows[0].DeferredWake {
		t.Fatal("permanent refusal must clear DeferredWake so the wake is not retried")
	}
	if rows[0].LookBy.IsZero() {
		t.Fatal("refused message keeps a LookBy for the kept-watch sweep")
	}
	if !strings.Contains(string(rows[0].Payload), "bt8 hop refusal marker") {
		t.Fatalf("refused row payload lost the message: %s", rows[0].Payload)
	}
	raw := st.relaySettingRaw()
	if !strings.Contains(string(raw), keptwatch.WakeRefused) || !strings.Contains(string(raw), "bt8 hop refusal marker") {
		t.Fatalf("wake_refused note for the sender missing from relay state: %s", raw)
	}
}
