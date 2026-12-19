package scheduledrun

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulewatch"
	"github.com/nwverse/persona/server/internal/proto"
)

func turnErrorPtr(err string) *string { return &err }

func rebuiltTurnBaseline(err *string) Baseline {
	return NewRebuiltBaseline(NewBaseline("", true, err).PreviousTurnErrorHash())
}

type fakeTurnHost struct {
	mu                  sync.Mutex
	session             proto.Session
	items               []proto.Item
	transient           bool
	lastUnreadable      bool
	sessionReadFailures int
}

func (h *fakeTurnHost) LastItem(context.Context, string, string) (proto.Item, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastUnreadable {
		return proto.Item{}, false
	}
	if len(h.items) == 0 {
		return proto.Item{}, true
	}
	return h.items[len(h.items)-1], true
}

func (h *fakeTurnHost) Session(context.Context, string, string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessionReadFailures > 0 {
		h.sessionReadFailures--
		return proto.Session{}, false
	}
	return h.session, true
}

func (h *fakeTurnHost) MidTurnTail(context.Context, string, string) ([]proto.Item, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]proto.Item(nil), h.items...), true
}

func (h *fakeTurnHost) TransientRetryPending(context.Context, string, string, proto.Session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.transient
}

func (h *fakeTurnHost) set(session proto.Session, transient bool, items ...proto.Item) {
	h.mu.Lock()
	h.session, h.transient, h.items = session, transient, items
	h.mu.Unlock()
}

func (h *fakeTurnHost) setLastUnreadable(unreadable bool) {
	h.mu.Lock()
	h.lastUnreadable = unreadable
	h.mu.Unlock()
}

func (h *fakeTurnHost) failSessionReads(n int) {
	h.mu.Lock()
	h.sessionReadFailures = n
	h.mu.Unlock()
}

func waitForTurn(t *testing.T, host *fakeTurnHost, baseline Baseline) (ended, ran bool) {
	return waitForTurnRebuild(t, host, baseline, false)
}

func waitForTurnRebuild(t *testing.T, host *fakeTurnHost, baseline Baseline, rebuilt bool) (ended, ran bool) {
	t.Helper()
	watcher := NewTurnWatcher(host, time.Second, rebuilt, baseline, "turn_duration")
	done := make(chan struct{})
	go func() {
		ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
		close(done)
	}()
	synctest.Wait()
	<-time.After(3 * time.Second)
	synctest.Wait()
	select {
	case <-done:
	default:
		t.Fatal("turn watcher did not finish")
	}
	return ended, ran
}

func TestWatchExtensionResetsConfirmationPolls(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  proto.Session
	}{
		{name: "idle", row: proto.Session{Status: proto.StatusDone, State: proto.StateIdle}},
		{name: "needs you", row: proto.Session{Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := &fakeTurnHost{session: proto.Session{Status: proto.StatusWorking}}
				ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
				defer cancel()
				next, stop := context.WithCancel(t.Context())
				defer stop()
				watcher := NewTurnWatcher(host, time.Second, false, NewConversationBaseline(), "turn_duration")
				done := make(chan bool, 1)
				go func() {
					ended, _ := watcher.WaitExtending(ctx, "server", "s1", nil, func() context.Context {
						if next.Err() != nil {
							return nil
						}
						return next
					})
					done <- ended
				}()
				<-time.After(time.Second)
				synctest.Wait()
				host.set(tc.row, false, proto.Item{ID: "answer", Role: "assistant", Kind: proto.KindText, Text: "Done."})
				<-time.After(2500 * time.Millisecond)
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("watch counted a confirmation from before extension")
				default:
				}
				<-time.After(time.Second)
				synctest.Wait()
				select {
				case ended := <-done:
					if !ended {
						t.Fatal("watch did not confirm the end")
					}
				default:
					t.Fatal("watch did not finish after two fresh confirmation polls")
				}
			})
		})
	}
}

