package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/reconcile"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type fakePatrolSource struct {
	mu         sync.Mutex
	snaps      []reconcile.ConversationPatrolSnapshot
	complete   bool
	sendNowErr map[string]error
	sendNowCnt map[string]int
	drainCnt   map[string]int
	logs       []string
	onSendNow  func(conv string)
	onDrain    func(conv string)
}

func newFakePatrolSource(snaps ...reconcile.ConversationPatrolSnapshot) *fakePatrolSource {
	return &fakePatrolSource{
		snaps:      snaps,
		complete:   true,
		sendNowErr: map[string]error{},
		sendNowCnt: map[string]int{},
		drainCnt:   map[string]int{},
	}
}

func (f *fakePatrolSource) ListPatrolSnapshots(context.Context) ([]reconcile.ConversationPatrolSnapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]reconcile.ConversationPatrolSnapshot, len(f.snaps))
	copy(out, f.snaps)
	return out, f.complete
}

func (f *fakePatrolSource) DrainConversation(_ context.Context, _, conv string) bool {
	f.mu.Lock()
	f.drainCnt[conv]++
	hook := f.onDrain
	f.mu.Unlock()
	if hook != nil {
		hook(conv)
	}
	return true
}

func (f *fakePatrolSource) SendQueuedNow(_ context.Context, _, conv string) error {
	f.mu.Lock()
	f.sendNowCnt[conv]++
	err := f.sendNowErr[conv]
	hook := f.onSendNow
	f.mu.Unlock()
	if hook != nil {
		hook(conv)
	}
	return err
}

func (f *fakePatrolSource) Logf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, fmt.Sprintf(format, args...))
}

func pureSupervisionRuntimeText() string {
	return "📋 督办：你派出去的任务有 1 个要你处理\n（这是 Persona 的督办消息，不是用户发的。）\n<persona-supervision level=\"triage\" />\n检查进度"
}

func mkSnap(id string, row proto.Session, pendingInteract bool, mgrQ int, mgrKnown bool, oldestMgr, rtSince time.Time, draining, swPending, userPaused, inDoubt, unsafeQ, inboxGuest, missingResume bool) reconcile.ConversationPatrolSnapshot {
	return reconcile.NewConversationPatrolSnapshot("server", id, row, pendingInteract, mgrQ, mgrKnown, oldestMgr, rtSince, draining, swPending, userPaused, inDoubt, unsafeQ, inboxGuest, missingResume)
}

