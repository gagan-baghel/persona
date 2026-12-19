//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/keptwatch"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

func shortFanoutWindow(t *testing.T, d time.Duration) {
	t.Helper()
	oldWin, oldDelay := keptwatch.Window, fanoutInFlightDelay
	keptwatch.Window, fanoutInFlightDelay = d, 25*time.Millisecond
	t.Cleanup(func() {
		keptwatch.Window, fanoutInFlightDelay = oldWin, oldDelay
	})
}

// fanoutBubble runs fn in a synctest bubble with a fanout window of window, a durable store st and a hub f: the windows
// a deferred wake waits out, and those in which nothing more may wake, pass on the bubble's clock.
func fanoutBubble(t *testing.T, window time.Duration, fn func(t *testing.T, st Store, f *fakeHub)) {
	synctest.Test(t, func(t *testing.T) {
		shortFanoutWindow(t, window)
		fn(t, withDelayedWaitCAS(&memStore{}), newFakeHub().withMachine())
	})
}

func newFanoutTestService(t *testing.T, st Store, f *fakeHub, ids ...string) (*Service, context.Context, context.CancelFunc) {
	t.Helper()
	if f == nil {
		f = newFakeHub().withMachine()
	}
	q := newFakeHub() // newQuietServiceOn's hub, with no model server: its accept loop would hold a bubble's clock
	q.sessions["box"], q.settings, q.ownModels = nil, &Settings{Timezone: "Asia/Shanghai"}, true
	s := newQuietServiceOnHub(t, q, st, shortSuperviseTimings, Options{})
	s.hub = f
	ctx, cancel := context.WithCancel(context.Background())
	s.running.Store(&ctx)
	t.Cleanup(func() {
		cancel()
		s.sendFanout.stopAllTimers()
	})
	f.mu.Lock()
	f.hello.Assistant.MachineID = "server"
	f.known["main"] = true
	for _, id := range ids {
		f.known[id] = true
	}
	f.mu.Unlock()
	setSettings(t, s, func(v *Settings) { v.MachineID = "server"; v.Main = "main" })
	sessions := make([]proto.Session, 0, len(ids)+1)
	sessions = append(sessions, proto.Session{SessionID: "main", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	for _, id := range ids {
		sessions = append(sessions, proto.Session{SessionID: id, MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: id})
	}
	f.setSessions("server", sessions...)
	return s, ctx, cancel
}

func fanoutWaitsOf(t *testing.T, s *Service) []schedule.DelayedWait {
	t.Helper()
	doc, err := s.schedule().ReadDelayedWaits(context.Background())
	if err != nil {
		t.Fatalf("readDelayedWaits: %v", err)
	}
	var out []schedule.DelayedWait
	for _, w := range doc.Waits {
		if w.Kind == schedule.DelayedFanoutWake {
			out = append(out, w)
		}
	}
	return out
}

// Sender wakes keptwatch.Wide-1 conversations immediately; the next ones are kept with a clear tool answer, woken
// automatically after the window without any other message, exactly once, and count against the cap so bursts stay
// spread out over time.
func TestConversationSendDeferredWakeFiresOnceAndCountsAgainstCap(t *testing.T) {
	fanoutBubble(t, 150*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
		s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3", "lead4", "lead5", "lead6")

		type wakeEvent struct {
			text string
			at   time.Time
		}
		lead3Ch := make(chan wakeEvent, 4)
		lead4Ch := make(chan wakeEvent, 4)
		lead5Ch := make(chan wakeEvent, 4)
		f.mu.Lock()
		f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
			id, _ := p["session_id"].(string)
			text, _ := p["text"].(string)
			ev := wakeEvent{text: text, at: time.Now()}
			switch id {
			case "lead3":
				lead3Ch <- ev
			case "lead4":
				lead4Ch <- ev
			case "lead5":
				lead5Ch <- ev
			}
		}
		f.mu.Unlock()

		for _, id := range []string{"lead1", "lead2"} {
			out, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"immediate `+id+`"}`))
			if err != nil {
				t.Fatalf("send %s: %v", id, err)
			}
			if !strings.Contains(out, "Sent to") {
				t.Fatalf("send %s unexpected answer: %q", id, out)
			}
		}

		// 3rd, 4th, and 5th targets exceed the cap and get deferred wakes at the back of the queue.
		out3, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead3","text":"deferred lead3 task"}`))
		if err != nil {
			t.Fatalf("send lead3: %v", err)
		}
		if !strings.Contains(out3, "Kept for") || !strings.Contains(out3, "woken automatically in about") {
			t.Fatalf("tool answer did not state deferred wake plainly: %q", out3)
		}
		if strings.Contains(out3, "send it again after the window") || strings.Contains(out3, "No reply will come") {
			t.Fatalf("tool answer still carries obsolete wake:false copy: %q", out3)
		}
		if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead4","text":"deferred lead4 task"}`)); err != nil {
			t.Fatalf("send lead4: %v", err)
		}
		if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead5","text":"deferred lead5 task"}`)); err != nil {
			t.Fatalf("send lead5: %v", err)
		}

		if got := f.sentTo("lead3") + f.sentTo("lead4") + f.sentTo("lead5"); got != 0 {
			t.Fatalf("capped targets woke immediately: %d sends", got)
		}
		if waits := fanoutWaitsOf(t, s); len(waits) != 3 {
			t.Fatalf("persisted deferred wakes = %d, want 3", len(waits))
		}
		if labels, ok := s.queuedRelays(); !ok || len(labels["lead3"]) != 1 || !strings.Contains(labels["lead3"][0], "deferred lead3 task") {
			t.Fatalf("queuedRelays for lead3 = %v, %v", labels["lead3"], ok)
		}

		// First deferred wave: lead3 and lead4 wake after the first window without any other message.
		ev3 := recvWithin(t, lead3Ch, 2*time.Second, "lead3 was not woken automatically after the window")
		if !strings.Contains(ev3.text, "deferred lead3 task") || !strings.Contains(ev3.text, "第 1 跳") {
			t.Fatalf("lead3 delivered text = %q", ev3.text)
		}
		ev4 := recvWithin(t, lead4Ch, 2*time.Second, "lead4 was not woken automatically after the window")
		if !strings.Contains(ev4.text, "deferred lead4 task") {
			t.Fatalf("lead4 delivered text = %q", ev4.text)
		}

		// Because lead3 and lead4 counted against main's cap, lead5 has NOT woken yet and a fresh send to lead6 is also capped.
		if got5 := f.sentTo("lead5"); got5 != 0 {
			t.Fatalf("lead5 woke in the same window as lead3/lead4 (%d sends): deferred wakes did not count against the cap", got5)
		}
		out6, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead6","text":"deferred lead6 task"}`))
		if err != nil {
			t.Fatalf("send lead6: %v", err)
		}
		if !strings.Contains(out6, "woken automatically in about") {
			t.Fatalf("lead6 was not capped after deferred wakes filled the window: %q", out6)
		}

		// Second deferred wave: lead5 and lead6 wake after the next window, each once.
		ev5 := recvWithin(t, lead5Ch, 2*time.Second, "lead5 was not woken automatically in the next window")
		if !strings.Contains(ev5.text, "deferred lead5 task") {
			t.Fatalf("lead5 delivered text = %q", ev5.text)
		}
		if gap := ev5.at.Sub(ev3.at); gap < keptwatch.Window-40*time.Millisecond {
			t.Fatalf("lead5 woke only %v after lead3 (window %v): burst was not spread out", gap, keptwatch.Window)
		}
		waitFor(t, "lead6 deferred wake", func() bool { return f.sentTo("lead6") == 1 })
		waitFor(t, "all deferred wakes to leave backlog", func() bool { return len(fanoutWaitsOf(t, s)) == 0 })

		// Confirm no double wake arrives for lead3 or lead5 after an extra window.
		select {
		case extra := <-lead3Ch:
			t.Fatalf("lead3 received a second wake: %q", extra.text)
		case extra := <-lead5Ch:
			t.Fatalf("lead5 received a second wake: %q", extra.text)
		case <-time.After(keptwatch.Window + 50*time.Millisecond):
		}
		for _, id := range []string{"lead1", "lead2", "lead3", "lead4", "lead5", "lead6"} {
			if got := f.sentTo(id); got != 1 {
				t.Fatalf("%s received %d wakes, want exactly 1", id, got)
			}
			if left := laterFor(s, id); len(left) != 0 {
				t.Fatalf("%s still has %d Later items", id, len(left))
			}
		}
	})
}