func TestTransientRetryPendingTruthTable(t *testing.T) {
	now := time.Now()
	valid := proto.Session{Status: proto.StatusDone, Assistant: true}
	cases := []struct {
		name       string
		session    proto.Session
		transient  bool
		enabled    bool
		workExists bool
		wake       TransientWake
		want       bool
	}{
		{name: "missing work entry", session: valid, transient: true, enabled: true, want: true},
		{name: "offline", session: proto.Session{Status: proto.StatusOffline, Assistant: true}, transient: true, enabled: true},
		{name: "not assistant", session: proto.Session{Status: proto.StatusDone}, transient: true, enabled: true},
		{name: "not transient", session: valid, enabled: true},
		{name: "recovery switch off", session: valid, transient: true},
		{name: "entry without wake", session: valid, transient: true, enabled: true, workExists: true},
		{name: "other wait", session: valid, transient: true, enabled: true, workExists: true,
			wake: NewTransientWake(&now, proto.WaitUser, time.Time{})},
		{name: "retired transient wake", session: valid, transient: true, enabled: true, workExists: true,
			wake: NewTransientWake(&now, proto.WaitTransient, now)},
		{name: "active transient wake", session: valid, transient: true, enabled: true, workExists: true,
			wake: NewTransientWake(&now, proto.WaitTransient, time.Time{}), want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TransientRetryPending(tc.session, tc.transient, tc.enabled, tc.workExists, tc.wake)
			if got != tc.want {
				t.Fatalf("TransientRetryPending = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestImmediateTerminalItemFollowsPreSendBaseline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline Baseline
	}{
		{name: "existing conversation", baseline: NewBaseline("old", true, new(string))},
		{name: "new conversation", baseline: NewConversationBaseline()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const errText = "API Error: 400 invalid_request_error: immediate failure"
				host := &fakeTurnHost{session: proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
					Assistant: true, TurnError: errText}, items: []proto.Item{{ID: "error", Role: "assistant", Kind: proto.KindText, Text: errText}}}
				ended, ran := waitForTurn(t, host, tc.baseline)
				if !ended || ran {
					t.Fatalf("Wait = (%v, %v), want (true, false)", ended, ran)
				}
			})
		})
	}
}

func TestPreviousTurnErrorDoesNotEndAtNewPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const oldError = "API Error: 503 from the previous turn"
		oldItem := proto.Item{ID: "old", Role: "assistant", Kind: proto.KindText, Text: oldError}
		prompt := proto.Item{ID: "prompt", Role: "user", Kind: proto.KindText, Text: "Run now"}
		host := &fakeTurnHost{session: proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
			Assistant: true, TurnError: oldError}, items: []proto.Item{oldItem}}
		watcher := NewTurnWatcher(host, time.Second, false, NewBaseline("old", true, turnErrorPtr(oldError)), "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(time.Second)
		// The new prompt is visible, but the session still carries the previous stopped turn's error.
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
			Assistant: true, TurnError: oldError}, false, oldItem, prompt)
		<-time.After(2 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("previous turn error settled the new prompt before startup")
		default:
		}
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking,
			Assistant: true, Starting: true, TurnError: oldError}, false, oldItem, prompt)
		<-time.After(2 * time.Second)
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}, false,
			oldItem, prompt, proto.Item{ID: "thinking", Role: "assistant", Kind: proto.KindThinking})
		<-time.After(2 * time.Second)
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}, false,
			oldItem, prompt, proto.Item{ID: "answer", Role: "assistant", Kind: proto.KindText, Text: "Completed"})
		<-time.After(4 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("real answer did not end the delayed-start turn")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestFastFailureBeforeFirstPollUsesPreSendError(t *testing.T) {
	const oldError = "API Error: 503 from the previous turn"
	const newError = "API Error: 401 from the new turn"
	for _, tc := range []struct {
		name     string
		baseline Baseline
		rebuilt  bool
	}{
		{name: "existing conversation without previous error", baseline: NewBaseline("old", true, new(string))},
		{name: "existing conversation with different previous error", baseline: NewBaseline("old", true, turnErrorPtr(oldError))},
		{name: "rebuilt without previous error", baseline: rebuiltTurnBaseline(new(string)), rebuilt: true},
		{name: "rebuilt with different previous error", baseline: rebuiltTurnBaseline(turnErrorPtr(oldError)), rebuilt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prompt := proto.Item{ID: "prompt", Role: "user", Kind: proto.KindText, Text: "Run now"}
				host := &fakeTurnHost{session: proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
					Assistant: true, TurnError: newError}, items: []proto.Item{prompt}}
				ended, ran := waitForTurnRebuild(t, host, tc.baseline, tc.rebuilt)
				if !ended || ran {
					t.Fatalf("Wait = (%v, %v), want (true, false)", ended, ran)
				}
			})
		})
	}
}

