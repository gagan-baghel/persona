//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

type watchToolReply struct {
	Watch   *w.ExternalWatch  `json:"watch,omitempty"`
	Watches []w.ExternalWatch `json:"watches,omitempty"`
	Deleted bool              `json:"deleted,omitempty"`
}

func decodeWatchReply(t *testing.T, res proto.ToolResult) watchToolReply {
	t.Helper()
	if res.IsError {
		t.Fatalf("watch_source returned error: %s", toolText(res))
	}
	var out watchToolReply
	if err := json.Unmarshal([]byte(toolText(res)), &out); err != nil {
		t.Fatalf("decode watch_source reply %q: %v", toolText(res), err)
	}
	return out
}

func TestExternalWatchToolDirectCreateOnVerifiedOwnerRequest(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	setSettings(t, f.Service, func(cfg *Settings) { cfg.Main = "main"; cfg.MachineID = "server" })

	// Discoverable in both main and non-main owner Assistant chats, hidden from agents.
	if !toolListed(f.Service.sessionMCPTools(ctx, "server", "side_trip", true, false), watchSourceTool) ||
		!toolListed(f.Service.ToolsFor(ctx, "server", "side_trip"), watchSourceTool) {
		t.Fatal("watch_source must be discoverable in non-main owner Assistant conversations")
	}
	if toolListed(f.Service.AgentTools(), watchSourceTool) {
		t.Fatal("watch_source must not be listed for agent sessions")
	}
	if res := f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"list"}`), false); !res.IsError {
		t.Fatalf("non-assistant caller reached watch_source: %s", toolText(res))
	}

	// Missing explicit on_match must be refused (no hidden default).
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "有 Alice 的邮件告诉我")
	if res := f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "No action",
		"external_ref": {"provider": "mail", "channel": "work"},
		"senders": ["alice@example.com"],
		"user_requested": true
	}`), true); !res.IsError {
		t.Fatalf("expected error when on_match is omitted, got: %s", toolText(res))
	}

	// Verified Chinese current-turn owner request -> direct cardless create, default standing (one_shot=false).
	f.Service.inbox.externalTriage = func(context.Context, externalTriageInput) ([]externalVerdict, error) {
		t.Fatal("watch routing must never call the external triage model")
		return nil, nil
	}
	notifyWatch := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Alice email",
		"external_ref": {"provider": "mail", "channel": "work"},
		"senders": ["alice@example.com"],
		"on_match": "notify",
		"user_requested": true
	}`), true)).Watch
	if notifyWatch == nil || notifyWatch.ID == "" || notifyWatch.OneShot || notifyWatch.OnMatch != w.ExternalWatchActionNotify {
		t.Fatalf("unexpected notify watch: %+v", notifyWatch)
	}

	// Verified English current-turn owner request for wake in a non-main chat, explicit one_shot=true.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "side_trip", "Watch for the next GitHub release mention and summarize it here")
	registerWatchSession(f, "side_trip")
	wakeWatch := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "side_trip", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Release summary",
		"external_ref": {"provider": "github", "container": {"kind": "repository", "id": "example/repo"}},
		"keywords": ["release"],
		"on_match": "wake",
		"one_shot": true,
		"instruction": "Summarize the release notes",
		"user_requested": true
	}`), true)).Watch
	if wakeWatch == nil || !wakeWatch.OneShot || wakeWatch.SessionID != "side_trip" || wakeWatch.OnMatch != w.ExternalWatchActionWake {
		t.Fatalf("unexpected wake watch: %+v", wakeWatch)
	}
	if len(f.Service.pendingQuestions()) != 0 {
		t.Fatalf("verified owner requests opened confirmation cards: %+v", f.Service.pendingQuestions())
	}

	// Verify both created watches trigger end-to-end (direct push with 0 model calls; wake into side_trip).
	if err := f.Service.InboxCollected(ctx, w.InboxRound{Mail: &w.InboxMailRead{Accounts: []w.InboxMailAccount{{
		ID: "work", Email: "owner@example.com",
		Messages: []w.InboxMailSummary{{
			UID: 401, Mailbox: "INBOX", MessageID: "<tool-alice@example.com>",
			Subject: "Signed NDA", Snippet: "Attached is the signed NDA.", Date: time.Now().UTC().Format(time.RFC3339),
			From: w.MailAddress{Name: "Alice", Email: "alice@example.com"},
		}},
	}}}}); err != nil {
		t.Fatal(err)
	}
	now := f.collect(t, w.InboxSource{ID: "github", Things: []connector.InboxThing{{
		Thread: "example/repo#88", Last: "rel_88", URL: "https://github.com/example/repo/pull/88",
		Title: "Release v3.0", Preview: "Ready to ship", Sender: "Maintainer", At: time.Now(),
	}}})
	f.sweep(t, now)

	f.hub.mu.Lock()
	pushes := slices.Clone(f.hub.pushes)
	sends := slices.Clone(f.hub.sends)
	modelReqs := f.hub.modelRequests
	f.hub.mu.Unlock()
	if modelReqs != 0 {
		t.Fatalf("watch routing invoked model %d times, want 0", modelReqs)
	}
	if len(pushes) != 1 || !strings.Contains(pushes[0].Title+"\n"+pushes[0].Body, "Signed NDA") {
		t.Fatalf("expected 1 direct watch push for Signed NDA, got %+v", pushes)
	}
	if !slices.ContainsFunc(sends, func(s map[string]any) bool {
		sid, _ := s["session_id"].(string)
		text, _ := s["text"].(string)
		return sid == "side_trip" && strings.Contains(text, "Release v3.0") && strings.Contains(text, "Summarize the release notes")
	}) {
		t.Fatalf("expected wake delivery into side_trip, got %+v", sends)
	}
}