// If the receiver wakes for any other reason before its deferred wake fires, it reads the kept message then and the
// deferred wake is dropped (no double wake), even if an explicit wake:false message arrives afterwards.
func TestConversationSendDeferredWakeDroppedWhenReceiverWakesEarlier(t *testing.T) {
	t.Run("woken by another conversation", func(t *testing.T) {
		fanoutBubble(t, 160*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
			s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3")

			lead3Ch := make(chan string, 4)
			f.mu.Lock()
			f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
				if id, _ := p["session_id"].(string); id == "lead3" {
					text, _ := p["text"].(string)
					lead3Ch <- text
				}
			}
			f.mu.Unlock()

			for _, id := range []string{"lead1", "lead2", "lead3"} {
				if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"from main to `+id+`"}`)); err != nil {
					t.Fatalf("send %s: %v", id, err)
				}
			}
			if waits := fanoutWaitsOf(t, s); len(waits) != 1 {
				t.Fatalf("deferred waits = %d, want 1", len(waits))
			}

			// lead1 wakes lead3 before the window elapses; lead3 reads main's kept message in that turn.
			if _, err := s.toolConversationSend(ctx, "lead1", []byte(`{"id":"lead3","text":"urgent ping from lead1"}`)); err != nil {
				t.Fatalf("lead1 -> lead3: %v", err)
			}
			first := recvWithin(t, lead3Ch, 2*time.Second, "lead3 did not wake for lead1")
			if !strings.Contains(first, "from main to lead3") || !strings.Contains(first, "urgent ping from lead1") {
				t.Fatalf("earlier wake did not carry kept message: %q", first)
			}
			waitFor(t, "deferred wake dropped on early wake", func() bool { return len(fanoutWaitsOf(t, s)) == 0 })

			// An explicit wake:false arriving afterwards must not trigger any wake when the original deadline passes.
			if _, err := s.toolConversationSend(ctx, "lead2", []byte(`{"id":"lead3","text":"later fyi","wake":false}`)); err != nil {
				t.Fatalf("quiet fyi: %v", err)
			}
			select {
			case extra := <-lead3Ch:
				t.Fatalf("dropped deferred wake fired a second time: %q", extra)
			case <-time.After(260 * time.Millisecond):
			}
			if got := f.sentTo("lead3"); got != 1 {
				t.Fatalf("lead3 wakes = %d, want 1", got)
			}
			if left := laterFor(s, "lead3"); len(left) != 1 || left[0].Text != "later fyi" {
				t.Fatalf("later quiet message disturbed: %+v", left)
			}
		})
	})

	t.Run("woken by owner message", func(t *testing.T) {
		fanoutBubble(t, 160*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
			s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3")

			lead3Ch := make(chan string, 2)
			f.mu.Lock()
			f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
				if id, _ := p["session_id"].(string); id == "lead3" {
					text, _ := p["text"].(string)
					lead3Ch <- text
				}
			}
			f.mu.Unlock()

			for _, id := range []string{"lead1", "lead2", "lead3"} {
				if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"kept for owner read `+id+`"}`)); err != nil {
					t.Fatalf("send %s: %v", id, err)
				}
			}
			if waits := fanoutWaitsOf(t, s); len(waits) != 1 {
				t.Fatalf("deferred waits = %d, want 1", len(waits))
			}

			// Owner sends a message to lead3, carrying the kept message and settling it on delivery confirmation.
			params := map[string]any{"text": "Owner checking in"}
			if _, err := s.withOwnerRelayLater(ctx, "server", "lead3", "owner-msg-1", params, true); err != nil {
				t.Fatalf("withOwnerRelayLater: %v", err)
			}
			if text, _ := params["text"].(string); !strings.Contains(text, "kept for owner read lead3") {
				t.Fatalf("owner send did not carry kept message: %q", text)
			}
			s.relayLaterOwnerOutcome(ctx, "lead3", "owner-msg-1", true)

			waitFor(t, "deferred wake dropped after owner send", func() bool { return len(fanoutWaitsOf(t, s)) == 0 })
			if left := laterFor(s, "lead3"); len(left) != 0 {
				t.Fatalf("Later[lead3] still has %d items after owner send", len(left))
			}
			select {
			case extra := <-lead3Ch:
				t.Fatalf("lead3 received a deferred wake after owner already woke it: %q", extra)
			case <-time.After(260 * time.Millisecond):
			}
		})
	})
}

