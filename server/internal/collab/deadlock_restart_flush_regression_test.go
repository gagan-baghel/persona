package collab_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/collab"
	"github.com/nwverse/persona/server/internal/collabwire"
)

type failPutRunStore struct {
	collab.Store
	failPutRun atomic.Bool
}

func (s *failPutRunStore) PutRun(ctx context.Context, r collabwire.GroupRun) error {
	if s.failPutRun.Load() {
		return errors.New("injected PutRun failure")
	}
	return s.Store.PutRun(ctx, r)
}

func TestEventListenerAndMessagingSinkReentrancyDoesNotDeadlock(t *testing.T) {
	t.Run("event_listener_calls_BuildTurnContext_and_SubscribeEvents", func(t *testing.T) {
		ctx := context.Background()
		clock := newFakeClock()
		var (
			eng        *collab.Engine
			ctxErr     error
			gotContext atomic.Bool
		)
		eng = collab.NewEngine(
			collab.NewMemoryStore(),
			collab.WithClock(clock.Now),
			collab.WithEventListener(func(ev collabwire.CollabEvent) {
				if ev.Kind != collabwire.CollabEventKindTurnIssued {
					return
				}
				run, err := eng.GetRun(ctx, ev.RunID)
				if err != nil {
					ctxErr = err
					return
				}
				if run.ActiveTurn == nil {
					ctxErr = errors.New("expected active turn on TurnIssued")
					return
				}
				if _, err := eng.BuildTurnContext(ctx, *run.ActiveTurn); err != nil {
					ctxErr = err
					return
				}
				eng.SubscribeEvents(func(collabwire.CollabEvent) {})
				gotContext.Store(true)
			}),
		)

		g, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{
			ID:            "grp_reenter",
			Name:          "Reentrancy Group",
			DefaultPolicy: collabwire.RunPolicy{Mode: collabwire.RunPolicyModeLinear},
		})
		if err != nil {
			t.Fatalf("CreateGroup: %v", err)
		}
		for _, m := range []collabwire.AddMemberRequest{
			{GroupID: g.ID, ParticipantID: "p_owner", DisplayName: "Owner", Kind: collabwire.ParticipantKindHuman, Role: collabwire.GroupMemberRoleOwner},
			{GroupID: g.ID, ParticipantID: "p_coder", DisplayName: "Coder", Kind: collabwire.ParticipantKindCodingAgent, Role: collabwire.GroupMemberRoleMember},
		} {
			if _, err := eng.AddMember(ctx, m); err != nil {
				t.Fatalf("AddMember(%s): %v", m.ParticipantID, err)
			}
		}

		done := make(chan error, 1)
		go func() {
			_, err := eng.PostMessage(ctx, collabwire.PostMessageRequest{
				GroupID:  g.ID,
				SenderID: "p_owner",
				Text:     "@p_coder build context on TurnIssued",
			})
			done <- err
		}()

		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("PostMessage: %v", err)
			}
		case <-timer.C:
			t.Fatal("deadlock: PostMessage held Engine mutex while invoking EventListener")
		}
		if ctxErr != nil {
			t.Fatalf("re-entrant listener error: %v", ctxErr)
		}
		if !gotContext.Load() {
			t.Fatal("expected TurnIssued listener to build turn context re-entrantly")
		}
	})

	t.Run("messaging_sink_calls_SetGroupPinned_reentrantly", func(t *testing.T) {
		ctx := context.Background()
		clock := newFakeClock()
		var (
			eng       *collab.Engine
			armed     atomic.Bool
			reentered atomic.Bool
			reentErr  error
		)
		eng = collab.NewEngine(
			collab.NewMemoryStore(),
			collab.WithClock(clock.Now),
			collab.WithMessagingChangedSink(func(changed wire.MessagingChanged) {
				if !armed.Load() || len(changed.Conversations) == 0 || changed.Conversations[0] != "grp_pin_reenter" {
					return
				}
				if reentered.CompareAndSwap(false, true) {
					_, reentErr = eng.SetGroupPinned(ctx, "grp_pin_reenter", false)
				}
			}),
		)

		g, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{
			ID:   "grp_pin_reenter",
			Name: "Pin Reentrancy",
		})
		if err != nil {
			t.Fatalf("CreateGroup: %v", err)
		}
		armed.Store(true)

		done := make(chan error, 1)
		go func() {
			_, err := eng.SetGroupPinned(ctx, g.ID, true)
			done <- err
		}()

		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("SetGroupPinned: %v", err)
			}
		case <-timer.C:
			t.Fatal("deadlock: SetGroupPinned held Engine mutex while invoking MessagingChangedSink")
		}
		if reentErr != nil {
			t.Fatalf("re-entrant SetGroupPinned error: %v", reentErr)
		}
		got, err := eng.GetGroup(ctx, g.ID)
		if err != nil {
			t.Fatalf("GetGroup: %v", err)
		}
		if got.Pinned {
			t.Fatal("expected re-entrant SetGroupPinned(false) to take effect")
		}
	})
}

