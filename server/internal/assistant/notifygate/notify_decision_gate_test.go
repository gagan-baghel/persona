package notifygate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The gate's order: a track capped at P2 never rings; then an owner-subscribed scheduled or watch task (its own
// conversation, a conversation opened for it, a live round, an external watch's wake) rings as subscribed; then an
// uncapped P0 as urgent; everything else is held. A task that is internal or the device's is no owner subscription.
func TestClassifyRingsOnlyForOwnerSubscribedOrUrgentCalls(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	h := newFakeHost(t)
	h.setTasks(t, []schedule.Task{
		{ID: "rt_lunch", Title: "Lunch", Repeat: schedule.RepeatDaily, Enabled: true, RunMachineID: "box", RunSessionID: "lunch-chat"},
		{ID: "rt_internal", Title: "Internal", Repeat: schedule.RepeatDaily, Enabled: true, Internal: true, RunSessionID: "internal-chat"},
		{ID: "rt_device", Title: "Device", Repeat: schedule.RepeatDaily, Enabled: true, CreatedBy: "device", RunSessionID: "device-chat"},
		{ID: "rt_fresh", Title: "Fresh", Repeat: schedule.RepeatDaily, Enabled: true},
		{ID: "fu_once", Title: "Follow-up", Repeat: schedule.RepeatOnce, Enabled: true, MachineID: "box", SessionID: "user-chat"},
	}, nil)
	h.taskOrigins["fresh-chat"] = "rt_fresh"
	h.watching["watch-chat"] = true
	h.track("quiet", assistantwire.LevelP1, false, "quiet-track")
	h.track("silent", assistantwire.LevelP2, false, "silent-track")
	h.taskOrigins["silent-track"] = "rt_fresh"
	g := h.gate()

	h.sched.NoteRound("box", "user-chat", "fu_once", "", now)
	for _, c := range []struct {
		name, machine, session, level string
		class                         assistantwire.PushGateClass
		card, capped, held            string
	}{
		{"own task conversation", "box", "lunch-chat", "", assistantwire.PushGateSubscribed, testScheduledCard, "", ""},
		{"own task conversation, another machine", "other", "lunch-chat", "", assistantwire.PushGateSilent, "notify_user", "", assistantwire.PushHeldDecisionGate},
		{"internal task", "box", "internal-chat", "", assistantwire.PushGateSilent, "notify_user", "", assistantwire.PushHeldDecisionGate},
		{"device task", "box", "device-chat", "", assistantwire.PushGateSilent, "notify_user", "", assistantwire.PushHeldDecisionGate},
		{"conversation opened for a task", "box", "fresh-chat", "", assistantwire.PushGateSubscribed, testScheduledCard, "", ""},
		{"live round", "box", "user-chat", "", assistantwire.PushGateSubscribed, testScheduledCard, "", ""},
		{"external watch", "box", "watch-chat", "", assistantwire.PushGateSubscribed, testScheduledCard, "", ""},
		{"uncapped P0", "box", "side-chat", assistantwire.LevelP0, assistantwire.PushGateUrgent, "notify_user", assistantwire.LevelP0, ""},
		{"P0 under a P1 cap", "box", "quiet-track", assistantwire.LevelP0, assistantwire.PushGateSilent, "notify_user", assistantwire.LevelP1, assistantwire.PushHeldDecisionGate},
		{"a P2 cap before the task", "box", "silent-track", "", assistantwire.PushGateSilent, "notify_user", assistantwire.LevelP2, assistantwire.PushHeldDecisionGate},
		{"nothing", "box", "side-chat", "", assistantwire.PushGateSilent, "notify_user", "", assistantwire.PushHeldDecisionGate},
		{"no conversation", "box", "", "", assistantwire.PushGateSilent, "notify_user", "", assistantwire.PushHeldDecisionGate},
	} {
		d := g.Classify(ctx, c.machine, c.session, c.level, "", "notify_user", now)
		if d.GateClass != c.class || d.CardSource != c.card || d.CappedLevel != c.capped || d.HeldReason != c.held || d.ConsumeQuoteKey != "" {
			t.Errorf("%s: Classify = %+v, want class %q card %q level %q held %q", c.name, d, c.class, c.card, c.capped, c.held)
		}
	}

	// Once the round ends, the conversation is no longer the task's.
	h.sched.EndRound("box", "user-chat", "fu_once")
	if d := g.Classify(ctx, "box", "user-chat", "", "", "notify_user", now); d.GateClass != assistantwire.PushGateSilent {
		t.Errorf("after the round ended: Classify = %+v, want silent", d)
	}
}