// Explicit wake: false messages are never woken automatically, whether under or over the fanout cap.
func TestConversationSendExplicitWakeFalseNeverWakesLater(t *testing.T) {
	fanoutBubble(t, 80*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
		s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3", "lead4")

		wokeCh := make(chan string, 4)
		f.mu.Lock()
		f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
			if id, _ := p["session_id"].(string); id == "lead3" || id == "lead4" {
				wokeCh <- id
			}
		}
		f.mu.Unlock()

		// Explicit wake: false while under cap.
		out4, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead4","text":"quiet under cap","wake":false}`))
		if err != nil || !strings.Contains(out4, "without waking it") {
			t.Fatalf("explicit wake:false under cap = %q, %v", out4, err)
		}
		// Fill cap, then send explicit wake: false.
		for _, id := range []string{"lead1", "lead2"} {
			if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"wake `+id+`"}`)); err != nil {
				t.Fatalf("send %s: %v", id, err)
			}
		}
		out3, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead3","text":"quiet over cap","wake":false}`))
		if err != nil || !strings.Contains(out3, "without waking it") {
			t.Fatalf("explicit wake:false over cap = %q, %v", out3, err)
		}
		if waits := fanoutWaitsOf(t, s); len(waits) != 0 {
			t.Fatalf("explicit wake:false created %d deferred wakes", len(waits))
		}
		for _, id := range []string{"lead3", "lead4"} {
			left := laterFor(s, id)
			if len(left) != 1 || left[0].DeferredWake {
				t.Fatalf("Later[%s] = %+v, want 1 item with DeferredWake=false", id, left)
			}
		}
		select {
		case id := <-wokeCh:
			t.Fatalf("explicit wake:false message woke %s", id)
		case <-time.After(220 * time.Millisecond):
		}

		// Defense-in-depth: even if a stale delayedFanoutWake fires for ("main", "lead3") while only an explicit
		// wake:false message from "main" sits in Later["lead3"], it must not wake lead3 or remove that quiet message.
		stale := schedule.DelayedWait{
			ID:     "fanout_stale_quiet_only",
			Kind:   schedule.DelayedFanoutWake,
			At:     time.Now().Add(-time.Second).UTC(),
			Fanout: schedule.FanoutWakeFor("main", "lead3", "server"),
		}
		if err := s.schedule().UpdateDelayedWaits(ctx, func(doc *schedule.DelayedWaitDoc) (bool, error) {
			doc.Waits = append(doc.Waits, stale)
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
		s.runFanoutWake(ctx, stale, true)
		if got := f.sentTo("lead3"); got != 0 {
			t.Fatalf("stale deferred wake woke explicit wake:false message (%d sends)", got)
		}
		if left := laterFor(s, "lead3"); len(left) != 1 || left[0].Text != "quiet over cap" {
			t.Fatalf("explicit wake:false message was disturbed by stale deferred wake: %+v", left)
		}
		if waits := fanoutWaitsOf(t, s); len(waits) != 0 {
			t.Fatalf("stale deferred wake was not cleaned up: %+v", waits)
		}
	})
}