func TestRebuiltWatchPreviousTurnErrorDoesNotEndAtPrompt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline func(*string) Baseline
	}{
		{name: "durable pre-send evidence", baseline: rebuiltTurnBaseline},
		{name: "legacy watch without error evidence", baseline: func(*string) Baseline { return Baseline{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const oldError = "API Error: 503 from the previous turn"
				oldItem := proto.Item{ID: "old", Role: "assistant", Kind: proto.KindText, Text: oldError}
				prompt := proto.Item{ID: "prompt", Role: "user", Kind: proto.KindText, Text: "Run now"}
				host := &fakeTurnHost{session: proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
					Assistant: true, TurnError: oldError}, items: []proto.Item{oldItem, prompt}}
				watcher := NewTurnWatcher(host, time.Second, true, tc.baseline(turnErrorPtr(oldError)), "turn_duration")
				done := make(chan struct{})
				var ended, ran bool
				go func() {
					ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
					close(done)
				}()
				synctest.Wait()
				<-time.After(3 * time.Second)
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("rebuilt watch settled the visible new prompt before startup")
				default:
				}
				host.set(proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking,
					Assistant: true, Starting: true, TurnError: oldError}, false, oldItem, prompt)
				<-time.After(2 * time.Second)
				host.set(proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}, false,
					oldItem, prompt, proto.Item{ID: "thinking", Role: "assistant", Kind: proto.KindThinking})
				<-time.After(2 * time.Second)
				host.set(proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}, false,
					oldItem, prompt, proto.Item{ID: "answer", Role: "assistant", Kind: proto.KindText, Text: "Completed"})
				<-time.After(4 * time.Second)
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("real answer did not end the rebuilt delayed-start turn")
				}
				if !ended || !ran {
					t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
				}
			})
		})
	}
}

func TestRebuiltWatchWithoutPreSendErrorBoundsFastFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prompt := proto.Item{ID: "prompt", Role: "user", Kind: proto.KindText, Text: "Run now"}
		host := &fakeTurnHost{session: proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle,
			Assistant: true, TurnError: "API Error: 401 before the first poll"}, items: []proto.Item{prompt}}
		watcher := NewTurnWatcher(host, time.Second, true, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(10 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("untracked error did not receive its compatibility grace")
		default:
		}
		<-time.After(52 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("untracked fast failure held the rebuilt watch beyond its bounded grace")
		}
		if !ended || ran {
			t.Fatalf("Wait = (%v, %v), want (true, false)", ended, ran)
		}
	})
}

func TestTransientRecoveryHoldsUntilFinalAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true,
			TurnError: "API Error: 503", TurnErrorKind: proto.TurnErrorTransient}
		host.set(working, true, proto.Item{ID: "error", Role: "assistant", Kind: proto.KindText, Text: "API Error: 503"})
		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		go func() {
			ended, ran := watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
			if !ended || !ran {
				t.Errorf("Wait = (%v, %v), want (true, true)", ended, ran)
			}
		}()
		synctest.Wait()
		<-time.After(4 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("transient recovery ended the watch early")
		default:
		}
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}, false,
			proto.Item{ID: "answer", Role: "assistant", Kind: proto.KindText, Text: "Recovered"})
		<-time.After(4 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("final answer did not end the watch")
		}
	})
}

func TestOfflineTransientSessionStillEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}, false,
			proto.Item{ID: "prompt", Role: "user", Kind: proto.KindText, Text: "Run"})
		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		go func() {
			ended, ran := watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
			if !ended || !ran {
				t.Errorf("Wait = (%v, %v), want (true, true)", ended, ran)
			}
		}()
		synctest.Wait()
		<-time.After(2 * time.Second)
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusOffline, State: proto.StateIdle, Assistant: true,
			TurnError: "503", TurnErrorKind: proto.TurnErrorTransient}, false,
			proto.Item{ID: "error", Role: "assistant", Kind: proto.KindText, Text: "503"})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("offline transient session held the watch")
		}
	})
}

func TestTransientNeedsYouBlipDoesNotEndWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		blocked := proto.Session{SessionID: "s1", Status: proto.StatusBlocked, State: proto.StateNeedsYou, Assistant: true}
		doneSess := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(time.Second)
		synctest.Wait()

		// A single-poll transient StatusBlocked / StateNeedsYou blip must not terminate the watch.
		host.set(blocked, false, proto.Item{ID: "tr1", Role: "user", Kind: proto.KindToolResult, ToolUseID: "c1", Text: "ok"})
		<-time.After(time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("single transient StateNeedsYou poll ended the watch early")
		default:
		}

		// Session resumes working before a second needs-you poll.
		host.set(working, false, proto.Item{ID: "tu2", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c2"})
		<-time.After(2 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("watch ended while session resumed working")
		default:
		}

		// Final completion ends the watch cleanly.
		host.set(doneSess, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Finished."})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("final answer did not end the watch")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestSustainedUnconfirmedNeedsYouEndsAfterGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		host.set(proto.Session{SessionID: "s1", Status: proto.StatusBlocked, State: proto.StateNeedsYou, Assistant: true}, false,
			proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})
		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		<-time.After(schedulewatch.UnconfirmedNeedsYouGrace + 2*time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("a sustained unchanged needs-you state did not settle after the unconfirmed grace")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestToolResultMediaKeepsWatchOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		toolImg := proto.Item{ID: "640#media0", Role: "assistant", Kind: proto.KindImage, ToolUseID: "call_635_4"}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		go func() {
			ended, ran := watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
			if !ended || !ran {
				t.Errorf("Wait = (%v, %v), want (true, true)", ended, ran)
			}
		}()
		synctest.Wait()
		<-time.After(time.Second)
		synctest.Wait()

		// Even if session status dips to done while the newest transcript item is a tool-result image,
		// the watch must stay open until the model answers.
		host.set(idle, false, toolImg)
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("tool-result media ended the watch before the assistant replied")
		default:
		}

		host.set(idle, false, toolImg, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Done."})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("final assistant reply did not end the watch")
		}
	})
}

