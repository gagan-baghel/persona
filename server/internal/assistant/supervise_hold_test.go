//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSupervisionHoldAcrossRestart(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		held                                 bool
		wantSilent, wantNoop, wantDowngraded bool
	}{
		{name: "active", held: true, wantSilent: true},
		{name: "promoted", held: true, wantDowngraded: true},
		{name: "user finish", held: true, wantDowngraded: true},
		{name: "released", wantNoop: true},
		{name: "normal send", wantNoop: true},
		{name: "owner send params", wantNoop: true},
		{name: "turn ended", wantNoop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := &memStore{}
			s, _ := newQuietServiceOn(t, store)
			const session = "conv1"
			requireSupervisionOK(t, s.holdPushes(ctx, session))
			switch tc.name {
			case "promoted":
				requireSupervisionOK(t, s.promoteSupervision(session))
			case "user finish":
				if _, err := s.toolSupervisionFinish(ctx, session, json.RawMessage(`{"visibility":"user","summary":"Owner input needed."}`)); err != nil {
					t.Fatal(err)
				}
			case "released":
				requireSupervisionOK(t, s.releasePushes(ctx, session))
			case "normal send":
				if err := s.call(ctx, "server", DeviceAssistantSend, map[string]any{
					"session_id": session, "text": "Show the latest result.",
				}, nil); err != nil {
					t.Fatal(err)
				}
			case "owner send params":
				_, err := s.SendParams(ctx, SendParams{MachineID: "server", SessionID: session,
					Params: map[string]any{"text": "Show the latest result."}})
				requireSupervisionOK(t, err)
			case "turn ended":
				s.remedyTurnEnded(ctx, session)
				failSupervisionIf(t, s.supervising(session), "the ended turn still holds pushes")
			}

			restarted, _ := newQuietServiceOn(t, store)
			if got := restarted.supervising(session); got != tc.held {
				t.Errorf("supervising after restart = %t, want %t", got, tc.held)
			}
			shown := slices.ContainsFunc(restarted.snapshotWithCards(ctx).Sessions, func(v SessionView) bool {
				return v.SessionID == session && v.Supervising
			})
			if shown != tc.held {
				t.Errorf("SessionView.Supervising after restart = %t, want %t", shown, tc.held)
			}
			result, err := restarted.toolSupervisionFinish(ctx, session, silentSupervisionFinish)
			if tc.wantSilent {
				failSupervisionIf(t, err != nil || !strings.Contains(result, `"visibility":"silent"`), "silent finish after restart = %q, %v", result, err)
			} else if tc.wantNoop {
				failSupervisionIf(t, err != nil || !strings.Contains(result, `"noop":true`) || strings.Contains(result, `"visibility"`), "ordinary finish after restart = %q, %v, want no-op", result, err)
			} else if tc.wantDowngraded {
				failSupervisionIf(t, err != nil || !strings.Contains(result, `"downgraded":true`) || !strings.Contains(result, `"visibility":"user"`) || strings.Contains(result, `"visibility":"silent"`), "promoted finish after restart = %q, %v", result, err)
			}
		})
	}
}

// startHeldSupervision records the delivery just as the node would. A queued send
// leaves this item at the head of the current runtime turn until its echo arrives.
func startHeldSupervision(t *testing.T, s *Service, f *fakeHub, machine, session string) proto.Item {
	t.Helper()
	msg := relayMsg{Tool: superviseTool, Text: "Check the example task.", At: time.Now()}
	if _, _, err := s.sendRelay(t.Context(), machine, session, msg); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	items := f.sentItems[session]
	failSupervisionIf(t, len(items) == 0, "the fake node did not record the supervision delivery")
	input := items[len(items)-1]
	input.Seq = 1
	// Keep one ordered transcript for the relay and subsequent owner inputs.
	delete(f.sentItems, session)
	f.items = []proto.Item{input}
	return input
}