// Deferred wakes and recent fanout window timestamps survive a hub restart: the new manager keeps the original
// deadline, preserves the cap across restart, wakes the target exactly once, and does not double-wake on another
// restart or after a crash while claimed.
func TestConversationSendDeferredWakeSurvivesHubRestart(t *testing.T) {
	// Two managers are constructed and restored before the persisted cap is exercised: in no time on the bubble's clock.
	fanoutBubble(t, 2*time.Second, func(t *testing.T, st Store, f *fakeHub) {
		first, ctx1, cancel1 := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3", "lead4")
		for _, id := range []string{"lead1", "lead2", "lead3"} {
			if _, err := first.toolConversationSend(ctx1, "main", []byte(`{"id":"`+id+`","text":"restart check `+id+`"}`)); err != nil {
				t.Fatalf("first send %s: %v", id, err)
			}
		}
		waits := fanoutWaitsOf(t, first)
		if len(waits) != 1 || waits[0].Fanout == nil || waits[0].Fanout.Target != "lead3" {
			t.Fatalf("persisted waits before restart = %+v", waits)
		}
		origAt := waits[0].At

		// Stop the first manager before the deadline fires (simulating a hub restart).
		cancel1()
		first.sendFanout.stopAllTimers()

		// Boot a second manager on the same durable store and restore delayed waits.
		second, ctx2, cancel2 := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3", "lead4")
		defer cancel2()
		sent3 := make(chan string, 4)
		f.mu.Lock()
		f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
			if id, _ := p["session_id"].(string); id == "lead3" {
				text, _ := p["text"].(string)
				sent3 <- text
			}
		}
		f.mu.Unlock()

		if !second.schedule().RestoreDelayedWaits(ctx2) {
			t.Fatal("restoreDelayedWaits returned false")
		}
		restored := fanoutWaitsOf(t, second)
		if len(restored) != 1 || !restored[0].At.Equal(origAt) {
			t.Fatalf("restored wait deadline = %+v, want %v", restored, origAt)
		}

		// Sending to lead4 right after restart still sees lead1 & lead2 in the persisted fanout window and is also deferred.
		out4, err := second.toolConversationSend(ctx2, "main", []byte(`{"id":"lead4","text":"post-restart lead4"}`))
		if err != nil {
			t.Fatalf("second send lead4: %v", err)
		}
		if !strings.Contains(out4, "woken automatically in about") {
			t.Fatalf("post-restart send bypassed persisted fanout window: %q", out4)
		}
		if got := f.sentTo("lead4"); got != 0 {
			t.Fatalf("lead4 woke immediately after restart: %d sends", got)
		}

		// lead3 must wait until origAt, then wake automatically once.
		if rem := time.Until(origAt); rem > 60*time.Millisecond {
			select {
			case early := <-sent3:
				t.Fatalf("restored deferred wake fired before its deadline: %q", early)
			case <-time.After(40 * time.Millisecond):
			}
		}
		if got := recvWithin(t, sent3, 2*time.Second, "restored deferred wake did not fire after restart"); !strings.Contains(got, "restart check lead3") {
			t.Fatalf("restored wake text = %q", got)
		}
		waitFor(t, "post-restart lead4 deferred wake", func() bool { return f.sentTo("lead4") == 1 })
		waitFor(t, "restored deferred wakes cleared", func() bool { return len(fanoutWaitsOf(t, second)) == 0 })

		// A third restart must not re-fire anything.
		third, ctx3, cancel3 := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3", "lead4")
		defer cancel3()
		if !third.schedule().RestoreDelayedWaits(ctx3) {
			t.Fatal("third restoreDelayedWaits returned false")
		}
		select {
		case extra := <-sent3:
			t.Fatalf("third restart produced duplicate wake: %q", extra)
		case <-time.After(80 * time.Millisecond):
		}
		if got := f.sentTo("lead3"); got != 1 {
			t.Fatalf("lead3 wakes across restarts = %d, want 1", got)
		}
	})
}