func TestUnreadableNewestItemDoesNotCountAsIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(time.Second)
		synctest.Wait()

		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Done."})
		host.setLastUnreadable(true)
		<-time.After(4 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("unreadable newest item was counted as an unchanged idle turn")
		default:
		}

		host.setLastUnreadable(false)
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("readable unchanged idle turn did not end the watch")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestPersistentUnreadableItemsEndOnlyAtWatchDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})
		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(ctx, "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(2 * time.Second)
		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Done."})
		host.setLastUnreadable(true)
		<-time.After(11 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("watch did not end at its context deadline")
		}
		if ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (false, true) at the watch deadline", ended, ran)
		}
	})
}

func TestNeedsYouFollowedByNewToolWorkStaysOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		blocked := proto.Session{SessionID: "s1", Status: proto.StatusBlocked, State: proto.StateNeedsYou, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(time.Second)
		synctest.Wait()

		host.set(blocked, false, proto.Item{ID: "tu1", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c1"})
		<-time.After(time.Second) // first NeedsYou poll records tu1
		synctest.Wait()
		host.set(blocked, false, proto.Item{ID: "tu2", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c2"})
		<-time.After(time.Second) // second NeedsYou poll sees new work instead of ending
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("new tool work after the first NeedsYou poll ended the watch")
		default:
		}

		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Finished."})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("final answer did not end the watch after work resumed")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestTransientNeedsYouWithoutInteractionDoesNotEndWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		blocked := proto.Session{SessionID: "s1", Status: proto.StatusBlocked, State: proto.StateNeedsYou, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		synctest.Wait()
		<-time.After(time.Second)

		// Two consecutive blocked polls with no pending interaction are not proof that the turn stopped.
		host.set(blocked, false, proto.Item{ID: "a-partial", Role: "assistant", Kind: proto.KindText, Text: "working"})
		<-time.After(4 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("two transient needs-you polls without a pending interaction ended the watch")
		default:
		}

		host.set(working, false, proto.Item{ID: "tu2", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c2"})
		<-time.After(2 * time.Second)
		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Finished."})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("final answer did not end the watch after the transient blocked state")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestPendingInteractionNeedsYouEndsWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		blocked := proto.Session{SessionID: "s1", Status: proto.StatusBlocked, State: proto.StateNeedsYou,
			Assistant: true, PendingInteractions: 1}
		host.set(blocked, false, proto.Item{ID: "tu1", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c1"})
		ended, ran := waitForTurn(t, host, Baseline{})
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true) for a pending interaction", ended, ran)
		}
	})
}

func TestUnreadableSessionPollsDoNotEndWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})
		host.failSessionReads(8)

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		<-time.After(10 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("consecutive unreadable session rows were treated as a terminal turn end")
		default:
		}

		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Finished."})
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("readable final session did not end the watch")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}

func TestPersistentUnreadableItemsDoNotEndWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &fakeTurnHost{}
		working := proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true}
		idle := proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true}
		host.set(working, false, proto.Item{ID: "p1", Role: "user", Kind: proto.KindText, Text: "Run"})

		watcher := NewTurnWatcher(host, time.Second, false, Baseline{}, "turn_duration")
		done := make(chan struct{})
		var ended, ran bool
		go func() {
			ended, ran = watcher.Wait(context.Background(), "server", "s1", nil)
			close(done)
		}()
		<-time.After(2 * time.Second)
		host.set(idle, false, proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Finished."})
		host.setLastUnreadable(true)
		<-time.After(10 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("consecutive unreadable newest items were treated as an unchanged idle turn")
		default:
		}

		host.setLastUnreadable(false)
		<-time.After(3 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("readable unchanged final answer did not end the watch")
		}
		if !ended || !ran {
			t.Fatalf("Wait = (%v, %v), want (true, true)", ended, ran)
		}
	})
}