func TestExternalWatchToolRequiresCardWhenForgedInferredOrUnattended(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	setSettings(t, f.Service, func(cfg *Settings) { cfg.Main = "main" })

	// 1. Forged user_requested=true on an unrelated owner turn MUST open a phone confirmation card.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Summarize this PDF for me")
	forgedRes := make(chan proto.ToolResult, 1)
	go func() {
		forgedRes <- f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
			"action": "create",
			"title": "Forged watch",
			"external_ref": {"provider": "mail", "channel": "work"},
			"senders": ["bob@example.com"],
			"on_match": "notify",
			"user_requested": true
		}`), true)
	}()
	card, ok := awaitCard(f.Service)
	if !ok || card.Kind != proto.IxPermission {
		t.Fatalf("expected confirmation card when user_requested=true on unrelated owner turn, got: %+v, %t", card, ok)
	}
	if _, err := f.Service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
		t.Fatal(err)
	}
	<-forgedRes

	// 2. Model-inferred (user_requested=false) MUST open a phone confirmation card even on a watch-phrased turn.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Tell me when Alice emails me")
	inferredRes := make(chan proto.ToolResult, 1)
	go func() {
		inferredRes <- f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
			"action": "create",
			"title": "Inferred watch",
			"external_ref": {"provider": "mail", "channel": "work"},
			"senders": ["bob@example.com"],
			"on_match": "notify",
			"user_requested": false
		}`), true)
	}()
	card, ok = awaitCard(f.Service)
	if !ok || card.Kind != proto.IxPermission {
		t.Fatalf("expected confirmation card for model-inferred watch, got: %+v, %t", card, ok)
	}
	if _, err := f.Service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
		t.Fatal(err)
	}
	<-inferredRes

	// 3. Unvouched transcript (not sent through SendParams/humanSent) MUST open a confirmation card.
	f.hub.setItems(proto.Item{
		ID:          "u_unvouched",
		Role:        "user",
		Kind:        proto.KindText,
		ClientMsgID: "spoofed-id",
		Text:        "Tell me when Alice emails me",
	})
	unvouchedRes := make(chan proto.ToolResult, 1)
	go func() {
		unvouchedRes <- f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
			"action": "create",
			"title": "Unvouched watch",
			"external_ref": {"provider": "mail", "channel": "work"},
			"senders": ["alice@example.com"],
			"on_match": "notify",
			"user_requested": true
		}`), true)
	}()
	card, ok = awaitCard(f.Service)
	if !ok || card.Kind != proto.IxPermission {
		t.Fatalf("expected confirmation card for unvouched turn, got: %+v, %t", card, ok)
	}
	if _, err := f.Service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
		t.Fatal(err)
	}
	<-unvouchedRes

	// None of the declined watches may persist.
	if listed := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"list"}`), true)); len(listed.Watches) != 0 {
		t.Fatalf("declined watches persisted: %+v", listed.Watches)
	}

	// 4. Unattended scheduled round MUST open a confirmation card even if user_requested=true and prior turn was vouched.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Tell me when Carol emails me")
	f.Service.schedule().NoteRound("server", "main", "task_unattended", "", time.Now())
	unattendedRes := make(chan proto.ToolResult, 1)
	go func() {
		unattendedRes <- f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
			"action": "create",
			"title": "Unattended watch",
			"external_ref": {"provider": "mail", "channel": "work"},
			"senders": ["carol@example.com"],
			"on_match": "notify",
			"user_requested": true
		}`), true)
	}()
	card, ok = awaitCard(f.Service)
	if !ok || card.Kind != proto.IxPermission {
		t.Fatalf("expected confirmation card for unattended watch, got: %+v, %t", card, ok)
	}
	if _, err := f.Service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":true}`)}); err != nil {
		t.Fatal(err)
	}
	approved := decodeWatchReply(t, <-unattendedRes)
	if approved.Watch == nil || approved.Watch.ID == "" {
		t.Fatalf("approved unattended watch missing: %+v", approved)
	}
	f.Service.schedule().EndRound("server", "main", "task_unattended")
}