// A crash while a deferred fanout wake is claimed recovers cleanly on restart: if the kept message was not yet
// promoted, it is requeued and fires once; if it was already promoted/consumed before the crash, recovery drops the
// claim without a duplicate wake.
func TestConversationSendDeferredWakeCrashWhileClaimedRecovery(t *testing.T) {
	t.Run("not yet promoted fires once", func(t *testing.T) {
		shortFanoutWindow(t, 60*time.Millisecond)
		st := withDelayedWaitCAS(&memStore{})
		f := newFakeHub().withMachine()
		first, ctx1, cancel1 := newFanoutTestService(t, st, f, "lead3")
		if _, ok := first.keepRelayLater("lead3", relayMsg{
			From: "main", FromTitle: "主对话", Tool: "conversation_send",
			Text: "claimed before crash", At: time.Now().UTC(), DeferredWake: true,
		}); !ok {
			t.Fatal("keepRelayLater failed")
		}
		if err := first.schedule().UpdateDelayedWaits(ctx1, func(doc *schedule.DelayedWaitDoc) (bool, error) {
			doc.Waits = append(doc.Waits, schedule.DelayedWait{
				ID: "fanout_crashed_1", Kind: schedule.DelayedFanoutWake, At: time.Now().Add(-time.Second).UTC(),
				Claim: "dead-manager", Fanout: schedule.FanoutWakeFor("main", "lead3", "server"),
			})
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
		cancel1()

		second, ctx2, cancel2 := newFanoutTestService(t, st, f, "lead3")
		defer cancel2()
		if !second.schedule().RestoreDelayedWaits(ctx2) {
			t.Fatal("restoreDelayedWaits returned false")
		}
		waitFor(t, "recovered claimed wake to deliver once", func() bool {
			return f.sentTo("lead3") == 1 && len(fanoutWaitsOf(t, second)) == 0 && drainFinished(second, "lead3")
		})
	})

	t.Run("already consumed drops without double wake", func(t *testing.T) {
		shortFanoutWindow(t, 60*time.Millisecond)
		st := withDelayedWaitCAS(&memStore{})
		f := newFakeHub().withMachine()
		first, ctx1, cancel1 := newFanoutTestService(t, st, f, "lead3")
		if err := first.schedule().UpdateDelayedWaits(ctx1, func(doc *schedule.DelayedWaitDoc) (bool, error) {
			doc.Waits = append(doc.Waits, schedule.DelayedWait{
				ID: "fanout_crashed_2", Kind: schedule.DelayedFanoutWake, At: time.Now().Add(-time.Second).UTC(),
				Claim: "dead-manager", Fanout: schedule.FanoutWakeFor("main", "lead3", "server"),
			})
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
		cancel1()

		second, ctx2, cancel2 := newFanoutTestService(t, st, f, "lead3")
		defer cancel2()
		if !second.schedule().RestoreDelayedWaits(ctx2) {
			t.Fatal("restoreDelayedWaits returned false")
		}
		waitFor(t, "stale claimed wake to be dropped", func() bool { return len(fanoutWaitsOf(t, second)) == 0 })
		if got := f.sentTo("lead3"); got != 0 {
			t.Fatalf("already-consumed claimed wake sent %d times, want 0", got)
		}
	})
}

// Multiple capped messages from the same sender to the same receiver coalesce into one deferred wake, and any explicit
// wake: false message waiting alongside them rides along in that single turn without triggering an extra wake.
func TestConversationSendMultipleCappedToSameTargetCoalesce(t *testing.T) {
	fanoutBubble(t, 120*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
		s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3")

		lead3Ch := make(chan string, 4)
		f.mu.Lock()
		f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
			if id, _ := p["session_id"].(string); id == "lead3" {
				text, _ := p["text"].(string)
				lead3Ch <- text
			}
		}
		f.mu.Unlock()

		for _, id := range []string{"lead1", "lead2"} {
			if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"immediate `+id+`"}`)); err != nil {
				t.Fatalf("send %s: %v", id, err)
			}
		}
		if _, err := s.toolConversationSend(ctx, "lead2", []byte(`{"id":"lead3","text":"quiet side note","wake":false}`)); err != nil {
			t.Fatalf("quiet note: %v", err)
		}
		if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead3","text":"part one"}`)); err != nil {
			t.Fatalf("part one: %v", err)
		}
		if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"lead3","text":"part two"}`)); err != nil {
			t.Fatalf("part two: %v", err)
		}
		if waits := fanoutWaitsOf(t, s); len(waits) != 1 {
			t.Fatalf("expected 1 coalesced deferred wake, got %d", len(waits))
		}
		delivered := recvWithin(t, lead3Ch, 2*time.Second, "coalesced deferred wake did not fire")
		if !strings.Contains(delivered, "quiet side note") ||
			!strings.Contains(delivered, "part one") ||
			!strings.Contains(delivered, "part two") ||
			strings.Index(delivered, "part one") > strings.Index(delivered, "part two") {
			t.Fatalf("coalesced delivery missing or out of order: %q", delivered)
		}
		waitFor(t, "deferred wake cleared", func() bool { return len(fanoutWaitsOf(t, s)) == 0 })
		select {
		case extra := <-lead3Ch:
			t.Fatalf("coalesced wake fired a second time: %q", extra)
		case <-time.After(180 * time.Millisecond):
		}
		if got := f.sentTo("lead3"); got != 1 {
			t.Fatalf("lead3 wakes = %d, want 1", got)
		}
	})
}

// A due deferred wake waits if an owner send carrying Later[target] is currently in flight, then drops cleanly once
// that owner send confirms delivery (preventing an in-flight double-wake race).
func TestConversationSendDeferredWakeWaitsForInFlightOwnerSend(t *testing.T) {
	fanoutBubble(t, 80*time.Millisecond, func(t *testing.T, st Store, f *fakeHub) {
		s, ctx, _ := newFanoutTestService(t, st, f, "lead1", "lead2", "lead3")

		for _, id := range []string{"lead1", "lead2", "lead3"} {
			if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"msg `+id+`"}`)); err != nil {
				t.Fatalf("send %s: %v", id, err)
			}
		}
		// Start an owner send to lead3 carrying Later["lead3"], leaving it in flight while the fanout window elapses.
		params := map[string]any{"text": "Owner message in flight"}
		if _, err := s.withOwnerRelayLater(ctx, "server", "lead3", "owner-inflight-1", params, true); err != nil {
			t.Fatalf("withOwnerRelayLater: %v", err)
		}

		// Wait past keptwatch.Window while owner send is still unsettled: deferred wake must defer rather than double-wake.
		select {
		case <-time.After(140 * time.Millisecond):
		}
		if got := f.sentTo("lead3"); got != 0 {
			t.Fatalf("deferred wake fired while owner send was in flight: %d sends", got)
		}

		// Confirm the owner send; the deferred wake must now drop without waking lead3 again.
		s.relayLaterOwnerOutcome(ctx, "lead3", "owner-inflight-1", true)
		waitFor(t, "deferred wake dropped after in-flight owner send settles", func() bool {
			return len(fanoutWaitsOf(t, s)) == 0
		})
		select {
		case <-time.After(120 * time.Millisecond):
		}
		if got := f.sentTo("lead3"); got != 0 {
			t.Fatalf("deferred wake fired after owner send settled: %d sends", got)
		}
	})
}