func TestQueuedOwnerInputPreservesSupervisionFinish(t *testing.T) {
	const session = "conv1"
	const machine = "server"
	for _, boundary := range []string{"spoke", "send params", "both", "manager send"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := t.Context()
			s, f := newQuietServiceOn(t, &memStore{})
			startHeldSupervision(t, s, f, machine, session)

			ref := SessionRef{MachineID: machine, SessionID: session}
			if boundary == "spoke" || boundary == "both" {
				s.UserSpoke(ctx, ref)
			}
			if boundary == "send params" || boundary == "both" {
				if _, err := s.SendParams(ctx, SendParams{MachineID: machine, SessionID: session,
					Params: map[string]any{"text": "Next request."}}); err != nil {
					t.Fatal(err)
				}
			}
			if boundary == "manager send" {
				requireSupervisionOK(t, s.call(ctx, machine, DeviceAssistantSend, map[string]any{"session_id": session, "text": "Next request."}, nil))
			}
			failSupervisionIf(t, s.supervising(session), "queued input did not release the conversation-wide push hold")
			if receipt, err := s.toolSupervisionFinish(ctx, session, silentSupervisionFinish); err != nil || !strings.Contains(receipt, `"visibility":"silent"`) {
				t.Fatalf("running supervision lost its silent finish: %q, %v", receipt, err)
			}

			// A newer owner turn can start and run before a stopped row reaches the manager.
			f.setItems(append(f.items, proto.Item{Seq: 2, Role: "user", Kind: proto.KindText, Text: "Next request."})...)
			if receipt, err := s.toolSupervisionFinish(ctx, session, silentSupervisionFinish); err == nil {
				t.Fatalf("normal user messages cannot be hidden: %s", receipt)
			}
		})
	}
}

func TestQueuedOwnerInputSupervisionChecksRuntimeAfterRestart(t *testing.T) {
	const machine, session = "server", "conv1"
	ctx := t.Context()
	store := &memStore{}
	s, f := newQuietServiceOn(t, store)
	input := startHeldSupervision(t, s, f, machine, session)
	s.UserSpoke(ctx, SessionRef{MachineID: machine, SessionID: session})
	restarted, node := newQuietServiceOn(t, store)
	failSupervisionIf(t, restarted.supervising(session), "restart restored the released push hold")
	for _, tc := range []struct {
		name string
		item proto.Item
	}{
		{name: "owner text", item: proto.Item{Role: "user", Kind: proto.KindText, Text: "My request."}},
		{name: "owner image", item: proto.Item{Role: "user", Kind: proto.KindImage}},
		{name: "absorbed interjection", item: proto.Item{Role: "user", Kind: proto.KindText, Text: "My request.", Queued: true}},
		{name: "interrupt", item: proto.Item{Role: "system", Kind: proto.KindNotice, Text: userStoppedNotice}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.item.Seq = 2
			node.mu.Lock()
			node.items = []proto.Item{input, tc.item}
			node.mu.Unlock()
			if _, err := restarted.toolSupervisionFinish(t.Context(), session, silentSupervisionFinish); err == nil {
				t.Fatal("a stale supervision delivery could hide this turn")
			}
		})
	}
	node.mu.Lock()
	node.items = []proto.Item{input}
	node.itemsFail = 1
	node.mu.Unlock()
	if _, err := restarted.toolSupervisionFinish(ctx, session, silentSupervisionFinish); err == nil {
		t.Fatal("an unavailable transcript allowed the turn to be hidden")
	}
	if _, err := restarted.toolSupervisionFinish(ctx, session, silentSupervisionFinish); err != nil {
		t.Fatalf("the identical running delivery should pass after a successful read: %v", err)
	}
}