func TestExternalWatchToolCardlessPauseDeleteAndResumeConsent(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	setSettings(t, f.Service, func(cfg *Settings) { cfg.Main = "main" })
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Tell me when Carol emails me")

	created := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Carol email",
		"external_ref": {"provider": "mail", "channel": "work"},
		"senders": ["carol@example.com"],
		"on_match": "notify",
		"user_requested": true
	}`), true)).Watch
	if created == nil || created.ID == "" {
		t.Fatalf("watch create failed: %+v", created)
	}

	// Pause MUST stay cardless even during an unattended scheduled round.
	f.Service.schedule().NoteRound("server", "main", "task_unattended_pause", "", time.Now())
	paused := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "pause",
		"watch_id": "`+string(created.ID)+`"
	}`), true))
	if paused.Watch == nil || paused.Watch.Status != w.ExternalWatchPaused {
		t.Fatalf("pause failed: %+v", paused)
	}
	if len(f.Service.pendingQuestions()) != 0 {
		t.Fatalf("pause opened a confirmation card: %+v", f.Service.pendingQuestions())
	}
	f.Service.schedule().EndRound("server", "main", "task_unattended_pause")

	// Resume on an unrelated owner turn MUST open a confirmation card even with user_requested=true.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "What is on my calendar today?")
	resumeForged := make(chan proto.ToolResult, 1)
	go func() {
		resumeForged <- f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
			"action": "resume",
			"watch_id": "`+string(created.ID)+`",
			"user_requested": true
		}`), true)
	}()
	card, ok := awaitCard(f.Service)
	if !ok || card.Kind != proto.IxPermission {
		t.Fatalf("expected confirmation card for unrequested resume, got: %+v, %t", card, ok)
	}
	if _, err := f.Service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
		t.Fatal(err)
	}
	<-resumeForged

	// Resume on a verified explicit owner request succeeds cardless.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "恢复 Carol email 的盯事")
	resumed := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "resume",
		"watch_id": "`+string(created.ID)+`",
		"user_requested": true
	}`), true))
	if resumed.Watch == nil || resumed.Watch.Status != w.ExternalWatchActive {
		t.Fatalf("verified resume failed: %+v", resumed)
	}
	if len(f.Service.pendingQuestions()) != 0 {
		t.Fatalf("verified resume opened a confirmation card: %+v", f.Service.pendingQuestions())
	}

	// Delete MUST stay cardless even during an unattended scheduled round.
	f.Service.schedule().NoteRound("server", "main", "task_unattended_delete", "", time.Now())
	defer f.Service.schedule().EndRound("server", "main", "task_unattended_delete")
	deleted := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "delete",
		"watch_id": "`+string(created.ID)+`"
	}`), true))
	if !deleted.Deleted {
		t.Fatalf("delete failed: %+v", deleted)
	}
	if len(f.Service.pendingQuestions()) != 0 {
		t.Fatalf("delete opened a confirmation card: %+v", f.Service.pendingQuestions())
	}
	listed := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"list"}`), true))
	if len(listed.Watches) != 0 {
		t.Fatalf("deleted watch still listed: %+v", listed.Watches)
	}
}

