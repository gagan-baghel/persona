package assistantwire

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestNotificationRoutesRegistered(t *testing.T) {
	for _, want := range []string{
		"GET /api/v1/assistant/notifications",
		"POST /api/v1/assistant/notifications/{id}/ack",
	} {
		if !slices.Contains(Routes, want) {
			t.Errorf("assistantwire.Routes missing %q", want)
		}
	}
}

func TestNotificationEnumsValid(t *testing.T) {
	if !NotificationKindNotifyUser.Valid() || !NotificationKindRoutinePush.Valid() {
		t.Fatal("known notification kinds must be valid")
	}
	if NotificationKind("future_kind").Valid() {
		t.Fatal("unknown notification kind must not be valid")
	}

	for _, status := range []NotificationRunStatus{NotificationRunStatusOK, NotificationRunStatusFailed, NotificationRunStatusSkipped} {
		if !status.Valid() {
			t.Fatalf("known run status %q must be valid", status)
		}
	}
	if NotificationRunStatus("future_status").Valid() || NotificationRunStatus("").Valid() {
		t.Fatal("unknown or empty run status must not be valid")
	}

	if !NotificationAckUnhandled.Valid() || !NotificationAckHandled.Valid() {
		t.Fatal("known notification ack states must be valid")
	}
	if NotificationAckState("future_state").Valid() || NotificationAckState("").Valid() {
		t.Fatal("unknown or empty notification ack state must not be valid")
	}

	for _, outcome := range []PushDeliveryOutcome{
		PushDeliveryOutcomePending, PushDeliveryOutcomeAccepted, PushDeliveryOutcomeRefused, PushDeliveryOutcomeUnknown,
	} {
		if !outcome.Valid() {
			t.Fatalf("known push delivery outcome %q must be valid", outcome)
		}
	}
	if PushDeliveryOutcome("future_outcome").Valid() || PushDeliveryOutcome("").Valid() {
		t.Fatal("unknown or empty push delivery outcome must not be valid")
	}

	for _, gc := range []PushGateClass{
		PushGateDecision, PushGateSubscribed, PushGateUrgent, PushGateSilent,
	} {
		if !gc.Valid() {
			t.Fatalf("known push gate class %q must be valid", gc)
		}
	}
	if PushGateClass("future_class").Valid() || PushGateClass("").Valid() {
		t.Fatal("unknown or empty push gate class must not be valid")
	}

	for _, status := range []PushFallbackStatus{
		PushFallbackSent, PushFallbackFailed, PushFallbackNotConfigured,
	} {
		if !status.Valid() {
			t.Fatalf("known push fallback status %q must be valid", status)
		}
	}
	if PushFallbackStatus("future_fallback").Valid() || PushFallbackStatus("").Valid() {
		t.Fatal("unknown or empty push fallback status must not be valid")
	}
}

func TestNotificationAckAndEventJSON(t *testing.T) {
	evRaw, err := json.Marshal(NotificationsChangedEvent{Type: EventNotificationsChanged})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if string(evRaw) != `{"type":"assistant_notifications"}` {
		t.Fatalf("event JSON = %s, want %s", evRaw, `{"type":"assistant_notifications"}`)
	}

	unhandledRaw, err := json.Marshal(UnhandledNotificationAck())
	if err != nil {
		t.Fatalf("marshal unhandled ack: %v", err)
	}
	if string(unhandledRaw) != `{"state":"unhandled"}` {
		t.Fatalf("unhandled ack JSON = %s, want %s", unhandledRaw, `{"state":"unhandled"}`)
	}

	at := time.Date(2026, 12, 1, 9, 5, 0, 0, time.UTC)
	handled := HandledNotificationAck(at)
	if !handled.Handled() || UnhandledNotificationAck().Handled() {
		t.Fatal("Handled() mismatch")
	}
	handledRaw, err := json.Marshal(handled)
	if err != nil {
		t.Fatalf("marshal handled ack: %v", err)
	}
	if string(handledRaw) != `{"state":"handled","at":"2026-12-01T09:05:00Z"}` {
		t.Fatalf("handled ack JSON = %s", handledRaw)
	}
}