// Storeless services (no durable Store) still fire deferred wakes once and drop them on an earlier wake.
func TestConversationSendDeferredWakeStoreless(t *testing.T) {
	shortFanoutWindow(t, 100*time.Millisecond)
	f := newFakeHub().withMachine()
	s, ctx, _ := newFanoutTestService(t, nil, f, "lead1", "lead2", "lead3")

	lead3Ch := make(chan string, 2)
	f.mu.Lock()
	f.onAssistantSend = func(_ *fakeHub, p map[string]any) {
		if id, _ := p["session_id"].(string); id == "lead3" {
			text, _ := p["text"].(string)
			lead3Ch <- text
		}
	}
	f.mu.Unlock()

	for _, id := range []string{"lead1", "lead2", "lead3"} {
		if _, err := s.toolConversationSend(ctx, "main", []byte(`{"id":"`+id+`","text":"storeless `+id+`"}`)); err != nil {
			t.Fatalf("send %s: %v", id, err)
		}
	}
	if got := recvWithin(t, lead3Ch, 2*time.Second, "storeless deferred wake did not fire"); !strings.Contains(got, "storeless lead3") {
		t.Fatalf("storeless wake text = %q", got)
	}
	select {
	case extra := <-lead3Ch:
		t.Fatalf("storeless deferred wake fired twice: %q", extra)
	case <-time.After(150 * time.Millisecond):
	}
	if got := f.sentTo("lead3"); got != 1 {
		t.Fatalf("storeless lead3 wakes = %d, want 1", got)
	}
}

