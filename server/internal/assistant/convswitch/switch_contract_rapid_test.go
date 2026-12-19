package convswitch

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// ---------- chat operation id and result contract ----------

// TestRapidChatOperationIDContract pins the deterministic, length/prefix-based
// operation identity used to dedupe redelivered chat card clicks.
func TestRapidChatOperationIDContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		message := rapid.String().Draw(t, "message")
		trimmed := strings.TrimSpace(message)
		id := chatOperationID(message)

		if id != chatOperationID(message) {
			t.Fatal("operation id must be deterministic")
		}
		if id != chatOperationID("  "+message+"  ") && trimmed != "" {
			// Trimming is the only normalization; whitespace padding must not change it.
			if chatOperationID("  "+message+"  ") != chatOperationID(message) {
				t.Fatalf("surrounding whitespace changed id: %q vs %q", id, chatOperationID("  "+message+"  "))
			}
		}
		long := len(trimmed) > 122 || strings.HasPrefix(trimmed, "h_")
		if long {
			if !strings.HasPrefix(id, "fb_sw_h_") || len(id) != len("fb_sw_h_")+64 {
				t.Fatalf("long/h_ message id=%q want fb_sw_h_<64 hex>", id)
			}
		} else {
			if want := "fb_sw_" + trimmed; id != want {
				t.Fatalf("short id=%q want %q", id, want)
			}
		}
	})
}

// TestRapidChatResultMapping ensures only the three journaled outcomes pass
// through; every other state (including Ready and the zero value) is refused.
func TestRapidChatResultMapping(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		outcome := rapidDrawOutcome(t)
		item := ConversationSwitchItem{Outcome: outcome}
		got := chatResult(item)
		switch outcome {
		case Switched, Switching, Queued:
			if got.Outcome != assistantwire.ChatSwitchOutcome(outcome) || got.ReasonKey != "" {
				t.Fatalf("outcome %q must pass through without reason: %+v", outcome, got)
			}
		default:
			if got.Outcome != assistantwire.ChatRefused || got.ReasonKey != "assistant-feishu_cards.model_refused" {
				t.Fatalf("outcome %q must map to refused: %+v", outcome, got)
			}
		}
	})
}

// ---------- FollowHandoffs cooldown state machine ----------

type followSMRecord struct {
	target string
	at     time.Time
}

type followHandoffSM struct {
	f      *FollowHandoffs
	now    time.Time
	failed map[string]followSMRecord
}

func newFollowHandoffSM() *followHandoffSM {
	return &followHandoffSM{f: &FollowHandoffs{}, now: rapidBaseTime, failed: map[string]followSMRecord{}}
}

func (m *followHandoffSM) drawSID(t *rapid.T) string {
	return rapidDrawString(t, "sid", "s1", "s2", "s3")
}

func (m *followHandoffSM) drawTarget(t *rapid.T) string {
	return rapidDrawString(t, "target", "agy", "claude", "codex", "codex-backup")
}

func (m *followHandoffSM) NoteFailure(t *rapid.T) {
	sid, target := m.drawSID(t), m.drawTarget(t)
	age := time.Duration(rapid.Int64Range(0, int64(FollowHandoffRetry)+int64(time.Minute)).Draw(t, "ageNs"))
	at := m.now.Add(-age)
	m.f.Note(sid, target, at, true)
	m.failed[sid] = followSMRecord{target: target, at: at}
}

func (m *followHandoffSM) NoteSuccess(t *rapid.T) {
	sid := m.drawSID(t)
	m.f.Note(sid, m.drawTarget(t), m.now, false)
	delete(m.failed, sid)
}

func (m *followHandoffSM) Advance(t *rapid.T) {
	m.now = m.now.Add(time.Duration(rapid.Int64Range(0, int64(2*FollowHandoffRetry)).Draw(t, "advanceNs")))
}

func (m *followHandoffSM) DuplicateFailure(t *rapid.T) {
	// Re-delivery of the same failure signal must not extend/alter the record
	// in a way that changes the cooldown boundary contract.
	sid, target := m.drawSID(t), m.drawTarget(t)
	if rec, ok := m.failed[sid]; ok && rapid.Bool().Draw(t, "sameSignal") {
		m.f.Note(sid, rec.target, rec.at, true)
	} else {
		m.f.Note(sid, target, m.now, true)
		m.failed[sid] = followSMRecord{target: target, at: m.now}
	}
}