func TestFailedTransitionEmitsNoPhantomEvents(t *testing.T) {
	t.Run("chair_evaluate_no_eligible_speakers", func(t *testing.T) {
		ctx := context.Background()
		eng, g, clock := setupRoundtableGroup(t, 3, 2)

		var (
			evMu   sync.Mutex
			events []collabwire.CollabEvent
		)
		eng.SubscribeEvents(func(ev collabwire.CollabEvent) {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		})

		run, err := eng.StartRoundtable(ctx, collabwire.StartRoundtableRequest{
			GroupID:     g.ID,
			Topic:       "Phantom event regression",
			Policy:      collabwire.RunPolicy{ChairID: "p_chair", ParticipantOrder: []collabwire.ParticipantID{"p_coder"}},
			AutoConfirm: true,
		})
		if err != nil || run.ActiveTurn == nil {
			t.Fatalf("StartRoundtable: %+v (%v)", run, err)
		}
		if _, err := eng.SubmitTurn(ctx, collabwire.SubmitTurnRequest{
			Permit:       *run.ActiveTurn,
			Text:         "Round 1 statement with evidence.",
			EvidenceRefs: []string{"doc://ev1"},
		}); err != nil {
			t.Fatalf("SubmitTurn: %v", err)
		}

		// Demote all autonomous non-chair agents to observer so scheduling the next round fails.
		for _, id := range []collabwire.ParticipantID{"p_coder", "p_reviewer"} {
			if _, err := eng.AddMember(ctx, collabwire.AddMemberRequest{
				GroupID:       g.ID,
				ParticipantID: id,
				DisplayName:   string(id),
				Kind:          collabwire.ParticipantKindCodingAgent,
				Role:          collabwire.GroupMemberRoleObserver,
			}); err != nil {
				t.Fatalf("demote %s: %v", id, err)
			}
		}

		beforeMsgs, _, _, err := eng.ListGroupMessages(ctx, g.ID, 0, 0, 50)
		if err != nil {
			t.Fatalf("ListGroupMessages(before): %v", err)
		}
		evMu.Lock()
		events = nil
		evMu.Unlock()

		clock.Advance(time.Second)
		_, err = eng.ChairEvaluate(ctx, collabwire.ChairDecisionRequest{
			GroupID:   g.ID,
			RunID:     run.ID,
			ChairID:   "p_chair",
			Converged: false,
			Summary:   "Should not be persisted on failed transition",
		})
		if !errors.Is(err, collab.ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy when no speakers remain, got %v", err)
		}

		evMu.Lock()
		gotEvents := append([]collabwire.CollabEvent(nil), events...)
		evMu.Unlock()
		if len(gotEvents) != 0 {
			t.Fatalf("expected zero phantom events on failed ChairEvaluate, got %+v", gotEvents)
		}

		afterMsgs, _, _, err := eng.ListGroupMessages(ctx, g.ID, 0, 0, 50)
		if err != nil {
			t.Fatalf("ListGroupMessages(after): %v", err)
		}
		if len(afterMsgs) != len(beforeMsgs) {
			t.Fatalf("expected no stray chair summary message on failed ChairEvaluate, got %d -> %d messages", len(beforeMsgs), len(afterMsgs))
		}
	})

	t.Run("confirm_roundtable_put_run_error", func(t *testing.T) {
		ctx := context.Background()
		clock := newFakeClock()
		store := &failPutRunStore{Store: collab.NewMemoryStore()}
		eng, g, _ := setupStandardGroup(t, store, clock, collabwire.RunPolicy{
			Mode:    collabwire.RunPolicyModeRoundtable,
			ChairID: "p_chair",
		})
		if _, err := eng.AddMember(ctx, collabwire.AddMemberRequest{
			GroupID:       g.ID,
			ParticipantID: "p_chair",
			DisplayName:   "Chair",
			Kind:          collabwire.ParticipantKindLeaderAgent,
			Role:          collabwire.GroupMemberRoleChair,
		}); err != nil {
			t.Fatalf("AddMember(p_chair): %v", err)
		}

		run, err := eng.StartRoundtable(ctx, collabwire.StartRoundtableRequest{
			GroupID:     g.ID,
			Topic:       "Confirm PutRun failure",
			AutoConfirm: false,
		})
		if err != nil {
			t.Fatalf("StartRoundtable: %v", err)
		}

		var gotEvents []collabwire.CollabEvent
		eng.SubscribeEvents(func(ev collabwire.CollabEvent) {
			gotEvents = append(gotEvents, ev)
		})

		store.failPutRun.Store(true)
		if _, err := eng.ConfirmRoundtableAgenda(ctx, g.ID, run.ID, "p_chair", []string{"Item 1"}); err == nil {
			t.Fatal("expected ConfirmRoundtableAgenda to fail when PutRun fails")
		}
		if len(gotEvents) != 0 {
			t.Fatalf("expected zero phantom events when PutRun fails in ConfirmRoundtableAgenda, got %+v", gotEvents)
		}
	})
}