func TestQueuedOwnerInputSupervisionRechecksConcurrentChanges(t *testing.T) {
	const machine, session = "server", "conv1"
	for _, change := range []string{"ended", "replaced", "promoted"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			s, f := newQuietServiceOn(t, &memStore{})
			startHeldSupervision(t, s, f, machine, session)
			s.UserSpoke(ctx, SessionRef{MachineID: machine, SessionID: session})
			f.mu.Lock()
			f.readHooks.afterCall = func(call DeviceCall) {
				var read struct {
					Strict bool `json:"strict_read"`
				}
				if json.Unmarshal(call.Params, &read) != nil || !read.Strict {
					return
				}
				switch change {
				case "ended":
					s.endSupervisionTurn(ctx, session, time.Now(), false)
				case "replaced":
					if err := s.holdPushes(ctx, session); err != nil {
						t.Error(err)
					}
				case "promoted":
					if err := s.promoteSupervision(session); err != nil {
						t.Error(err)
					}
				}
			}
			f.mu.Unlock()
			if receipt, err := s.toolSupervisionFinish(ctx, session, silentSupervisionFinish); change == "promoted" {
				failSupervisionIf(t, err != nil || !strings.Contains(receipt, `"downgraded":true`) || !strings.Contains(receipt, `"visibility":"user"`) || strings.Contains(receipt, `"visibility":"silent"`), "concurrent promoted silent finish = %q, %v", receipt, err)
			} else if err == nil {
				t.Fatalf("the transcript check ignored a concurrent %s transition: %q", change, receipt)
			}
		})
	}
}

func TestQueuedOwnerInputSupervisionPromotion(t *testing.T) {
	const machine, session = "server", "conv1"
	for _, tc := range []struct{ tool, args string }{
		{"supervision_finish", `{"visibility":"user","summary":"Owner input needed."}`},
		{"notify_user", `{"title":"Example result","body":"Ready to inspect."}`},
		{"ask_user", `{"prior_decision":"none","new_context":"new case","why_owner":"priority","wait":false,"questions":[{"recommend":"Publish","question":"Publish now?","options":[{"label":"Publish"},{"label":"Wait"}]}]}`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			ctx := t.Context()
			s, f := newQuietServiceOn(t, &memStore{})
			startHeldSupervision(t, s, f, machine, session)
			s.UserSpoke(ctx, SessionRef{MachineID: machine, SessionID: session})
			if _, err := s.runTool(ctx, machine, session, tc.tool, json.RawMessage(tc.args)); err != nil {
				t.Fatalf("user-facing %s: %v", tc.tool, err)
			}
			if receipt, err := s.toolSupervisionFinish(ctx, session, silentSupervisionFinish); err != nil || !strings.Contains(receipt, `"downgraded":true`) || !strings.Contains(receipt, `"visibility":"user"`) || strings.Contains(receipt, `"visibility":"silent"`) {
				t.Fatalf("a user-facing action must stay visible via downgraded receipt, got %q, %v", receipt, err)
			}
		})
	}
}

// In a synctest bubble: completionRuns.Wait also waits out the Agents business's settle window (15 s) of a turn end.
func TestQueuedOwnerInputSupervisionPushFollowsTheEndingTurn(t *testing.T) {
	for _, boundary := range []string{"separate turns", "continuous turns", "interrupted"} {
		runBubble(t, boundary, func(t *testing.T) {
			ft := newFleetTestOn(t, &memStore{})
			endFleetQueue(t, ft.s)
			fastDone(ft)
			ctx := t.Context()
			work := proto.Session{MachineID: "mac", SessionID: "conv1", Assistant: true, Agent: "codex", Status: proto.StatusWorking, UpdatedAt: time.Now()}
			ft.f.mu.Lock()
			ft.f.sessions[work.MachineID] = nil
			ft.f.known[work.SessionID] = true
			ft.f.mu.Unlock()
			startHeldSupervision(t, ft.s, ft.f, work.MachineID, work.SessionID)
			ft.sessions(work.MachineID, work)
			ft.s.UserSpoke(ctx, SessionRef{MachineID: work.MachineID, SessionID: work.SessionID})
			if _, err := ft.s.toolSupervisionFinish(ctx, work.SessionID, silentSupervisionFinish); err != nil {
				t.Fatal(err)
			}
			done := work
			done.Status, done.LastText = proto.StatusDone, "The routine check completed."
			switch boundary {
			case "separate turns":
				ft.sessions(work.MachineID, done)
				ft.s.fleet.completionRuns.Wait()
				if got := ft.pushesOf(assistantwire.NotifyDone, 1, 0); len(got) != 0 {
					t.Fatalf("supervision completion pushed: %v", got)
				}
				ft.sessions(work.MachineID, work)
			case "interrupted":
				stopped := work
				stopped.Status = proto.StatusInterrupted
				ft.sessions(work.MachineID, stopped)
				if receipt, err := ft.s.toolSupervisionFinish(ctx, work.SessionID, silentSupervisionFinish); err != nil || !strings.Contains(receipt, `"noop":true`) || strings.Contains(receipt, `"visibility":"silent"`) {
					t.Fatalf("interrupted finish = %q, %v; want non-folding no-op", receipt, err)
				}
				ft.sessions(work.MachineID, work)
			}

			ft.f.mu.Lock()
			ft.f.items = append(ft.f.items, proto.Item{Seq: 2, Role: "user", Kind: proto.KindText, Text: "Show my result."})
			ft.f.mu.Unlock()
			done.LastText = "The requested result."
			ft.sessions(work.MachineID, done)
			if got := ft.pushesOf(assistantwire.NotifyDone, 1, 2*time.Second); len(got) != 1 || got[0].Body != done.LastText {
				t.Fatalf("owner completion push = %v", got)
			}
		})
	}
}

