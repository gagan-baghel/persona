//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/pushgrade"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Through the tool, in the user's language: a hub that reached no device makes notify_user say so, not "sent".
func TestNotifyUserWithNoDeviceSaysTheUserWasNotAlerted(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	zero := 0
	f.notifyResult = NotifyResult{OK: true, Devices: &zero, Reason: "no_device"}
	s := newTestService(t, f)
	out, err := runTool(s, "routine-conv", "notify_user", map[string]any{"title": "Report", "body": "Ready."})
	if err != nil {
		t.Fatal(err)
	}
	if want := i18n.T(s.lang(t.Context()), "assistant-notify.no_device_notice"); out != want {
		t.Fatalf("answer = %q, want %q", out, want)
	}
}

// Through the real notify_user tool path, a delivery drop keeps its precise reason in the unified
// notification log without setting Held or returning the grading-held copy.
func TestNotifyUserDropReasonIsNotBriefingHeld(t *testing.T) {
	for _, tc := range []struct {
		reason string
		key    string
	}{
		{reason: pushgrade.ReasonMuted, key: "assistant-notify.muted_notice"},
		{reason: pushgrade.ReasonNotifyCooldown, key: "assistant-notify.cooldown_notice"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.ownModels = true
			zero := 0
			f.notifyResult = NotifyResult{OK: true, Devices: &zero, Reason: tc.reason}
			s := newTestService(t, f)
			out, err := runTool(s, "routine-conv", "notify_user", map[string]any{"title": "Report", "body": "Ready."})
			if err != nil {
				t.Fatal(err)
			}
			if want := i18n.T(s.lang(t.Context()), tc.key); out != want {
				t.Fatalf("answer = %q, want %q (not the grading-held answer)", out, want)
			}
			s.notifs.mu.Lock()
			defer s.notifs.mu.Unlock()
			if len(s.notifs.items) != 1 {
				t.Fatalf("notification log has %d entries, want 1", len(s.notifs.items))
			}
			got := s.notifs.items[0]
			if got.Held || got.HeldReason != tc.reason {
				t.Fatalf("notification log Held=%v HeldReason=%q, want false and %q", got.Held, got.HeldReason, tc.reason)
			}
		})
	}
}