func TestExternalWatchPushClassifiesAsOwnerSubscribedUnderDecisionGate(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	setSettings(t, f.Service, func(cfg *Settings) { cfg.Main = "main"; cfg.MachineID = "server" })

	// 1. Direct watch push carries PushGateSubscribed (#21464) so it rings under the default decision-rights gate.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Tell me when Alice emails me")
	decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Alice mail alert",
		"external_ref": {"provider": "mail", "channel": "work"},
		"senders": ["alice@example.com"],
		"on_match": "notify",
		"user_requested": true
	}`), true))

	if err := f.Service.InboxCollected(ctx, w.InboxRound{Mail: &w.InboxMailRead{Accounts: []w.InboxMailAccount{{
		ID: "work", Email: "owner@example.com",
		Messages: []w.InboxMailSummary{{
			UID: 501, Mailbox: "INBOX", MessageID: "<gate-alice@example.com>",
			Subject: "Urgent invoice", Snippet: "Invoice attached", Date: time.Now().UTC().Format(time.RFC3339),
			From: w.MailAddress{Name: "Alice", Email: "alice@example.com"},
		}},
	}}}}); err != nil {
		t.Fatal(err)
	}
	f.sweep(t, time.Now())

	f.hub.mu.Lock()
	directPushes := slices.Clone(f.hub.pushes)
	f.hub.mu.Unlock()
	if len(directPushes) != 1 || directPushes[0].GateClass != w.PushGateSubscribed || directPushes[0].Level != w.LevelP0 {
		t.Fatalf("direct pushes = %+v, want one subscribed P0 push for an explicit on_match=notify watch", directPushes)
	}

	// 2. Wake watch: both a same-chat wake and a new-conversation wake authorize notify_user as PushGateSubscribed,
	// while an ordinary un-woken chat's notify_user is held by the default decision-rights gate.
	registerWatchSession(f, "side_watch")
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "side_watch", "Watch example/repo for billing and summarize it here")
	decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "side_watch", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Billing wake",
		"external_ref": {"provider": "github", "container": {"kind": "repository", "id": "example/repo"}},
		"keywords": ["billing"],
		"on_match": "wake", "one_shot": true,
		"user_requested": true
	}`), true))

	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Start a new chat whenever example/repo mentions outage")
	newWake := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Outage new chat",
		"external_ref": {"provider": "github", "container": {"kind": "repository", "id": "example/repo"}},
		"keywords": ["outage"],
		"on_match": "wake",
		"new_conversation": true,
		"user_requested": true
	}`), true)).Watch

	now := f.collect(t, w.InboxSource{ID: "github", Things: []connector.InboxThing{
		{
			Thread: "example/repo#91", Last: "bill_91", URL: "https://github.com/example/repo/issues/91",
			Title: "Billing question", Preview: "Need billing check", Sender: "Finance", At: time.Now(),
		},
		{
			Thread: "example/repo#92", Last: "out_92", URL: "https://github.com/example/repo/issues/92",
			Title: "Outage report", Preview: "Service outage", Sender: "Ops", At: time.Now(),
		},
	}})
	f.sweep(t, now)

	// Same-chat woken session -> notify_user classifies as PushGateSubscribed and pushes.
	res := f.Service.mcpCall(ctx, "server", "side_watch", "notify_user", json.RawMessage(`{"title":"Billing update","body":"Summarized the billing issue"}`), true)
	if res.IsError {
		t.Fatalf("notify_user in same-chat watch wake failed: %s", toolText(res))
	}
	f.hub.mu.Lock()
	afterSameWake := slices.Clone(f.hub.pushes)
	f.hub.mu.Unlock()
	if len(afterSameWake) != 2 || afterSameWake[1].GateClass != w.PushGateSubscribed {
		t.Fatalf("same-chat watch wake notify_user did not push with PushGateSubscribed: %+v", afterSameWake)
	}

	// New-conversation watch wake (OriginTask + a live wake for the watch ID) -> notify_user is subscribed.
	f.Service.originSet(ctx, "server", "new_watch_chat", OriginTask, string(newWake.ID), "")
	f.Service.noteExternalWatchWake("server", "new_watch_chat", newWake.ID, now, now)
	res = f.Service.mcpCall(ctx, "server", "new_watch_chat", "notify_user", json.RawMessage(`{"title":"Outage summary","body":"Investigated outage"}`), true)
	if res.IsError {
		t.Fatalf("notify_user in new-chat watch wake failed: %s", toolText(res))
	}
	f.hub.mu.Lock()
	afterNewWake := slices.Clone(f.hub.pushes)
	f.hub.mu.Unlock()
	if len(afterNewWake) != 3 || afterNewWake[2].GateClass != w.PushGateSubscribed {
		t.Fatalf("new-chat watch wake notify_user did not push with PushGateSubscribed: %+v", afterNewWake)
	}

	// Once the owner sends a new human message to side_watch, the watch-wake grant clears and unrequested notify_user
	// classifies as PushGateSilent so the hub decision-rights gate holds it off the phone.
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "side_watch", "Thanks, looks good")
	res = f.Service.mcpCall(ctx, "server", "side_watch", "notify_user", json.RawMessage(`{"title":"FYI","body":"Routine progress"}`), true)
	if res.IsError {
		t.Fatalf("notify_user after owner reply errored: %s", toolText(res))
	}
	f.hub.mu.Lock()
	afterOwnerReply := slices.Clone(f.hub.pushes)
	f.hub.mu.Unlock()
	if len(afterOwnerReply) != 4 || afterOwnerReply[3].GateClass != w.PushGateSilent {
		t.Fatalf("unrequested notify_user after owner reply GateClass = %+v, want %q", afterOwnerReply, w.PushGateSilent)
	}
}