func (m *followHandoffSM) Check(t *rapid.T) {
	t.Helper()
	for sid, rec := range m.failed {
		for _, target := range []string{rec.target, "agy", "claude", "codex", "codex-backup"} {
			got := m.f.Held(sid, target, m.now)
			want := target == rec.target && m.now.Sub(rec.at) < FollowHandoffRetry
			if got != want {
				t.Fatalf("Held(%q,%q,at=%v,now=%v)=%v want %v", sid, target, rec.at, m.now, got, want)
			}
		}
	}
	if m.f.Held("never", "agy", m.now) {
		t.Fatal("unknown session must never be held")
	}
}

func TestRapidFollowHandoffsStateMachine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sm := newFollowHandoffSM()
		t.Repeat(rapid.StateMachineActions(sm))
	})
}

// TestRapidFollowHandoffCooldownBoundary pins the strict half-open window and
// monotonic release: at exactly Retry the handoff is allowed again.
func TestRapidFollowHandoffCooldownBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := rapidBaseTime
		// Seconds around the 30-minute boundary, plus nanosecond jitter.
		ageSec := rapid.Int64Range(1790, 1810).Draw(t, "ageSec")
		age := time.Duration(ageSec) * time.Second
		if rapid.Bool().Draw(t, "jitter") {
			age += time.Duration(rapid.Int64Range(-1_000_000_000, 1_000_000_000).Draw(t, "jitterNs"))
		}
		var f FollowHandoffs
		f.Note("s", "codex", now.Add(-age), true)
		held := f.Held("s", "codex", now)
		want := age < FollowHandoffRetry
		if held != want {
			t.Fatalf("age=%v held=%v want %v (retry=%v)", age, held, want, FollowHandoffRetry)
		}
		// Once released, advancing time further can never re-hold.
		if f.Held("s", "codex", now.Add(FollowHandoffRetry)) {
			t.Fatal("a cooldown that elapsed must not re-arm")
		}
	})
}

// TestRapidFollowHandoffBlocksDuplicatePlan integrates the cooldown with the
// planner: a held target produces no second handoff request, and release or
// success restores eligibility.
func TestRapidFollowHandoffBlocksDuplicatePlan(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := rapidBaseTime
		row := proto.Session{SessionID: "main", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "claude"}
		binding := assistantwire.ModelBinding{Provider: "launcher.codex", Model: "gpt-x"}
		agents := func(_ string, l string) string { return l }

		plan := func(h *FollowHandoffs, at time.Time) (LogicalSwitchRequest, bool) {
			return PlanFollowHandoff("server", "main", row, true, nil, binding, true, at, h, agents)
		}

		if _, ok := plan(nil, now); !ok {
			t.Fatal("eligible baseline must plan a handoff")
		}
		var h FollowHandoffs
		h.Note("main", "codex", now, true)
		if _, ok := plan(&h, now); ok {
			t.Fatal("a failure inside its retry window must suppress the duplicate handoff")
		}
		if _, ok := plan(&h, now.Add(FollowHandoffRetry-time.Nanosecond)); ok {
			t.Fatal("just before the boundary must still be held")
		}
		if _, ok := plan(&h, now.Add(FollowHandoffRetry)); !ok {
			t.Fatal("at the retry boundary the handoff must be allowed again")
		}
		h.Note("main", "codex", now, false)
		if _, ok := plan(&h, now); !ok {
			t.Fatal("a success must forget the failure and restore planning")
		}
	})
}

// ---------- PlanFollowHandoff safety over arbitrary combos ----------

func rapidFollowLauncher(t *rapid.T) string {
	return rapidDrawString(t, "launcher", "claude", "codex", "agy", "agy@profile", "runtime", "team-api",
		proto.ExternalLauncherPrefix+"adapter-demo", "")
}