func TestTakeoverQuarantineAuthSurvivesFileStoreRestartAndNilActiveTurn(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock()
	snapPath := filepath.Join(t.TempDir(), "takeover_auth.json")

	store1, err := collab.NewFileStore(snapPath)
	if err != nil {
		t.Fatalf("NewFileStore(1): %v", err)
	}
	eng1, g, _ := setupStandardGroup(t, store1, clock, collabwire.RunPolicy{
		Mode: collabwire.RunPolicyModeLinear,
	})
	if _, err := eng1.AddMember(ctx, collabwire.AddMemberRequest{
		GroupID:       g.ID,
		ParticipantID: "p_chair",
		DisplayName:   "Chair",
		Kind:          collabwire.ParticipantKindLeaderAgent,
		Role:          collabwire.GroupMemberRoleChair,
	}); err != nil {
		t.Fatalf("AddMember(p_chair): %v", err)
	}

	// Run 1: active linear permit revoked by owner takeover.
	post1, err := eng1.PostMessage(ctx, collabwire.PostMessageRequest{
		GroupID:  g.ID,
		SenderID: "p_owner",
		Text:     "@p_coder investigate outage",
	})
	if err != nil || post1.Run == nil || post1.Run.ActiveTurn == nil {
		t.Fatalf("PostMessage: %+v (%v)", post1, err)
	}
	revokedPermit := *post1.Run.ActiveTurn
	if _, _, err := eng1.Takeover(ctx, g.ID, "p_owner", "pause active linear run"); err != nil {
		t.Fatalf("Takeover(linear): %v", err)
	}

	// Run 2: roundtable in draft_agenda (ActiveTurn == nil) taken over by owner.
	draftRun, err := eng1.StartRoundtable(ctx, collabwire.StartRoundtableRequest{
		GroupID:     g.ID,
		Topic:       "Draft roundtable",
		Policy:      collabwire.RunPolicy{ChairID: "p_chair"},
		AutoConfirm: false,
	})
	if err != nil {
		t.Fatalf("StartRoundtable(draft): %v", err)
	}
	if _, _, err := eng1.Takeover(ctx, g.ID, "p_owner", "cancel draft roundtable"); err != nil {
		t.Fatalf("Takeover(draft): %v", err)
	}

	// Simulate process restart by reloading the snapshot from disk into a fresh Engine.
	store2, err := collab.NewFileStore(snapPath)
	if err != nil {
		t.Fatalf("NewFileStore(2): %v", err)
	}
	eng2 := collab.NewEngine(store2, collab.WithClock(clock.Now))

	// 1. Non-holder speaker must still be rejected after restart.
	nonHolder := revokedPermit
	nonHolder.SpeakerID = "p_reviewer"
	if _, err := eng2.SubmitTurn(ctx, collabwire.SubmitTurnRequest{
		Permit: nonHolder,
		Text:   "Forged non-holder post-restart quarantine",
	}); !errors.Is(err, collab.ErrUnauthorizedSpeaker) {
		t.Fatalf("non-holder after restart: got %v, want ErrUnauthorizedSpeaker", err)
	}

	// 2. Fabricated TurnID must still be rejected after restart.
	forgedTurn := revokedPermit
	forgedTurn.TurnID = "turn_forged_after_restart"
	if _, err := eng2.SubmitTurn(ctx, collabwire.SubmitTurnRequest{
		Permit: forgedTurn,
		Text:   "Forged turn ID after restart",
	}); !errors.Is(err, collab.ErrStaleTurnPermit) {
		t.Fatalf("forged TurnID after restart: got %v, want ErrStaleTurnPermit", err)
	}

	// 3. A run taken over with ActiveTurn == nil must reject stale-epoch turns after restart.
	if _, err := eng2.SubmitTurn(ctx, collabwire.SubmitTurnRequest{
		Permit: collabwire.TurnPermit{
			GroupID:   g.ID,
			RunID:     draftRun.ID,
			Epoch:     draftRun.Epoch,
			TurnID:    "turn_never_issued",
			SpeakerID: "p_coder",
		},
		Text: "Forged turn on draft_agenda run after restart",
	}); !errors.Is(err, collab.ErrStaleTurnPermit) {
		t.Fatalf("draft run with nil ActiveTurn after restart: got %v, want ErrStaleTurnPermit", err)
	}

	// 4. Genuine revoked permit holder must still be quarantined cleanly after restart.
	quarantined, err := eng2.SubmitTurn(ctx, collabwire.SubmitTurnRequest{
		Permit: revokedPermit,
		Text:   "Genuine late reply after restart",
	})
	if err != nil || !quarantined.Quarantined || !quarantined.Message.ReturnedAfterTakeover {
		t.Fatalf("expected genuine revoked permit to quarantine after restart, got %+v (%v)", quarantined, err)
	}
}