func TestSupervisionHoldExpiry(t *testing.T) {
	ctx := t.Context()
	st := &memStore{}
	now := time.Now()
	holds := map[string]supervisionHold{
		"expired": {At: now.Add(-superviseHoldMax - time.Minute), Visible: true},
		"conv1":   {At: now},
	}
	requireSupervisionOK(t, st.PutSetting(ctx, supervisionHoldsKey, holds))
	s, _ := newQuietServiceOn(t, st)
	failSupervisionIf(t, s.supervising("expired") || !s.supervising("conv1"), "startup did not distinguish expired and active holds")
	if receipt, err := s.toolSupervisionFinish(ctx, "expired", silentSupervisionFinish); err != nil || !strings.Contains(receipt, `"noop":true`) {
		t.Fatalf("cleared expired hold finish = %q, %v; ordinary no-op expected", receipt, err)
	}
	// A persisted but not yet swept expired hold has its own actionable reason.
	s.supervise.mu.Lock()
	s.supervise.holds["expired-live"] = supervisionHold{At: now.Add(-superviseHoldMax - time.Minute)}
	s.supervise.mu.Unlock()
	if _, err := s.toolSupervisionFinish(ctx, "expired-live", silentSupervisionFinish); !errors.Is(err, errSupervisionFinishExpired) {
		t.Fatalf("expired hold finish error = %v, want %v", err, errSupervisionFinishExpired)
	}
	assertStored := func(want int) {
		t.Helper()
		var stored map[string]supervisionHold
		if _, err := st.Setting(ctx, supervisionHoldsKey, &stored); err != nil {
			t.Fatal(err)
		}
		if _, expired := stored["expired"]; expired || len(stored) != want {
			t.Fatalf("stored holds = %v, want %d active entries", stored, want)
		}
	}
	assertStored(1)
	failSupervisionIf(t, !s.expireSupervisionHolds(ctx, now.Add(superviseHoldMax+time.Minute)), "the running manager did not expire its hold")
	assertStored(0)
}