// TestRapidPlanFollowHandoffSafety generates arbitrary source/target/control
// combinations and checks the universal safety implications of every accepted
// request, plus no-panic on nil callbacks and malformed conversations.
func TestRapidPlanFollowHandoffSafety(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// The machine is a required node identity at every caller; empty values
		// are not a reachable combination, so the planner's well-formedness
		// oracle applies to non-empty machines.
		machine := rapidDrawString(t, "machine", "server", "worker-a", "worker-b")
		sid := rapidDrawSID(t)
		row := proto.Session{
			SessionID: sid, MachineID: machine, Assistant: rapid.Bool().Draw(t, "assistant"),
			Agent:      rapidDrawString(t, "agent", "claude", "codex", "agy", ""),
			Launcher:   rapidFollowLauncher(t),
			SourceKind: rapidDrawString(t, "sourceKind", "", proto.SourceRuntime, "native"),
		}
		if row.SourceKind == proto.SourceRuntime {
			row.SourceInstanceID = rapidDrawString(t, "instance", "rt-a", "rt-b", "")
		}
		known := rapid.Bool().Draw(t, "known")
		var conv *db.LogicalConversation
		if rapid.Bool().Draw(t, "hasConv") {
			conv = &db.LogicalConversation{MachineID: machine, SessionID: sid, Epoch: int64(rapid.IntRange(1, 3).Draw(t, "epoch"))}
			conv.Deleted = rapid.Bool().Draw(t, "deleted")
			ordinal := rapid.IntRange(1, 3).Draw(t, "ordinal")
			conv.Segments = []logwire.Segment{{
				ID: "seg", Ordinal: ordinal, MachineID: machine, SessionID: sid,
				Engine:   rapidDrawString(t, "engine", "claude", "codex", "agy|runtime:rt-a", "claude|external:ext"),
				Launcher: rapidFollowLauncher(t), State: "active",
			}}
			if rapid.Bool().Draw(t, "switchInFlight") {
				conv.Switch = &db.ConversationSwitch{OperationID: "in-flight", Phase: "preparing"}
			}
		}
		provider := "launcher." + rapidFollowLauncher(t)
		if rapid.Bool().Draw(t, "noPrefix") {
			provider = rapidFollowLauncher(t)
		}
		binding := assistantwire.ModelBinding{Provider: provider, Model: rapid.String().Draw(t, "model")}
		hasContent := rapid.Bool().Draw(t, "content")
		now := rapidBaseTime
		var handoffs *FollowHandoffs
		if rapid.Bool().Draw(t, "handoffs") {
			handoffs = &FollowHandoffs{}
			if rapid.Bool().Draw(t, "held") {
				handoffs.Note(sid, strings.TrimPrefix(provider, "launcher."), now, true)
			}
		}
		var agents func(string, string) string
		if rapid.Bool().Draw(t, "agents") {
			agents = func(_ string, l string) string {
				switch l {
				case "claude", "team-api", "runtime":
					return "claude"
				case "codex":
					return "codex"
				case "agy", "agy@profile":
					return "agy"
				}
				return ""
			}
		}
		var runtimeSource func(string, string) string
		if rapid.Bool().Draw(t, "runtimeSrc") {
			runtimeSource = func(_ string, l string) string {
				if l == "runtime" {
					return "rt-a"
				}
				return ""
			}
		}

		req, ok := PlanFollowHandoffWithSource(machine, sid, row, known, conv, binding, hasContent, now, handoffs, agents, runtimeSource)
		if !ok {
			return
		}
		// Every accepted request is a well-formed cross-agent handoff.
		if req.OperationID == "" || req.ExpectedEpoch <= 0 || req.MachineID == "" || req.Launcher == "" || !req.FollowsDefault {
			t.Fatalf("accepted request is malformed: %+v", req)
		}
		if proto.IsExternalLauncher(req.Launcher) {
			t.Fatalf("external target accepted: %+v", req)
		}
		if !hasContent {
			t.Fatal("request accepted without owner content")
		}
		if conv != nil && (conv.Deleted || conv.Switch != nil) {
			t.Fatalf("request accepted for deleted/in-flight conversation: %+v", conv)
		}
		if handoffs != nil && handoffs.Held(sid, req.Launcher, now) {
			t.Fatalf("request accepted while cooldown held: %+v", req)
		}
	})
}

// ---------- ConditionalSwitch contract consistency ----------

