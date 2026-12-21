package inturn

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

type testDevice struct {
	enabled bool
	events  []devicewire.NodeEvent
}

func (d *testDevice) NodeAnnounced(id, capability string) bool {
	return d.enabled && capability == nodeproto.InTurnHook
}
func (d *testDevice) Notify(e devicewire.NodeEvent) { d.events = append(d.events, e) }
func TestSignalOnlyToSupportingNode(t *testing.T) {
	d := new(testDevice)
	var b Book[string]
	b.Signal(d, "machine", "chat", func() bool { return true })
	if len(d.events) != 0 {
		t.Fatal("legacy node received a hook event")
	}
	d.enabled = true
	b.Signal(d, "machine", "chat", func() bool { return true })
	if len(d.events) != 1 || d.events[0].MachineID != "machine" || d.events[0].Event != assistantwire.EventInTurn || string(d.events[0].Params) != `{"session_id":"chat","pending":true}` {
		t.Fatal(d.events)
	}
}

func TestHookClaimExcludesConcurrentToolsAndExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b Book[string]
		var claimed, committed, restored atomic.Int32
		expired := make(chan struct{})
		req := assistantwire.InTurnQuery{SessionID: "chat", Used: 31}
		take := func(budget int) (string, bool, func(bool)) {
			if budget != MaxInlineToolResultBytes-31 {
				t.Errorf("budget %d", budget)
			}
			claimed.Add(1)
			return "block", false, func(ok bool) {
				if ok {
					committed.Add(1)
				} else {
					restored.Add(1)
					close(expired)
				}
			}
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if _, err := b.Pull(t.Context(), "machine", req, take); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if claimed.Load() != 1 || b.Begin("chat") || !b.Begin("other") {
			t.Fatal("claim lock not session scoped")
		}
		b.End("other")
		<-expired
		synctest.Wait()
		if restored.Load() != 1 || b.Busy("chat") {
			t.Fatal("unacknowledged reply not released")
		}
		out, err := b.Pull(t.Context(), "machine", req, take)
		if err != nil || out.Block != "block" || out.Receipt == "" {
			t.Fatal(out, err)
		}
		req.Receipt = out.Receipt
		b.Pull(t.Context(), "other", req, take)
		if !b.Busy("chat") {
			t.Fatal("accepted ack from different machine")
		}
		for range 2 {
			b.Pull(t.Context(), "machine", req, take)
		}
		if b.Busy("chat") || committed.Load() != 1 || restored.Load() != 1 {
			t.Fatal("claim settled twice")
		}
	})
}

func TestHookPullCancellation(t *testing.T) {
	var b Book[string]
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	restored := false
	out, err := b.Pull(ctx, "machine", assistantwire.InTurnQuery{SessionID: "chat"}, func(int) (string, bool, func(bool)) {
		cancel()
		return "block", false, func(ok bool) { restored = !ok }
	})
	if err == nil || out.Block != "" || !restored || b.Busy("chat") {
		t.Fatal("canceled pull consumed the update")
	}
}

func TestHookOversizedHeadClearsHint(t *testing.T) {
	checkHookHeadBudget(t, MaxInlineToolResultBytes+1, 0, false)
}

func TestHookReceiptLeavesHeadForNextTool(t *testing.T) {
	checkHookHeadBudget(t, MaxInlineToolResultBytes, 1, true)
}

func checkHookHeadBudget(t *testing.T, size, used int, wantMore bool) {
	t.Helper()
	var b Book[string]
	head := strings.Repeat("x", size)
	now := time.Now()
	b.Hold("chat", "first", now, head)
	b.Hold("chat", "second", now, "later")
	req := assistantwire.InTurnQuery{SessionID: "chat", Used: used}
	out, err := b.Pull(t.Context(), "machine", req, func(budget int) (string, bool, func(bool)) {
		taken := b.TakeFitting("chat", now, nil, func(text string) string { return text }, budget)
		return Merge(taken), b.HasMatching("chat", nil), nil
	})
	if err != nil || out.Block != "" || out.Receipt != "" || out.More != wantMore || b.Busy("chat") {
		t.Fatalf("pull with %d bytes used: %+v, %v", used, out, err)
	}
	if left := b.Take("chat", now); len(left) != 2 || left[0] != head || left[1] != "later" {
		t.Fatal("non-fitting head was removed or overtaken")
	}
}