func TestSupervisionHoldFollowsBackgroundForkAcrossRestart(t *testing.T) {
	ctx := t.Context()
	database, err := db.Open(ctx, newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	requireSupervisionOK(t, err)
	defer database.Close()
	s, f := newQuietServiceOn(t, database)
	setSettings(t, s, func(v *Settings) { v.BackgroundSupervisor = "background" })
	s.registerBackgroundRoundFork(ctx, "server", "fork", "background")
	requireSupervisionOK(t, s.holdPushes(ctx, "background"))

	f.settings = nil // subsequent managers load the configured supervisor from Postgres
	restarted := newServiceOn(t, f, database)
	if _, err := restarted.toolSupervisionFinish(ctx, "fork", silentSupervisionFinish); err != nil {
		t.Fatalf("background fork lost its base hold: %v", err)
	}
	requireSupervisionOK(t, restarted.promoteSupervision("fork"))
	promoted := newServiceOn(t, f, database)
	if receipt, err := promoted.toolSupervisionFinish(ctx, "fork", silentSupervisionFinish); err != nil || !strings.Contains(receipt, `"downgraded":true`) || !strings.Contains(receipt, `"visibility":"user"`) || strings.Contains(receipt, `"visibility":"silent"`) {
		t.Fatalf("background fork lost its base promotion: %q, %v", receipt, err)
	}
	requireSupervisionOK(t, promoted.releasePushes(ctx, "fork"))
	released := newServiceOn(t, f, database)
	failSupervisionIf(t, released.supervising("background"), "the released background hold came back")
}

func TestSupervisionHoldSurvivesRoutineTools(t *testing.T) {
	t.Run("task_scope", func(t *testing.T) {
		s, _, todo := newSupervisedService(t)
		ctx := t.Context()
		requireSupervisionOK(t, s.holdPushes(ctx, "conv1"))
		if _, err := runJSON(t, s, "conv1", "task_scope", scopeArgs(todo.ID)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.toolSupervisionFinish(ctx, "conv1", silentSupervisionFinish); err != nil {
			t.Fatalf("task_scope changed the hold: %v", err)
		}
	})
	t.Run("interaction_answer", func(t *testing.T) {
		s, _, _, ix := answerService(t)
		ctx := t.Context()
		const conversation = "conv-assistant"
		requireSupervisionOK(t, s.holdPushes(ctx, conversation))
		q := ix.Questions[0]
		if _, err := runTool(s, conversation, "interaction_answer", answerArgs(ix.ID, map[string]string{q.Question: q.Options[1].Label})); err != nil {
			t.Fatal(err)
		}
		if _, err := s.toolSupervisionFinish(ctx, conversation, silentSupervisionFinish); err != nil {
			t.Fatalf("interaction_answer changed the hold: %v", err)
		}
	})
}

func TestSupervisionHoldClearsBeforeFinishedPush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // as in TestQueuedOwnerInputSupervisionPushFollowsTheEndingTurn
		ft := newFleetTestOn(t, &memStore{})
		endFleetQueue(t, ft.s)
		fastDone(ft)
		ctx := t.Context()
		work := proto.Session{MachineID: "mac", SessionID: "conv1", Assistant: true, Agent: "codex", Status: proto.StatusWorking, UpdatedAt: time.Now()}
		done := work
		done.Status, done.LastText = proto.StatusDone, "Routine check complete."
		requireSupervisionOK(t, ft.s.holdPushes(ctx, work.SessionID))
		ft.sessions("mac", work)
		ft.sessions("mac", done)
		failSupervisionIf(t, ft.s.supervising(work.SessionID), "the completed supervision hold is still active")
		ft.s.fleet.completionRuns.Wait()
		if got := ft.pushesOf(assistantwire.NotifyDone, 1, 0); len(got) != 0 {
			t.Fatalf("quiet supervision completion was pushed: %v", got)
		}
		ft.sessions("mac", work)
		done.LastText = "The requested result."
		ft.sessions("mac", done)
		if got := ft.pushesOf(assistantwire.NotifyDone, 1, 2*time.Second); len(got) != 1 || got[0].Body != done.LastText {
			t.Fatalf("ordinary completion push = %v", got)
		}
	})
}

func TestSupervisionHoldClearFailurePreventsOwnerSendUntilRetry(t *testing.T) {
	ctx := t.Context()
	st := &memStore{}
	s, _ := newQuietServiceOn(t, st)
	requireSupervisionOK(t, s.holdPushes(ctx, "conv1"))
	writeErr := errors.New("synthetic hold clear failure")
	st.FailPuts(writeErr)
	send := func() error {
		_, err := s.SendParams(ctx, SendParams{MachineID: "server", SessionID: "conv1",
			Params: map[string]any{"text": "Show the latest result."}})
		return err
	}
	if err := send(); !errors.Is(err, writeErr) || s.supervising("conv1") {
		t.Fatalf("owner send with an uncleared durable hold = %v", err)
	}
	st.FailPuts(nil)
	requireSupervisionOK(t, send())
	restarted, _ := newQuietServiceOn(t, st)
	failSupervisionIf(t, restarted.supervising("conv1"), "the cleared hold returned after retry and restart")
}