// After a restart the live round is gone: a recorded run of a same-chat follow-up still makes its conversation the
// task's, from a little before it started (the run lead) until the run's watch timeout, unless the round ended after
// it.
func TestClassifyReadsARecentRunAfterARestart(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	h := newFakeHost(t)
	task := schedule.Task{ID: "fu_once", Title: "Follow-up", Repeat: schedule.RepeatOnce, Enabled: true, MachineID: "box", SessionID: "user-chat"}
	run := func(at time.Time) []schedule.ScheduleRun {
		return []schedule.ScheduleRun{{ID: "run-1", RefID: "fu_once", At: at, MachineID: "box", SessionID: "user-chat"}}
	}
	g := h.gate()
	for _, c := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"started a minute ago", now.Add(-time.Minute), true},
		{"starts within the lead", now.Add(testRunLead / 2), true},
		{"starts after the lead", now.Add(2 * testRunLead), false},
		{"started longer ago than the watch timeout", now.Add(-schedule.RunWatchTimeout - time.Minute), false},
	} {
		h.setTasks(t, []schedule.Task{task}, run(c.at))
		_, got := g.ownerSubscribedScheduledTask(ctx, "box", "user-chat", now)
		if got != c.want {
			t.Errorf("%s: owner-subscribed = %v, want %v", c.name, got, c.want)
		}
		if d := g.Classify(ctx, "box", "user-chat", "", "", "notify_user", now); (d.GateClass == assistantwire.PushGateSubscribed) != c.want {
			t.Errorf("%s: Classify = %+v", c.name, d)
		}
	}

	h.setTasks(t, []schedule.Task{task}, run(now.Add(-time.Minute)))
	h.sched.NoteRound("box", "user-chat", "fu_once", "", now.Add(-time.Minute))
	h.sched.EndRound("box", "user-chat", "fu_once")
	if _, got := g.ownerSubscribedScheduledTask(ctx, "box", "user-chat", now); got {
		t.Error("a run whose round ended still counts as under way")
	}
}

// A one-time owner_quote rings once, as owner-asked, when the owner's own recent words in the conversation hold it;
// a quote nobody wrote, one only a forwarded message holds, one too short, a used one, and one that cannot be read
// are held with their reasons.
func TestClassifyVerifiesAnOwnerQuoteOnce(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	h := newFakeHost(t)
	items := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Deploy to  staging and\ntell me when staging is ready", TS: now.Add(-3 * time.Minute)},
		{Seq: 2, Role: "user", Kind: proto.KindText, From: "a colleague", Text: "ping me when the report is out", TS: now.Add(-2 * time.Minute)},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "and remind me about the old release", TS: now.Add(-8 * 24 * time.Hour)},
	}
	unreadable := false
	h.HandleCalls(func(_ context.Context, target, method string, params any) (any, error) {
		if unreadable {
			return nil, errors.New("machine offline")
		}
		if target != "box" || method != assistantwire.DeviceSessionItems {
			t.Errorf("call %s %s, want box %s", target, method, assistantwire.DeviceSessionItems)
		}
		return map[string]any{"items": items}, nil
	})
	g := h.gate()

	d := g.Classify(ctx, "box", "dot-chat", "", "tell me when staging is ready", "notify_user", now)
	if d.GateClass != assistantwire.PushGateSubscribed || d.CardSource != testOwnerAskedCard || d.ConsumeQuoteKey == "" || d.HeldReason != "" {
		t.Fatalf("verified quote: Classify = %+v, want subscribed, owner-asked, a quote to use up", d)
	}
	if again := g.Classify(ctx, "box", "dot-chat", "", "tell me when staging is ready", "notify_user", now); again.ConsumeQuoteKey != d.ConsumeQuoteKey {
		t.Errorf("the same request gave quote %q, then %q", d.ConsumeQuoteKey, again.ConsumeQuoteKey)
	}
	h.consume(d.ConsumeQuoteKey)
	if d := g.Classify(ctx, "box", "dot-chat", "", "tell me when staging is ready", "notify_user", now); d.GateClass != assistantwire.PushGateSilent || d.HeldReason != assistantwire.PushHeldDecisionGateQuoteUsed {
		t.Errorf("used quote: Classify = %+v, want held as used", d)
	}

	for _, c := range []struct{ name, machine, session, quote string }{
		{"nobody wrote it", "box", "dot-chat", "always alert me on every commit"},
		{"only a forwarded message holds it", "box", "dot-chat", "ping me when the report is out"},
		{"too old", "box", "dot-chat", "remind me about the old release"},
		{"too short", "box", "dot-chat", "tel"},
		{"no machine", "", "dot-chat", "tell me when staging is ready"},
	} {
		d := g.Classify(ctx, c.machine, c.session, "", c.quote, "notify_user", now)
		if d.GateClass != assistantwire.PushGateSilent || d.HeldReason != assistantwire.PushHeldDecisionGateQuoteUnverified || d.ConsumeQuoteKey != "" {
			t.Errorf("%s: Classify = %+v, want held as unverified", c.name, d)
		}
	}

	unreadable = true
	if d := g.Classify(ctx, "box", "dot-chat", "", "deploy to staging", "notify_user", now); d.HeldReason != assistantwire.PushHeldDecisionGateQuoteUnverified {
		t.Errorf("unreadable conversation: Classify = %+v, want held as unverified", d)
	}
	if logs := strings.Join(h.Logs(), "\n"); !strings.Contains(logs, "verify notify owner_quote") {
		t.Errorf("the failed read is not logged: %q", logs)
	}
	// An uncapped P0 still rings when its quote fails.
	if d := g.Classify(ctx, "box", "dot-chat", assistantwire.LevelP0, "deploy to staging", "notify_user", now); d.GateClass != assistantwire.PushGateUrgent {
		t.Errorf("P0 with an unverified quote: Classify = %+v, want urgent", d)
	}
}