func TestDecidePhoneNotifyEffectiveGrading(t *testing.T) {
	tests := []struct {
		name      string
		gate      PushGateClass
		level     string
		held      string
		isMain    bool
		configure func(*PushGradingEffective)
		want      PhoneNotifyDecision
	}{
		{
			name: "unrequested main defaults to held P1", gate: PushGateSilent, isMain: true,
			want: PhoneNotifyDecision{HeldReason: "ln_p1_held", Level: LevelP1},
		},
		{
			name: "unrequested other defaults to held P1", gate: PushGateSilent,
			want: PhoneNotifyDecision{HeldReason: "ln_p1_held", Level: LevelP1},
		},
		{
			name: "owner action holds explicit P0", gate: PushGateUrgent, level: LevelP0, isMain: true,
			configure: func(cfg *PushGradingEffective) { cfg.Actions.P0 = PushGradingActionHold },
			want:      PhoneNotifyDecision{HeldReason: "ln_p1_held", Level: LevelP0},
		},
		{
			name: "P2 is silent", gate: PushGateSilent, level: LevelP2, isMain: true,
			want: PhoneNotifyDecision{HeldReason: AttentionReasonSilent, Level: LevelP2},
		},
		{
			name: "owner main override promotes level-less notification", gate: PushGateSilent, isMain: true,
			configure: func(cfg *PushGradingEffective) {
				cfg.NotifyUser.Main = LevelP0
				cfg.By["notify_user.main"] = "base"
			},
			want: PhoneNotifyDecision{Allow: true, Level: LevelP0},
		},
		{
			name: "track cap survives owner level override", gate: PushGateSilent, level: LevelP2,
			configure: func(cfg *PushGradingEffective) {
				cfg.NotifyUser.Others = LevelP0
				cfg.By["notify_user.others"] = "base"
			},
			want: PhoneNotifyDecision{HeldReason: AttentionReasonSilent, Level: LevelP2},
		},
		{
			name: "others max caps explicit P0", gate: PushGateUrgent, level: LevelP0,
			configure: func(cfg *PushGradingEffective) { cfg.NotifyUser.OthersMax = LevelP1 },
			want:      PhoneNotifyDecision{HeldReason: "ln_p1_held", Level: LevelP1},
		},
		{
			name: "owner action pushes explicit P1", gate: PushGateSilent, level: LevelP1,
			configure: func(cfg *PushGradingEffective) { cfg.Actions.P1 = PushGradingActionPush },
			want:      PhoneNotifyDecision{Allow: true, Level: LevelP1},
		},
		{
			name: "explicit subscribed P1 is not promoted", gate: PushGateSubscribed, level: LevelP1,
			want: PhoneNotifyDecision{HeldReason: "ln_p1_held", Level: LevelP1},
		},
		{
			name: "level-less subscribed defaults to P0", gate: PushGateSubscribed,
			want: PhoneNotifyDecision{Allow: true, Level: LevelP0},
		},
		{
			name: "quote rejection reason survives grading hold", gate: PushGateSilent, held: PushHeldDecisionGateQuoteUnverified,
			want: PhoneNotifyDecision{HeldReason: PushHeldDecisionGateQuoteUnverified, Level: LevelP1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultPushGradingEffective()
			if tc.configure != nil {
				tc.configure(&cfg)
			}
			got := DecidePhoneNotify(PhoneNotifyDecisionInput{
				Effective: cfg, Base: cfg, GateClass: tc.gate, CappedLevel: tc.level, HeldReason: tc.held, IsMain: tc.isMain,
			})
			if got != tc.want {
				t.Fatalf("DecidePhoneNotify() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDecidePhoneNotifyAttentionAndHush(t *testing.T) {
	cfg := DefaultPushGradingEffective()
	quiet := Attention{Mode: AttentionQuiet}
	tests := []struct {
		name      string
		effective PushGradingEffective
		base      PushGradingEffective
		gate      PushGateClass
		level     string
		want      PhoneNotifyDecision
	}{
		{
			name: "quiet hushes explicit P0", effective: cfg, base: cfg, gate: PushGateUrgent, level: LevelP0,
			want: PhoneNotifyDecision{Allow: true, Level: LevelP0, Hush: true},
		},
		{
			name: "quiet holds explicit P1", effective: cfg, base: cfg, gate: PushGateSilent, level: LevelP1,
			want: PhoneNotifyDecision{HeldReason: AttentionReasonQuietHeld, Level: LevelP1},
		},
		{
			name: "disabled grading still hushes subscribed P0", effective: func() PushGradingEffective {
				c := DefaultPushGradingEffective()
				c.Enabled = false
				return c
			}(), base: func() PushGradingEffective {
				c := DefaultPushGradingEffective()
				c.Enabled = false
				return c
			}(), gate: PushGateSubscribed,
			want: PhoneNotifyDecision{Allow: true, Level: LevelP0, Hush: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DecidePhoneNotify(PhoneNotifyDecisionInput{
				Effective: tc.effective, Base: tc.base, Attention: quiet, GateClass: tc.gate, CappedLevel: tc.level,
			})
			if got != tc.want {
				t.Fatalf("DecidePhoneNotify() = %+v, want %+v", got, tc.want)
			}
		})
	}

	base := DefaultPushGradingEffective()
	effective := DefaultPushGradingEffective()
	effective.NotifyUser.Main = LevelP0
	effective.By["notify_user.main"] = "base"
	got := DecidePhoneNotify(PhoneNotifyDecisionInput{
		Effective: effective, Base: base, Attention: quiet, GateClass: PushGateSilent, IsMain: true,
	})
	want := PhoneNotifyDecision{HeldReason: AttentionReasonQuietHeld, Level: LevelP0}
	if got != want {
		t.Fatalf("base quiet hold = %+v, want %+v", got, want)
	}
}