func rapidBaselineSwitch(t *rapid.T) (SwitchSnapshot, ConversationSwitchItem) {
	ref := assistantwire.SessionRef{MachineID: "m", SessionID: "s"}
	before := models.ConversationExecution{Machine: "m", Launcher: "claude", Model: "opus", Effort: "high", PermissionMode: "default"}
	source := SwitchSnapshot{logical: ref, physical: ref, segment: "seg-1", epoch: 1, execution: before, agent: "claude"}
	item := ConversationSwitchItem{Machine: "m", ConversationID: "s", OperationID: "op-1", ExpectedEpoch: 1, Before: before,
		Target: models.ConversationExecution{Machine: "m", Launcher: "codex", Model: "gpt", PermissionMode: "default"}}
	return source, item
}

// TestRapidConditionalSwitchCheckFence is a combinatorial property: Check
// passes exactly when none of the inspected identity/version/execution fences
// diverge and no pending receipt exists.
func TestRapidConditionalSwitchCheckFence(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		source, item := rapidBaselineSwitch(t)
		q := item.conditional(&ConversationSwitchBatch{}, source, models.ExecDecl{})
		ctx := t.Context()
		if err := q.Check(ctx, chatModels{}, source); err != nil {
			t.Fatalf("baseline must check clean: %v", err)
		}

		now := source
		diverged := false
		flags := rapid.IntRange(0, 8).Draw(t, "divergenceMask")
		if flags&1 != 0 {
			now.logical.SessionID = "other"
			diverged = true
		}
		if flags&2 != 0 {
			now.physical.MachineID = "worker"
			diverged = true
		}
		if flags&4 != 0 {
			now.segment = "seg-2"
			diverged = true
		}
		if flags&8 != 0 {
			now.epoch = 2
			diverged = true
		}
		if rapid.Bool().Draw(t, "pickRevision") {
			now.pick.Revision++
			diverged = true
		}
		if rapid.Bool().Draw(t, "pickedAt") {
			now.pickedAt = now.pickedAt.Add(time.Second)
			diverged = true
		}
		if rapid.Bool().Draw(t, "executionDrift") {
			now.execution.Model = "manual-model"
			diverged = true
		}
		if rapid.Bool().Draw(t, "pending") {
			now.pending = Receipt{id: "in-flight"}
		}

		err := q.Check(ctx, chatModels{}, now)
		if !diverged && now.pending.id == "" {
			if err != nil {
				t.Fatalf("identical fence must pass, got %v", err)
			}
			return
		}
		if err == nil {
			t.Fatalf("diverged fence was accepted: flags=%d now=%+v", flags, now)
		}
	})
}

// TestRapidConditionalSwitchLevelAndPick pins the level/pick contract over
// listed/reset/fresh combinations, including the same-launcher listed fixup.
func TestRapidConditionalSwitchLevelAndPick(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		source, item := rapidBaselineSwitch(t)
		item.ListedPick = rapid.Bool().Draw(t, "listed")
		item.ResetPick = rapid.Bool().Draw(t, "reset")
		item.FreshSegment = rapid.Bool().Draw(t, "fresh")
		sameLauncher := rapid.Bool().Draw(t, "sameLauncher")
		if sameLauncher {
			item.Target.Launcher = source.execution.Launcher
			item.Target.Machine = source.execution.Machine
		}
		batch := &ConversationSwitchBatch{AutoFresh: nil}
		q := item.conditional(batch, source, models.ExecDecl{})
		level := q.Level(models.ExecDecl{})
		switch {
		case item.FreshSegment:
			if level != models.SwitchHandoff {
				t.Fatalf("fresh segment must be a handoff, got %v", level)
			}
		case item.ListedPick && sameLauncher:
			if level != models.SwitchLive {
				t.Fatalf("listed same-launcher pick must classify live, got %v", level)
			}
		default:
			if level != models.SwitchHandoff && level != models.SwitchResume && level != models.SwitchLive {
				t.Fatalf("level out of contract: %v", level)
			}
		}
		pick := q.Pick()
		if item.ListedPick {
			if pick.Runtime != "" || pick.Channel != "" {
				t.Fatalf("listed pick must strip runtime/channel: %+v", pick)
			}
		}
	})
}