// With push grading off and no attention mode, the gate's class alone decides a phone_notify; an older hub that sends
// only QuietPush gets the built-in grading, and a newer one's effective rules decide.
func TestEvaluatePhoneNotifyFollowsTheGateAndTheGrading(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	h := newFakeHost(t)
	h.setTasks(t, []schedule.Task{{ID: "rt_lunch", Title: "Lunch", Repeat: schedule.RepeatDaily, Enabled: true, RunSessionID: "lunch-chat"}}, nil)
	g := h.gate()

	allow, held, d := g.EvaluatePhoneNotify(ctx, "box", "side-chat", "", "", "", now)
	if allow || held != assistantwire.PushHeldDecisionGate || d.CardSource != "phone_notify" {
		t.Errorf("grading off, nothing: allow=%v held=%q decision=%+v, want held by the gate", allow, held, d)
	}
	if allow, held, d := g.EvaluatePhoneNotify(ctx, "box", "lunch-chat", "", "", "", now); !allow || held != "" || d.CardSource != testScheduledCard {
		t.Errorf("grading off, own task: allow=%v held=%q decision=%+v, want it to ring", allow, held, d)
	}

	h.SetHello(assistantwire.Hello{QuietPush: true})
	if allow, held, _ := g.EvaluatePhoneNotify(ctx, "box", "side-chat", "", "", "a quote nobody wrote", now); allow || held != assistantwire.PushHeldDecisionGateQuoteUnverified {
		t.Errorf("older hub, unverified quote: allow=%v held=%q, want held as unverified", allow, held)
	}
	if allow, _, d := g.EvaluatePhoneNotify(ctx, "box", "lunch-chat", "", "", "", now); !allow || d.CappedLevel != assistantwire.LevelP0 {
		t.Errorf("older hub, own task: allow=%v decision=%+v, want it to ring at P0", allow, d)
	}

	ringP1 := assistantwire.DefaultPushGradingEffective()
	ringP1.Actions.P1 = assistantwire.PushGradingActionPush
	h.SetHello(assistantwire.Hello{QuietPush: true, PushGrading: &assistantwire.PushGradingSnapshot{Effective: ringP1, Base: ringP1}})
	if allow, held, d := g.EvaluatePhoneNotify(ctx, "box", "side-chat", "", "", "", now); !allow || held != "" || d.CappedLevel != assistantwire.LevelP1 {
		t.Errorf("hub rules ringing P1: allow=%v held=%q decision=%+v, want it to ring at P1", allow, held, d)
	}
}