func TestFileStoreFlushFailureRollsBackInMemoryStateAndCleansTempFile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	snapPath := filepath.Join(dir, "state.json")

	store, err := collab.NewFileStore(snapPath)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	origGroup := collabwire.Group{
		ID:        "grp_atomic",
		Name:      "Original Name",
		Epoch:     1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.PutGroup(ctx, origGroup); err != nil {
		t.Fatalf("PutGroup(initial): %v", err)
	}
	if _, _, err := store.AppendMessage(ctx, collabwire.GroupMessage{
		ID:        "msg_000001",
		GroupID:   origGroup.ID,
		Epoch:     1,
		Revision:  1,
		SenderID:  "p_owner",
		Kind:      collabwire.GroupMessageKindStatement,
		Text:      "persisted message",
		CreatedAt: now,
	}); err != nil {
		t.Fatalf("AppendMessage(initial): %v", err)
	}

	// Replace snapshot file with a non-empty directory so os.Rename(tmp, snapPath) fails deterministically.
	if err := os.Remove(snapPath); err != nil {
		t.Fatalf("os.Remove(snapPath): %v", err)
	}
	if err := os.Mkdir(snapPath, 0o700); err != nil {
		t.Fatalf("os.Mkdir(snapPath): %v", err)
	}
	if err := os.WriteFile(filepath.Join(snapPath, "blocker"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	// Failed AppendMessage must not stay in RAM.
	if _, _, err := store.AppendMessage(ctx, collabwire.GroupMessage{
		ID:        "msg_000002",
		GroupID:   origGroup.ID,
		Epoch:     1,
		Revision:  1,
		SenderID:  "p_owner",
		Kind:      collabwire.GroupMessageKindStatement,
		Text:      "uncommitted message",
		CreatedAt: now.Add(time.Second),
	}); err == nil {
		t.Fatal("expected AppendMessage to fail when snapshot rename fails")
	}

	// Failed PutGroup must not stay in RAM.
	mutatedGroup := origGroup
	mutatedGroup.Name = "Uncommitted Name"
	if err := store.PutGroup(ctx, mutatedGroup); err == nil {
		t.Fatal("expected PutGroup to fail when snapshot rename fails")
	}

	// Failed PutRun must not stay in RAM.
	if err := store.PutRun(ctx, collabwire.GroupRun{
		ID:      "run_000099",
		GroupID: origGroup.ID,
		Status:  collabwire.GroupRunStatusRunning,
	}); err == nil {
		t.Fatal("expected PutRun to fail when snapshot rename fails")
	}

	msgs, _, _, err := store.ListMessages(ctx, origGroup.ID, 0, 0, 10)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].ID != "msg_000001" {
		t.Fatalf("expected uncommitted message rolled back from RAM, got %+v", msgs)
	}
	gotGroup, ok, err := store.GetGroup(ctx, origGroup.ID)
	if err != nil || !ok {
		t.Fatalf("GetGroup: ok=%v err=%v", ok, err)
	}
	if gotGroup.Name != "Original Name" || !gotGroup.UpdatedAt.Equal(now) {
		t.Fatalf("expected group state rolled back from RAM, got %+v", gotGroup)
	}
	if _, found, err := store.GetRun(ctx, "run_000099"); err != nil || found {
		t.Fatalf("expected failed PutRun rolled back from RAM, got found=%v err=%v", found, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("expected temp snapshot file to be cleaned up on rename failure, found %s", entry.Name())
		}
	}
}
