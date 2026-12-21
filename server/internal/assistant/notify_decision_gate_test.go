//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/server/internal/assistant/northstar"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type phoneNotifyGateStore struct {
	*trackKindMemStore
	wmu    sync.Mutex
	rows   map[[2]string]db.SessionWork
	events []db.WorkEvent
}

func newPhoneNotifyGateStore() *phoneNotifyGateStore {
	return &phoneNotifyGateStore{trackKindMemStore: &trackKindMemStore{trackRegistryStore: &trackRegistryStore{memStore: &memStore{}}}, rows: map[[2]string]db.SessionWork{}}
}
func (s *phoneNotifyGateStore) PutSessionWork(_ context.Context, w db.SessionWork) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.rows[[2]string{w.MachineID, w.SessionID}] = w
	return nil
}
func (s *phoneNotifyGateStore) SessionWorks(_ context.Context, _ time.Time) ([]db.SessionWork, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	out := make([]db.SessionWork, 0, len(s.rows))
	for _, w := range s.rows {
		out = append(out, w)
	}
	return out, nil
}
func (s *phoneNotifyGateStore) PruneSessionWork(context.Context, time.Time) error { return nil }
func (s *phoneNotifyGateStore) AddWorkEvent(_ context.Context, e db.WorkEvent) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.events = append(s.events, e)
	return nil
}
func (s *phoneNotifyGateStore) WorkEvents(_ context.Context, since time.Time) ([]db.WorkEvent, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var out []db.WorkEvent
	for _, e := range s.events {
		if !e.At.Before(since) {
			out = append(out, e)
		}
	}
	return out, nil
}
func (s *phoneNotifyGateStore) WorkEventsBetween(_ context.Context, since, until time.Time, kinds []string) ([]db.WorkEvent, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var out []db.WorkEvent
	for _, e := range s.events {
		if e.At.Before(since) || e.At.After(until) {
			continue
		}
		if len(kinds) > 0 && !slices.Contains(kinds, e.Kind) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}
func (s *phoneNotifyGateStore) NorthStarCards(context.Context, time.Time, time.Time) ([]db.NorthStarCard, error) {
	return nil, nil
}

// phone_notify follows the same decision-rights gate and track push_cap rule as notify_user with grading off:
func TestPhoneNotifyDecisionGateAndPushCap(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	f.hello.Locale = "en"
	f.sessions["server"] = []proto.Session{
		{MachineID: "server", SessionID: "main-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Persona"}, {MachineID: "server", SessionID: "dot-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Release monitor"},
		{MachineID: "server", SessionID: "agent-1", Cwd: "/home/me/work/repo", Assistant: false, Title: "Build runner"}, {MachineID: "server", SessionID: "lunch-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Lunch ideas"},
		{MachineID: "server", SessionID: "patrol-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Todo patrol"},
		{MachineID: "server", SessionID: "capped-chat", Cwd: "/home/me/.persona/tracks/qa-k", Assistant: true, Space: "qa-k", Title: "Quiet track chat"}}
	f.sentItems = map[string][]proto.Item{"dot-chat": {{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Deploy to staging and tell me when staging is ready", TS: now.Add(-3 * time.Minute)}}}
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
		return proto.TextResult(`{"scheduled":true,"delay_seconds":0}`, false), nil
	})
	st := newPhoneNotifyGateStore()
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-chat"
		v.Leaders = []string{"dot-chat"}
	})
	kindBody, _ := json.Marshal(assistantwire.TrackKindCreate{Slug: "qa-kind", Title: "QA kind", Config: qaKindConfig()}) // Seed a track with push_cap = P1 via the standard track API.
	if w := serve(s, http.MethodPost, "/api/v1/assistant/track-kinds", string(kindBody)); w.Code != http.StatusCreated {
		t.Fatalf("create qa-kind: %d %s", w.Code, w.Body.String())
	}
	if w := serve(s, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-k","kind":"qa-kind","title":"QA track"}`); w.Code != http.StatusCreated {
		t.Fatalf("create qa-k: %d %s", w.Code, w.Body.String())
	}
	sc, err := s.schedule().LockedSchedule(ctx) // Seed one owner-created daily lunch routine and one supervised to-do patrol.
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks = []schedule.Task{{
		ID: "rt_lunch", Title: "Daily lunch suggestion", Prompt: "Suggest lunch", Repeat: schedule.RepeatDaily, Time: "11:30", Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "lunch-chat"}, {
		ID: "rt_patrol", Title: "Supervised todo patrol", Prompt: "Check worker progress", Repeat: schedule.RepeatInterval, EveryMinutes: 15,
		Enabled: true, Push: schedule.PushAsked, TodoID: "todo_sup_1", CreatedBy: "assistant", RunMachineID: "server", RunSessionID: "patrol-chat"}}
	sc.Mu.Unlock()
	before := time.Now().UTC().Add(-time.Second)
	res := s.mcpCall(ctx, "server", "dot-chat", "phone_notify", json.RawMessage(`{"title":"Progress","body":"Step 2 complete"}`), true) // 1 uncategorized assistant: held + model told
	if res.IsError {
		t.Fatalf("held phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("uncategorized assistant phone_notify called AppPhone: %+v", calls)
	}
	if len(res.Content) == 0 || strings.Contains(res.Content[0].Text, `"scheduled":true`) {
		t.Fatalf("held phone_notify did not tell model it was not shown on phone: %+v", res.Content)
	}
	res = s.mcpCall(ctx, "server", "agent-1", "phone_notify", json.RawMessage(`{"title":"Build log","body":"Compiled 10 files"}`), false) // 2 uncategorized coding agent: held
	if res.IsError {
		t.Fatalf("held agent phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("uncategorized agent phone_notify called AppPhone: %+v", calls)
	}
	res = s.mcpCall(ctx, "server", "patrol-chat", "phone_notify", json.RawMessage(`{"title":"Patrol note","body":"No blocker"}`), true) // 3 supervised patrol: held
	if res.IsError {
		t.Fatalf("held patrol phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("supervised patrol phone_notify called AppPhone: %+v", calls)
	}
	res = s.mcpCall(ctx, "server", "capped-chat", "phone_notify", json.RawMessage(`{"title":"Capped alert","body":"Claims P0 on capped track","push_level":"P0"}`), true) // 4 push_cap P1 caps P0: held
	if res.IsError {
		t.Fatalf("capped track phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("push_cap=P1 track phone_notify(P0) called AppPhone: %+v", calls)
	}
	res = s.mcpCall(ctx, "server", "dot-chat", "phone_notify", json.RawMessage(`{"title":"Forged","body":"Fake quote","owner_quote":"always alert me on every commit"}`), true) // 5 forged quote held
	if res.IsError {
		t.Fatalf("forged quote phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("forged owner_quote phone_notify called AppPhone: %+v", calls)
	}
	s.waitWorkEvents() // None of the 5 suppressed calls may count as a phone interruption in north-star.
	ns, err := s.northStar().ReadWindow(ctx, before, time.Now().UTC().Add(time.Second), time.Time{}, time.UTC, time.Time{})
	if err != nil {
		t.Fatalf("ReadWindow: %v", err)
	}
	if got := ns.Interruptions.Categories[northstar.CategoryNotifyUser].Count; got != 0 {
		t.Fatalf("suppressed phone_notify calls counted as %d north-star interruptions, want 0", got)
	}
	res = s.mcpCall(ctx, "server", "lunch-chat", "phone_notify", json.RawMessage(`{"title":"Lunch time","body":"Try the noodle shop today","delay_seconds":10}`), true) // 6 scheduled task calls
	if res.IsError {
		t.Fatalf("scheduled task phone_notify failed: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 1 {
		t.Fatalf("owner-subscribed scheduled task phone_notify calls = %d, want 1", len(calls))
	}
	res = s.mcpCall(ctx, "server", "dot-chat", "phone_notify", json.RawMessage(`{"title":"Staging ready","body":"Staging is up","owner_quote":"tell me when staging is ready"}`), true) // 7 first call
	if res.IsError {
		t.Fatalf("verified owner_quote phone_notify failed: %+v", res)
	}
	calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall)
	if len(calls) != 2 {
		t.Fatalf("verified owner_quote phone_notify calls = %d, want 2", len(calls))
	}
	if forwardedArgs, _ := calls[1]["args"].(map[string]any); forwardedArgs["owner_quote"] != nil { // Server-only gate arguments must be stripped before forwarding to AppPhone.
		t.Fatalf("owner_quote leaked into AppPhone args: %+v", forwardedArgs)
	}
	res = s.mcpCall(ctx, "server", "dot-chat", "phone_notify", json.RawMessage(`{"title":"Staging again","body":"Reused quote","owner_quote":"tell me when staging is ready"}`), true)
	if res.IsError {
		t.Fatalf("reused owner_quote phone_notify returned error: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 2 {
		t.Fatalf("reused owner_quote phone_notify called AppPhone a second time: got %d calls, want 2", len(calls))
	}
	res = s.mcpCall(ctx, "server", "agent-1", "phone_notify", json.RawMessage(`{"title":"Urgent failure","body":"Disk full","push_level":"P0"}`), false) // 8 uncapped P0: calls AppPhone
	if res.IsError {
		t.Fatalf("P0 phone_notify failed: %+v", res)
	}
	calls = f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall)
	if len(calls) != 3 {
		t.Fatalf("P0 phone_notify calls = %d, want 3", len(calls))
	}
	if forwardedArgs, _ := calls[2]["args"].(map[string]any); forwardedArgs["push_level"] != nil {
		t.Fatalf("push_level leaked into AppPhone args: %+v", forwardedArgs)
	}
	s.waitWorkEvents() // Exactly the 3 allowed phone_notify calls count as north-star interruptions.
	ns, err = s.northStar().ReadWindow(ctx, before, time.Now().UTC().Add(time.Second), time.Time{}, time.UTC, time.Time{})
	if err != nil {
		t.Fatalf("ReadWindow after allowed calls: %v", err)
	}
	if got := ns.Interruptions.Categories[northstar.CategoryNotifyUser].Count; got != 3 {
		t.Fatalf("north-star notify_user count = %d, want 3 (only delivered phone_notify calls)", got)
	}
	items := getTestNotifications(t, s) // All 9 calls (6 suppressed + 3 delivered) are in assistant.notifications with accurate held + held_reason.
	if len(items) != 9 {
		t.Fatalf("notification log len = %d, want 9: %+v", len(items), items)
	}
	byTitle := map[string]assistantwire.NotificationRecord{}
	var cappedRec *assistantwire.NotificationRecord
	for i := range items {
		it := items[i]
		byTitle[it.Title] = it
		if string(it.SessionID) == "capped-chat" {
			cappedRec = &items[i]
		}
	}
	for _, suppressed := range []string{"Progress", "Build log", "Patrol note", "Forged", "Staging again"} {
		rec, ok := byTitle[suppressed]
		if !ok {
			t.Fatalf("missing suppressed phone_notify %q in notification log: %+v", suppressed, items)
		}
		if !rec.Held || rec.HeldReason == "" || rec.Source != "phone_notify" {
			t.Fatalf("suppressed phone_notify %q = %+v, want Source=phone_notify Held=true HeldReason!=empty", suppressed, rec)
		}
	}
	// The capped-chat track also redacts outgoing notice text, even when held by the decision gate.
	if cappedRec == nil || !cappedRec.Held || cappedRec.HeldReason != assistantwire.PushHeldDecisionGate || cappedRec.Source != "phone_notify" || cappedRec.Space != "qa-k" || cappedRec.Title == "Capped alert" {
		t.Fatalf("capped-chat suppressed phone_notify = %+v, want redacted held record in space qa-k", cappedRec)
	}
	for _, delivered := range []string{"Lunch time", "Staging ready", "Urgent failure"} {
		rec, ok := byTitle[delivered]
		if !ok {
			t.Fatalf("missing delivered phone_notify %q in notification log", delivered)
		}
		if rec.Held || rec.HeldReason != "" || rec.Source != "phone_notify" {
			t.Fatalf("delivered phone_notify %q = %+v, want Source=phone_notify Held=false HeldReason=empty", delivered, rec)
		}
	}
}

// Verify cardGateClass across all three ringing classes (1-6 decision + ask_user + needs_user + escalated,
// category 7 owner-subscribed alerts/reminders, P0) vs category-0 non-actionable pushes.
func TestCardGateClassCoversAllCategories(t *testing.T) {
	for _, src := range []string{
		cardSecretForm, cardAgentSecretForm, cardOutboundWrite, cardLeaderNeedsUser,
		cardDecision, cardDecisionDirection, cardDecisionOwnerKnows, cardDecisionOutward, cardDecisionIrreversible,
		cardAskEscalated, cardAskEscalatedDirection, cardAskEscalatedOwnerKnows, cardAskEscalatedOutward, cardAskEscalatedIrreversible,
		cardPlanMoney, cardPlanOutward, cardPlanIrreversible,
		cardHealthTellFailed, cardSettingsDirection, cardSettingsOwnerKnows, cardSettingsOutward,
		cardSettingsMoney, cardSettingsIrreversible, cardSettingsInPerson,
		cardOwnerDirection, cardOwnerKnows, cardOwnerMoney, cardOwnerIrreversible, cardOwnerInPerson, cardOwnerTurnQuestion,
		cardAskUser,
	} {
		if got := cardGateClass(src, Notification{Kind: NotifyPush}); got != assistantwire.PushGateDecision {
			t.Errorf("cardGateClass(%q) = %q, want %q", src, got, assistantwire.PushGateDecision)
		}
	}
	for _, src := range []string{
		cardTodoRemind, cardHealthWater, cardPageAlert, cardMinutesReady, cardWeeklyReview,
		cardDayRecap, cardBriefFallback, cardAgentDone, cardAgentCardsToOwner,
		cardNotifyScheduled, cardNotifyOwnerAsked, cardExternalReceipt, cardKBOutage, cardLarkUndelivered,
	} {
		if got := cardGateClass(src, Notification{Kind: NotifyPush}); got != assistantwire.PushGateSubscribed {
			t.Errorf("cardGateClass(%q) = %q, want %q", src, got, assistantwire.PushGateSubscribed)
		}
	}
	if got := cardGateClass(cardNotifyUser, Notification{Kind: NotifyPush, Level: assistantwire.LevelP0}); got != assistantwire.PushGateUrgent {
		t.Errorf("cardGateClass(notify_user, P0) = %q, want %q", got, assistantwire.PushGateUrgent)
	}
	for _, src := range []string{
		cardNotifyUser, cardMemoryMerge, cardCaptureSorted, cardKBHistory,
		cardTaskFailed, cardRelayRefusal, cardScheduleFailed, cardScheduleSkipped,
		cardScheduleStreak, cardScheduleLimitRetry, cardUntagged,
	} {
		if got := cardGateClass(src, Notification{Kind: NotifyPush, Level: assistantwire.LevelP1}); got != assistantwire.PushGateSilent {
			t.Errorf("cardGateClass(%q, P1) = %q, want %q", src, got, assistantwire.PushGateSilent)
		}
	}
}

// Same-chat one-off follow-ups ring during their live scheduled round and stop ringing once endRound ends it;
// tasks created from internal non-owner conversations (Inbox AI twin or BackgroundSupervisor) never qualify.
func TestOwnerSubscribedScheduledTaskLiveRoundAndInternalExclusion(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	st := newPhoneNotifyGateStore()
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-chat"
		v.BackgroundSupervisor = "bg-sup"
	})
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks = []schedule.Task{{
		ID: "fu_once", Title: "Remind me when PR merges", Prompt: "Check PR", Repeat: schedule.RepeatOnce, At: now.Add(-time.Minute), Enabled: true, MachineID: "server", SessionID: "user-chat", CreatedBy: "assistant"}, {
		ID: "rt_internal", Title: "Internal background check", Prompt: "Internal", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true, CreatedBy: "assistant", Internal: true, RunMachineID: "server", RunSessionID: "internal-chat"}}
	sc.Mu.Unlock()
	if _, ok := s.notifyGate().OwnerSubscribedTask(ctx, "server", "user-chat", now); ok { // Before a live round starts, user-chat is not executing fu_once.
		t.Fatal("user-chat should not match fu_once before round starts")
	}
	s.schedule().NoteRound("server", "user-chat", "fu_once", "", now) // While fu_once's round is active, notify_user classifies as PushGateSubscribed (cardNotifyScheduled).
	d := s.notifyGate().Classify(ctx, "server", "user-chat", "", "", cardNotifyUser, now)
	if d.GateClass != assistantwire.PushGateSubscribed || d.CardSource != cardNotifyScheduled {
		t.Fatalf("during live round: decision = %+v, want subscribed/notify_scheduled", d)
	}
	s.schedule().EndRound("server", "user-chat", "fu_once") // Once the round finishes, subsequent turns in user-chat do NOT inherit scheduled-task status.
	d = s.notifyGate().Classify(ctx, "server", "user-chat", "", "", cardNotifyUser, now)
	if d.GateClass != assistantwire.PushGateSilent {
		t.Fatalf("after endRound: decision = %+v, want silent", d)
	}
	d = s.notifyGate().Classify(ctx, "server", "internal-chat", "", "", cardNotifyUser, now) // Internal task never qualifies as owner-subscribed.
	if d.GateClass != assistantwire.PushGateSilent {
		t.Fatalf("internal task: decision = %+v, want silent", d)
	}
	if !s.notifyGate().IsInternalScheduleCaller(ctx, "server", "bg-sup") {
		t.Fatal("background supervisor must be classified as internal schedule caller")
	}
	if s.notifyGate().IsInternalScheduleCaller(ctx, "server", "main-chat") {
		t.Fatal("main chat must not be classified as internal schedule caller")
	}
}
func TestPhoneNotifyQuietModeForwardsServerHush(t *testing.T) {
	ctx := context.Background()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	f.hello.Locale = "en"
	f.hello.QuietPush = true
	f.sessions["server"] = []proto.Session{{MachineID: "server", SessionID: "main-chat", Assistant: true, Title: "Persona"}}
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
		return proto.TextResult(`{"scheduled":true,"delay_seconds":0}`, false), nil
	})
	s := newServiceOn(t, f, newPhoneNotifyGateStore())
	setSettings(t, s, func(v *Settings) { v.MachineID = "server"; v.Main = "main-chat" })
	now := time.Now().UTC()
	s.attentionMode().UseModeClock(func() time.Time { return now })
	for i, tc := range []struct {
		mode, title, modelHush string
		wantHush               bool
	}{{mode: assistantwire.AttentionQuiet, title: "Urgent", modelHush: "false", wantHush: true}, {mode: assistantwire.AttentionNormal, title: "Audible", modelHush: "true"}} {
		until := time.Time{}
		if tc.mode != assistantwire.AttentionNormal {
			until = now.Add(time.Hour)
		}
		if err := s.attentionMode().PutMode(ctx, assistantwire.Attention{Mode: tc.mode, Until: until, SetBy: assistantwire.AttentionByUser, SetAt: now}); err != nil {
			t.Fatal(err)
		}
		raw := json.RawMessage(`{"title":"` + tc.title + `","body":"Delivery","push_level":"P0","hush":` + tc.modelHush + `}`)
		if res := s.mcpCall(ctx, "server", "main-chat", "phone_notify", raw, true); res.IsError {
			t.Fatalf("%s phone_notify failed: %+v", tc.mode, res)
		}
		calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall)
		if len(calls) != i+1 {
			t.Fatalf("%s phone calls = %d, want %d", tc.mode, len(calls), i+1)
		}
		args, _ := calls[i]["args"].(map[string]any)
		if got, present := args["hush"]; present != tc.wantHush || (present && got != true) {
			t.Fatalf("%s forwarded args = %+v, want server-owned hush=%v", tc.mode, args, tc.wantHush)
		}
	}
}