// The Inbox's AI twin and the dedicated background supervisor are internal callers; the main conversation is not,
// even when the settings name it as the supervisor too.
func TestIsInternalScheduleCaller(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	h.inbox["twin-chat"] = true
	h.main, h.supervisor = "main-chat", "bg-sup"
	g := h.gate()
	for session, want := range map[string]bool{"twin-chat": true, "bg-sup": true, "main-chat": false, "user-chat": false, "": false} {
		if got := g.IsInternalScheduleCaller(ctx, "box", session); got != want {
			t.Errorf("IsInternalScheduleCaller(%q) = %v, want %v", session, got, want)
		}
	}
	h.supervisor = "main-chat"
	if g.IsInternalScheduleCaller(ctx, "box", "main-chat") {
		t.Error("the main conversation named as the supervisor is internal")
	}
	h.originsUnread = true
	if g.IsInternalScheduleCaller(ctx, "box", "twin-chat") {
		t.Error("an Inbox origin that could not be read is internal")
	}
}

// A held phone_notify answers in the owner's language, says why for each held reason, and never leaks a message key.
func TestHeldTextIsLocalized(t *testing.T) {
	reasons := []string{
		assistantwire.PushHeldDecisionGate,
		assistantwire.PushHeldDecisionGateQuoteUnverified,
		assistantwire.PushHeldDecisionGateQuoteUsed,
		"ln_p1_held",
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		seen := map[string]string{}
		for _, reason := range reasons {
			text := HeldText(lang, reason)
			if text == "" || strings.Contains(text, "assistant-notify.") {
				t.Errorf("%s %s: missing translation: %q", lang, reason, text)
			}
			if other, dup := seen[text]; dup {
				t.Errorf("%s: %s and %s answer the same %q", lang, other, reason, text)
			}
			seen[text] = reason
		}
	}
}

func TestAugmentPhoneNotifyToolsAddsGateArgs(t *testing.T) {
	in := []proto.Tool{
		{
			Name:        "phone_notify",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}},"required":["title","body"]}`),
		},
		{Name: "phone_device_info", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)},
	}
	got := AugmentPhoneNotifyTools(in)
	var schema map[string]any
	if err := json.Unmarshal(got[0].InputSchema, &schema); err != nil {
		t.Fatalf("unmarshal augmented phone_notify schema: %v", err)
	}
	props, _ := schema["properties"].(map[string]any)
	if props["push_level"] == nil || props["owner_quote"] == nil || props["title"] == nil || props["body"] == nil {
		t.Fatalf("augmented phone_notify properties = %+v, want push_level, owner_quote, title, body", props)
	}
	// Original slice must not be mutated.
	var origSchema map[string]any
	_ = json.Unmarshal(in[0].InputSchema, &origSchema)
	if origProps, _ := origSchema["properties"].(map[string]any); origProps["owner_quote"] != nil {
		t.Fatalf("original phone_notify schema was mutated: %+v", origProps)
	}

	// Both phone_notify and notify_user schemas must align with default-on push grading:
	// omitting push_level selects the server default, while explicit P1 is held under grading.
	checkPushLevelDesc := func(name string, raw json.RawMessage) {
		t.Helper()
		var sc map[string]any
		if err := json.Unmarshal(raw, &sc); err != nil {
			t.Fatalf("%s schema unmarshal: %v", name, err)
		}
		p, _ := sc["properties"].(map[string]any)
		pl, _ := p["push_level"].(map[string]any)
		desc, _ := pl["description"].(string)
		if !strings.Contains(desc, "Omit for default") || !strings.Contains(desc, "P1: hold") {
			t.Fatalf("%s push_level description = %q, want omit-for-default and P1-hold guidance", name, desc)
		}
		if strings.Contains(desc, "P1 (default)") || strings.Contains(desc, "P1 otherwise") {
			t.Fatalf("%s push_level description still tells callers to pass P1 as default: %q", name, desc)
		}
	}
	checkPushLevelDesc("phone_notify", got[0].InputSchema)
	checkPushLevelDesc("notify_user", prompts.Tool("notify_user", "").InputSchema)
}