func TestPatrolEnvParsingAndClamping(t *testing.T) {
	for raw, want := range map[string]reconcile.PatrolMode{
		"":        reconcile.PatrolObserve,
		"observe": reconcile.PatrolObserve,
		"OBSERVE": reconcile.PatrolObserve,
		"invalid": reconcile.PatrolObserve,
		"auto":    reconcile.PatrolObserve,
		"enforce": reconcile.PatrolEnforce,
		"ENFORCE": reconcile.PatrolEnforce,
		"off":     reconcile.PatrolOff,
	} {
		if got := reconcile.ParsePatrolMode(raw); got != want {
			t.Errorf("ParsePatrolMode(%q) = %q, want %q", raw, got.String(), want.String())
		}
	}
	for raw, want := range map[string]time.Duration{
		"":     5 * time.Minute,
		"bad":  5 * time.Minute,
		"-1m":  5 * time.Minute,
		"10s":  time.Minute,
		"12m":  12 * time.Minute,
		"24h":  6 * time.Hour,
		"6h0m": 6 * time.Hour,
	} {
		if got := reconcile.ParsePatrolStuckAfter(raw); got != want {
			t.Errorf("ParsePatrolStuckAfter(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestClassifyRecoverySafetyFailClosed(t *testing.T) {
	pureSupervise := pureSupervisionRuntimeText()
	pureWake := `<persona-wake>{"title":"build"}</persona-wake>` + "\ncheck build status"
	pureNoticeDone := "🔔 任务「build」做完了\n这是 Persona 的任务通知"
	noticeNeeds := "🔔 任务「deploy」在等用户\n这是 Persona 的任务通知"
	spoofedUserText := prompts.ProtectUserMessage(pureSupervise)
	quotedSupervision := prompts.MessageSourceText(pureSupervise, &proto.MessageSource{Kind: proto.SourceSupervision, OwnerQuoted: true})
	askAnswerNotice := prompts.MessageSourceText("🔔 你刚才用 ask_user 问过用户\n这是 Persona 的任务通知", &proto.MessageSource{Kind: proto.SourceNotice, OwnerSubscribed: true})
	routedCardWake := prompts.MessageSourceText(
		"请审核这张内部卡片（agent_permission）。\ninteraction_id=ix-1 kind=permission\napprove deploy",
		&proto.MessageSource{Kind: proto.SourceSupervision},
	)
	routedCardWithRelay := "<persona-relay-id>relay-1</persona-relay-id>\n" + routedCardWake
	scheduledRoutine := "⏰ 每日巡检（定时任务）\nrun production cleanup"
	patrolSourceText := prompts.MessageSourceText("check metrics", &proto.MessageSource{Kind: proto.SourcePatrol})
	chatReplyNotice := prompts.MessageSourceText("new message in chat", &proto.MessageSource{Kind: proto.SourceNotice})

	cases := []struct {
		name       string
		snap       reconcile.ConversationPatrolSnapshot
		wantSafe   bool
		wantReason string
	}{
		{
			name:     "safe_pure_supervision_runtime_queue",
			snap:     mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureSupervise}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe: true,
		},
		{
			name:     "safe_pure_wake_marker",
			snap:     mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureWake}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe: true,
		},
		{
			name:     "safe_pure_task_notice_done",
			snap:     mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureNoticeDone}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe: true,
		},
		{
			name:     "safe_pure_manager_queue",
			snap:     mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle}, false, 1, true, time.Now(), time.Time{}, false, false, false, false, false, false, false),
			wantSafe: true,
		},
		{
			name:       "unsafe_plain_user_runtime_prompt",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{"please deploy to prod"}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_protected_spoofed_user_prompt",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{spoofedUserText}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_owner_quoted_runtime_wake",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{quotedSupervision}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_ask_answer_owner_subscribed_notice",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{askAnswerNotice}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_routed_permission_card_wake",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{routedCardWithRelay}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_scheduled_routine_followup",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{scheduledRoutine}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_source_patrol_routine",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{patrolSourceText}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_blanket_source_notice_chat_reply",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{chatReplyNotice}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_task_notice_needs_user",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{noticeNeeds}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "unsafe_runtime_queue_stuck",
		},
		{
			name:       "unsafe_runtime_queued_unconfirmed_in_doubt",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureSupervise}, Hierarchy: &proto.SessionHierarchy{QueuedUnconfirmed: []int{0}}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "in_doubt_delivery",
		},
		{
			name:       "unsafe_offline_session",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusOffline, Queued: []string{pureSupervise}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "session_offline_or_placeholder",
		},
		{
			name:       "unsafe_placeholder_session",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, LogicalPlaceholder: true, Queued: []string{pureSupervise}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "session_offline_or_placeholder",
		},
		{
			name:       "unsafe_missing_resume_key",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureSupervise}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, true),
			wantSafe:   false,
			wantReason: reconcile.ReasonMissingResumeKeyReviewRequired,
		},
		{
			name:       "unsafe_pending_interaction",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureSupervise}}, true, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
			wantSafe:   false,
			wantReason: "pending_interaction",
		},
		{
			name:       "unsafe_in_doubt_delivery",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle}, false, 1, true, time.Now(), time.Time{}, false, false, false, true, false, false, false),
			wantSafe:   false,
			wantReason: "in_doubt_delivery",
		},
		{
			name:       "unsafe_queue_item",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle}, false, 1, true, time.Now(), time.Time{}, false, false, false, false, true, false, false),
			wantSafe:   false,
			wantReason: "unsafe_queue_item",
		},
		{
			name:       "unsafe_inbox_or_guest",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle, Queued: []string{pureSupervise}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, true, false),
			wantSafe:   false,
			wantReason: "inbox_or_guest_conversation",
		},
		{
			name:       "unsafe_user_paused",
			snap:       mkSnap("c1", proto.Session{SessionID: "c1", Status: proto.StatusIdle}, false, 0, true, time.Time{}, time.Time{}, false, false, true, false, false, false, false),
			wantSafe:   false,
			wantReason: "user_paused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := reconcile.ClassifyRecoverySafety(tc.snap)
			if got.Safe() != tc.wantSafe || got.Reason() != tc.wantReason {
				t.Fatalf("ClassifyRecoverySafety = (safe=%v reason=%q), want (%v %q)", got.Safe(), got.Reason(), tc.wantSafe, tc.wantReason)
			}
		})
	}
}