// With grading ON (QuietPush), main-chat phone_notify is no looser than off: unrequested calls and forged quote held (quote_unverified); scheduled, verified quote, and uncapped P0 call AppPhone.
func TestPhoneNotifyMainChatGateWhenPushGradingOn(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	f := claudeMDHub(Device{ID: "server", Name: "server", Kind: "local", Home: "/home/me", Online: true, Reachable: true})
	f.hello.Locale = "en"
	f.hello.QuietPush = true
	f.sessions["server"] = []proto.Session{
		{MachineID: "server", SessionID: "main-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Persona"}, {MachineID: "server", SessionID: "side-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Side"},
		{MachineID: "server", SessionID: "lunch-chat", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Lunch ideas"}}
	f.sentItems = map[string][]proto.Item{"main-chat": {{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Notify me when the backup completes", TS: now.Add(-2 * time.Minute)}}}
	f.answerApp(assistantwire.AppPhone, assistantwire.PhoneCall, func(json.RawMessage) (any, error) {
		return proto.TextResult(`{"scheduled":true,"delay_seconds":0}`, false), nil
	})
	st := newPhoneNotifyGateStore()
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-chat"
	})
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks = []schedule.Task{{
		ID: "rt_lunch_on", Title: "Daily lunch suggestion", Prompt: "Suggest lunch", Repeat: schedule.RepeatDaily, Time: "11:30", Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "lunch-chat"}}
	sc.Mu.Unlock()
	res := s.mcpCall(ctx, "server", "main-chat", "phone_notify", json.RawMessage(`{"title":"Main progress","body":"Halfway done"}`), true) // 1 unrequested main chat: held ln_p1_held
	if res.IsError {
		t.Fatalf("main phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("unrequested main phone_notify with grading on called AppPhone: %+v", calls)
	}
	res = s.mcpCall(ctx, "server", "main-chat", "phone_notify", json.RawMessage(`{"title":"Forged","body":"Nope","owner_quote":"ring me for every update"}`), true) // 2 main forged quote held
	if res.IsError {
		t.Fatalf("forged quote phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 0 {
		t.Fatalf("forged owner_quote phone_notify called AppPhone: %+v", calls)
	}
	res = s.mcpCall(ctx, "server", "lunch-chat", "phone_notify", json.RawMessage(`{"title":"Lunch time","body":"Time to eat"}`), true) // 3 scheduled: no level calls, explicit P1 held
	if res.IsError {
		t.Fatalf("scheduled task phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 1 {
		t.Fatalf("scheduled task phone_notify with grading on calls = %d, want 1", len(calls))
	}
	res = s.mcpCall(ctx, "server", "lunch-chat", "phone_notify", json.RawMessage(`{"title":"Lunch quiet","body":"Explicit P1","push_level":"P1"}`), true)
	if res.IsError {
		t.Fatalf("explicit P1 scheduled task phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 1 {
		t.Fatalf("explicit P1 scheduled task phone_notify calls = %d, want 1 (must be held)", len(calls))
	}
	res = s.mcpCall(ctx, "server", "main-chat", "phone_notify", json.RawMessage(`{"title":"Backup done","body":"Snapshot saved","owner_quote":"Notify me when the backup completes"}`), true) // 4 once
	if res.IsError {
		t.Fatalf("verified owner_quote phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 2 {
		t.Fatalf("verified owner_quote phone_notify calls = %d, want 2", len(calls))
	}
	res = s.mcpCall(ctx, "server", "main-chat", "phone_notify", json.RawMessage(`{"title":"Backup note 2","body":"Reused quote","owner_quote":"Notify me when the backup completes"}`), true)
	if res.IsError {
		t.Fatalf("reused owner_quote phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 2 {
		t.Fatalf("reused owner_quote phone_notify called AppPhone twice: %d", len(calls))
	}
	res = s.mcpCall(ctx, "server", "main-chat", "phone_notify", json.RawMessage(`{"title":"Disk full","body":"99% used","push_level":"P0"}`), true) // 5. Explicit P0 -> calls AppPhone!
	if res.IsError {
		t.Fatalf("P0 phone_notify errored: %+v", res)
	}
	if calls := f.appParams(assistantwire.AppPhone, assistantwire.PhoneCall); len(calls) != 3 {
		t.Fatalf("P0 phone_notify calls = %d, want 3", len(calls))
	}
	items := getTestNotifications(t, s)
	byTitle := map[string]assistantwire.NotificationRecord{}
	for _, it := range items {
		byTitle[it.Title] = it
	}
	if rec := byTitle["Main progress"]; !rec.Held || rec.HeldReason != "ln_p1_held" {
		t.Fatalf("Main progress = %+v, want Held=true HeldReason=ln_p1_held", rec)
	}
	if rec := byTitle["Lunch quiet"]; !rec.Held || rec.HeldReason != "ln_p1_held" {
		t.Fatalf("Lunch quiet = %+v, want Held=true HeldReason=ln_p1_held", rec)
	}
	if rec := byTitle["Forged"]; !rec.Held || rec.HeldReason != assistantwire.PushHeldDecisionGateQuoteUnverified {
		t.Fatalf("Forged = %+v, want Held=true HeldReason=%q", rec, assistantwire.PushHeldDecisionGateQuoteUnverified)
	}
	if rec := byTitle["Backup note 2"]; !rec.Held || rec.HeldReason != assistantwire.PushHeldDecisionGateQuoteUsed {
		t.Fatalf("Backup note 2 = %+v, want Held=true HeldReason=%q", rec, assistantwire.PushHeldDecisionGateQuoteUsed)
	}
	for _, delivered := range []string{"Lunch time", "Backup done", "Disk full"} {
		if rec := byTitle[delivered]; rec.Held {
			t.Fatalf("%q unexpectedly marked Held=true (%q)", delivered, rec.HeldReason)
		}
	}
}

// Suppressed non-Asked category-0 pushes (e.g. housekeeping memory_merge via memorymerge_wire.go) also land in assistant.notifications with held=true and their decision-gate held_reason.
func TestSuppressedCategoryZeroPushRecordedInNotificationsLog(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	zero := 0
	f.notifyResult = NotifyResult{OK: true, Held: true, Reason: assistantwire.PushHeldDecisionGate, Devices: &zero}
	s := newTestService(t, f)
	memoryMergeHost{s, s}.TellMerged(ctx, Notification{Subtitle: "Persona", DeviceID: "mac", SessionID: "main-conv", Title: "Memory merged", Body: "Merged 2 entries.", Level: assistantwire.LevelP1})
	items := getTestNotifications(t, s)
	if len(items) != 1 || !items[0].Held || items[0].HeldReason != assistantwire.PushHeldDecisionGate || items[0].Source != cardMemoryMerge {
		t.Fatalf("suppressed housekeeping notification = %+v, want Held=true HeldReason=%q Source=%q", items, assistantwire.PushHeldDecisionGate, cardMemoryMerge)
	}
}

// Decision-gate held answers are localized in en, zh-Hans, and ja and never claim the user was alerted.
func TestDecisionGateHeldAnswerLocalized(t *testing.T) {
	zero := 0
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		for _, reason := range []string{assistantwire.PushHeldDecisionGate, assistantwire.PushHeldDecisionGateQuoteUnverified, assistantwire.PushHeldDecisionGateQuoteUsed} {
			f := newFakeHub().withMachine()
			f.ownModels = true
			f.hello.Locale = lang
			f.notifyResult = NotifyResult{OK: true, Held: true, Reason: reason, Devices: &zero}
			s := newTestService(t, f)
			out, err := runTool(s, "side-conv", "notify_user", map[string]any{"title": "Progress", "body": "Halfway done"})
			if err != nil {
				t.Fatalf("lang=%s reason=%s: %v", lang, reason, err)
			}
			if out == "" || strings.Contains(out, "assistant-notify.") {
				t.Fatalf("lang=%s reason=%s: missing translation: %q", lang, reason, out)
			}
			if strings.Contains(out, "Notification sent.") {
				t.Fatalf("lang=%s reason=%s: misleading sent answer: %q", lang, reason, out)
			}
		}
	}
}

// The gate Host reads a conversation's task from the origin book (notifygate_wire.go): an OriginTask ref on its own machine or with either machine unknown, and nothing for another machine or origin.
func TestNotifyGateHostReadsTheTaskOrigin(t *testing.T) {
	s, ctx := newTestService(t, newFakeHub().withMachine()), t.Context()
	s.originSet(ctx, "server", "o-run", OriginTask, "rt_x", "")
	s.originSet(ctx, "", "o-any", OriginTask, "rt_y", "")
	s.originSet(ctx, "server", "o-chat", OriginUser, "", "")
	for _, tc := range []struct{ machine, session, ref string }{
		{"server", "o-run", "rt_x"}, {"", "o-run", "rt_x"}, {"laptop", "o-run", ""}, {"laptop", "o-any", "rt_y"}, {"server", "o-chat", ""}, {"server", "o-none", ""}} {
		if ref := (notifyGateHost{s, s}).TaskOrigin(tc.machine, tc.session); ref != tc.ref {
			t.Errorf("TaskOrigin(%q, %q) = %q, want %q", tc.machine, tc.session, ref, tc.ref)
		}
	}
}