// #22428: a deferred wake the relay refuses for good is told to its sender, who was promised it, and the message stays
// kept with its look-by.
func TestRefusedDeferredWakeIsToldToItsSender(t *testing.T) {
	f, now := newFakeHub().withMachine(), time.Now()
	s, ctx, _ := newFanoutTestService(t, nil, f, "worker", "lead3")
	s.keepRelayLater("lead3", relayMsg{From: "worker", Tool: "conversation_send", Text: "Please rebase.", At: now.UTC(), DeferredWake: true})
	s.relays.mu.Lock()
	s.relays.st.Hops = map[string]relayHop{"worker": {Hop: relayMaxHops, At: now}}
	s.relays.mu.Unlock()
	if promoted, retry, _, transient, rearm := s.promoteFanoutWake(ctx, "worker", "lead3", now); promoted || transient || !retry.IsZero() || !rearm.IsZero() {
		t.Fatalf("promote = %v, %v, transient %v, rearm %v; want a permanent refusal", promoted, retry, transient, rearm)
	}
	if kept := keptFor(s, "lead3"); len(kept) != 1 || kept[0].DeferredWake || kept[0].LookBy.IsZero() {
		t.Fatalf("the refused message is not kept with a look-by: %+v", kept)
	}
	s.sweepKeptRelays(ctx, now)
	waitFor(t, "the refusal notice to the sender", func() bool { return f.sentTo("worker") == 1 })
	if text, _ := lastSendTo(f, "worker")["text"].(string); f.sentTo("lead3") != 0 || !strings.Contains(text, "Please rebase.") {
		t.Fatalf("the receiver was woken, or the notice does not name the message:\n%s", text)
	}
}