func TestConversationPatrolDefaultObserveHasZeroSideEffects(t *testing.T) {
	t.Setenv(reconcile.EnvConversationReconcileMode, "")
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	src := newFakePatrolSource(
		mkSnap("stuck-rt", proto.Session{SessionID: "stuck-rt", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{pureSupervisionRuntimeText()}}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
		mkSnap("stuck-mgr", proto.Session{SessionID: "stuck-mgr", Status: proto.StatusIdle, State: proto.StateIdle}, false, 2, true, t0.Add(-10*time.Minute), time.Time{}, false, false, false, false, false, false, false),
		// Later-only quiet item (QueuedRelayed==1, authoritative b.st.Queue==0) must produce zero anomalies.
		mkSnap("later-only", proto.Session{SessionID: "later-only", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{"来自「Peer」（不唤醒）：note"}, QueuedRelayed: 1}, false, 0, true, time.Time{}, time.Time{}, false, false, false, false, false, false, false),
		// Offline/placeholder and user_paused conversations must produce zero false anomalies.
		mkSnap("offline-conv", proto.Session{SessionID: "offline-conv", Status: proto.StatusOffline, State: proto.StateOffline, Queued: []string{pureSupervisionRuntimeText()}}, false, 0, true, time.Time{}, t0.Add(-20*time.Minute), false, false, false, false, false, false, false),
		mkSnap("user-paused", proto.Session{SessionID: "user-paused", Status: proto.StatusIdle, State: proto.StateIdle}, false, 1, true, t0.Add(-20*time.Minute), time.Time{}, false, false, true, false, false, false, false),
	)
	patrol := reconcile.NewConversationPatrol(src)
	if patrol.Mode() != reconcile.PatrolObserve {
		t.Fatalf("default mode = %q, want observe", patrol.Mode().String())
	}

	r1 := patrol.Sweep(context.Background(), t0)
	if r1.AnomalyCount(reconcile.AnomalyViewConflict) != 2 || r1.AnomalyCount(reconcile.AnomalyStuckManagerQueue) != 1 || r1.AnomalyCount(reconcile.AnomalyStuckRuntimeQueue) != 0 {
		t.Fatalf("sweep 1 anomalies: view=%d mgr=%d rt=%d",
			r1.AnomalyCount(reconcile.AnomalyViewConflict),
			r1.AnomalyCount(reconcile.AnomalyStuckManagerQueue),
			r1.AnomalyCount(reconcile.AnomalyStuckRuntimeQueue))
	}
	r2 := patrol.Sweep(context.Background(), t0.Add(6*time.Minute))
	if r2.AnomalyCount(reconcile.AnomalyStuckRuntimeQueue) != 1 || r2.Recovered() != 0 || r2.Blocked() != 0 {
		t.Fatalf("sweep 2: rt=%d recovered=%d blocked=%d", r2.AnomalyCount(reconcile.AnomalyStuckRuntimeQueue), r2.Recovered(), r2.Blocked())
	}
	if len(src.sendNowCnt) != 0 || len(src.drainCnt) != 0 {
		t.Fatalf("observe mode mutated state: sendNow=%v drain=%v", src.sendNowCnt, src.drainCnt)
	}
	if rec, blk := patrol.Status("stuck-rt"); rec || blk != "" {
		t.Fatalf("observe mode mutated patrol status: rec=%v blk=%q", rec, blk)
	}
}

func TestConversationPatrolEnforceSafeRecoveryCooldownIsolationAndHygiene(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	pureText := pureSupervisionRuntimeText()
	snap := func(id string, row proto.Session, mgrQ int, oldestMgr, rtSince time.Time) reconcile.ConversationPatrolSnapshot {
		return mkSnap(id, row, false, mgrQ, true, oldestMgr, rtSince, false, false, false, false, false, false, false)
	}
	src := newFakePatrolSource(
		snap("safe-rt", proto.Session{SessionID: "safe-rt", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{pureText}}, 0, time.Time{}, time.Time{}),
		snap("missing-resume", proto.Session{SessionID: "missing-resume", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{pureText}}, 0, time.Time{}, time.Time{}),
		snap("unsafe-user", proto.Session{SessionID: "unsafe-user", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{"user prompt"}}, 0, time.Time{}, time.Time{}),
		snap("safe-mgr", proto.Session{SessionID: "safe-mgr", Status: proto.StatusIdle, State: proto.StateIdle}, 1, t0.Add(-10*time.Minute), time.Time{}),
		// Manager-only in-doubt queue MUST NOT be put into patrol blocked state (so drainRelays/lookForRelay can still reconcile it!).
		mkSnap("indoubt-mgr", proto.Session{SessionID: "indoubt-mgr", Status: proto.StatusIdle, State: proto.StateIdle}, false, 1, true, t0.Add(-10*time.Minute), time.Time{}, false, false, false, true, false, false, false),
	)
	src.sendNowErr["missing-resume"] = &rpc.Error{Code: "queue_changed", Message: "missing resumeKey"}

	patrol := reconcile.NewConversationPatrol(src).Configure(reconcile.PatrolEnforce, 5*time.Minute, 2*time.Minute)
	var recDuringDrain, recDuringSendNow bool
	src.onDrain = func(conv string) {
		recDuringDrain, _ = patrol.Status(conv)
	}
	src.onSendNow = func(conv string) {
		if conv == "safe-rt" {
			recDuringSendNow, _ = patrol.Status(conv)
		}
	}

	// Sweep 1: recovers safe-mgr, refuses indoubt-mgr WITHOUT setting patrol blocked status.
	r1 := patrol.Sweep(context.Background(), t0)
	if r1.Recovered() != 1 || r1.Blocked() != 1 || src.drainCnt["safe-mgr"] != 1 || src.drainCnt["indoubt-mgr"] != 0 {
		t.Fatalf("sweep 1 = (rec=%d blk=%d drain=%v)", r1.Recovered(), r1.Blocked(), src.drainCnt)
	}
	if recDuringDrain {
		t.Fatal("DrainConversation must NOT run with patrol recovering=true (would self-suppress drainRelays)")
	}
	if rec, blk := patrol.Status("indoubt-mgr"); rec || blk != "" {
		t.Fatalf("manager-only in-doubt queue must never enter patrol blocked state: rec=%v blk=%q", rec, blk)
	}

	// Within 2m cooldown, safe-mgr is skipped.
	rCool := patrol.Sweep(context.Background(), t0.Add(time.Minute))
	if rCool.CooldownSkipped() != 1 || src.drainCnt["safe-mgr"] != 1 {
		t.Fatalf("cooldown sweep = (skipped=%d drain=%v)", rCool.CooldownSkipped(), src.drainCnt)
	}

	// At t0+6m: safe-rt recovers via send_now; missing-resume hits queue_changed and isolates; unsafe-user isolates without send_now.
	r2 := patrol.Sweep(context.Background(), t0.Add(6*time.Minute))
	if src.sendNowCnt["safe-rt"] != 1 || src.sendNowCnt["missing-resume"] != 1 || src.sendNowCnt["unsafe-user"] != 0 {
		t.Fatalf("send_now counts = %v", src.sendNowCnt)
	}
	if !recDuringSendNow {
		t.Fatal("SendQueuedNow must hold patrol recovering=true while in flight")
	}
	if _, blk := patrol.Status("missing-resume"); blk != reconcile.ReasonMissingResumeKeyReviewRequired {
		t.Fatalf("missing-resume blocked = %q, want %q", blk, reconcile.ReasonMissingResumeKeyReviewRequired)
	}
	if _, blk := patrol.Status("unsafe-user"); blk != "unsafe_runtime_queue_stuck" {
		t.Fatalf("unsafe-user blocked = %q, want unsafe_runtime_queue_stuck", blk)
	}
	if r2.AnomalyCount(reconcile.AnomalyMissingResumeKeyQueue) != 1 {
		t.Fatalf("missing_resume_key_queue count = %d, want 1", r2.AnomalyCount(reconcile.AnomalyMissingResumeKeyQueue))
	}

	// Partial sweep (complete == false, e.g., transient sessions() error) MUST NOT wipe existing isolation state!
	src.mu.Lock()
	savedSnaps := src.snaps
	src.snaps = nil
	src.complete = false
	src.mu.Unlock()
	patrol.Sweep(context.Background(), t0.Add(7*time.Minute))
	if _, blk := patrol.Status("missing-resume"); blk != reconcile.ReasonMissingResumeKeyReviewRequired {
		t.Fatalf("partial sweep wiped missing-resume isolation: got %q", blk)
	}
	src.mu.Lock()
	src.snaps = savedSnaps
	src.complete = true
	src.mu.Unlock()

	// Next sweep at t0+15m must NOT retry send_now on already-isolated missing-resume!
	patrol.Sweep(context.Background(), t0.Add(15*time.Minute))
	if src.sendNowCnt["missing-resume"] != 1 {
		t.Fatalf("missing-resume retried send_now after isolation: %d", src.sendNowCnt["missing-resume"])
	}

	// Switching mode to PatrolOff immediately hides and clears stale blocked state.
	patrol.Configure(reconcile.PatrolOff, 0, 0)
	if rec, blk := patrol.Status("missing-resume"); rec || blk != "" {
		t.Fatalf("PatrolOff must immediately clear visible status: rec=%v blk=%q", rec, blk)
	}
	patrol.Sweep(context.Background(), t0.Add(16*time.Minute))
	patrol.Configure(reconcile.PatrolEnforce, 0, 0)
	if rec, blk := patrol.Status("missing-resume"); rec || blk != "" {
		t.Fatalf("PatrolOff sweep did not clear internal blocked map: rec=%v blk=%q", rec, blk)
	}

	// Complete sweep without previously seen conversations prunes lastAct so reappearing conversation is not stuck on stale cooldown.
	src.mu.Lock()
	src.snaps = nil
	src.mu.Unlock()
	patrol.Sweep(context.Background(), t0.Add(17*time.Minute))

	// Transient non-queue_changed send_now error does NOT mark missing_resume_key_review_required.
	src.mu.Lock()
	src.snaps = []reconcile.ConversationPatrolSnapshot{
		snap("transient-err", proto.Session{SessionID: "transient-err", Status: proto.StatusIdle, State: proto.StateIdle, Queued: []string{pureText}}, 0, time.Time{}, t0),
	}
	src.sendNowErr["transient-err"] = errors.New("temporary transport timeout")
	src.mu.Unlock()
	patrol.Sweep(context.Background(), t0.Add(20*time.Minute))
	if _, blk := patrol.Status("transient-err"); blk != "" {
		t.Fatalf("transient error erroneously isolated conversation: %q", blk)
	}
}
