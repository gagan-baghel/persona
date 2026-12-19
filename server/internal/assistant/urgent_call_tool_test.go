//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/assistant/northstar"
	"github.com/nwverse/persona/server/internal/assistant/pushgrade"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func notifyWorkEvents(s *Service) []db.WorkEvent {
	s.work.mu.Lock()
	defer s.work.mu.Unlock()
	var out []db.WorkEvent
	for _, ev := range s.work.testEvents {
		if ev.Kind == northstar.NotifyEventKind {
			out = append(out, ev)
		}
	}
	return out
}

// TestUrgentFallbackSuppressesChannelCopiesWhenPushSuppressed verifies that urgent_call's fallback P0
// push suppresses Feishu and extension channel copies and reports honestly to the model whenever the
// hub suppresses the push (session/space mute, keyless cooldown, or grading hold), while keeping
// channel copies enabled for no_device outcomes.
func TestUrgentFallbackSuppressesChannelCopiesWhenPushSuppressed(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	zero := 0
	cases := []struct {
		name               string
		res                NotifyResult
		wantFeishuCopies   int
		wantChannelCopies  int
		wantPushedLately   bool
		wantClaimDelivered bool
		wantTextSubstr     string
		wantMissed         string
	}{
		{
			name:               "muted",
			res:                NotifyResult{OK: true, Held: false, Reason: pushgrade.ReasonMuted},
			wantFeishuCopies:   0,
			wantChannelCopies:  0,
			wantPushedLately:   false,
			wantClaimDelivered: false,
			wantTextSubstr:     i18n.T(i18n.En, "assistant-notify.muted_notice"),
			wantMissed:         pushgrade.ReasonMuted,
		},
		{
			name:               "keyless cooldown",
			res:                NotifyResult{OK: true, Held: false, Reason: pushgrade.ReasonNotifyCooldown, Devices: &zero},
			wantFeishuCopies:   0,
			wantChannelCopies:  0,
			wantPushedLately:   false,
			wantClaimDelivered: false,
			wantTextSubstr:     i18n.T(i18n.En, "assistant-notify.cooldown_notice"),
			wantMissed:         pushgrade.ReasonNotifyCooldown,
		},
		{
			name:               "grading held",
			res:                NotifyResult{OK: true, Held: true, Reason: "ln_p1_held", Devices: &zero},
			wantFeishuCopies:   0,
			wantChannelCopies:  0,
			wantPushedLately:   false,
			wantClaimDelivered: false,
			wantTextSubstr:     i18n.T(i18n.En, "assistant-notify.ln_held_notice"),
			wantMissed:         pushgrade.MissedHeld,
		},
		{
			name:               "no_device",
			res:                NotifyResult{OK: true, Devices: &zero, Reason: pushgrade.MissedNoDevice},
			wantFeishuCopies:   1,
			wantChannelCopies:  2,
			wantPushedLately:   true,
			wantClaimDelivered: true,
			wantTextSubstr:     "Sent it as a P0 notification instead",
			wantMissed:         pushgrade.MissedNoDevice,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, f := notifyCopyService(t, tc.res)
				out, err := runToolOn(s, "server", "s1", "urgent_call", moneyLoss)
				if err != nil {
					t.Fatalf("urgent_call: %v", err)
				}
				synctest.Wait()

				if !strings.Contains(out, "Did not ring") || !strings.Contains(out, "("+urgentcall.SkipOff+":") {
					t.Fatalf("answer = %q, want gate skip prefix for %q", out, urgentcall.SkipOff)
				}
				if tc.wantClaimDelivered {
					if !strings.Contains(out, tc.wantTextSubstr) {
						t.Fatalf("answer = %q, want substring %q", out, tc.wantTextSubstr)
					}
				} else {
					if strings.Contains(out, "Sent it as a P0 notification") {
						t.Fatalf("suppressed answer %q falsely claimed the P0 notification was sent", out)
					}
					if !strings.Contains(out, tc.wantTextSubstr) {
						t.Fatalf("answer = %q, want honest suppression text %q", out, tc.wantTextSubstr)
					}
				}

				if got := f.appParams(AppFeishu, FeishuPost); len(got) != tc.wantFeishuCopies {
					t.Fatalf("Feishu posts = %d (%v), want %d", len(got), got, tc.wantFeishuCopies)
				}
				if got := f.appParams(AppChannels, ChannelsSend); len(got) != tc.wantChannelCopies {
					t.Fatalf("channel sends = %d (%v), want %d", len(got), got, tc.wantChannelCopies)
				}
				for _, ch := range []string{channel.Feishu, "examplechat", "otherchat"} {
					if got := s.pushedLately(ch, "server", "s1"); got != tc.wantPushedLately {
						t.Fatalf("pushedLately(%q) = %v, want %v", ch, got, tc.wantPushedLately)
					}
				}

				events := notifyWorkEvents(s)
				if len(events) != 1 {
					t.Fatalf("notify work events = %d (%+v), want 1", len(events), events)
				}
				if got, _ := events[0].Detail["missed"].(string); got != tc.wantMissed {
					t.Fatalf("recordNotify missed = %q, want %q (detail=%+v)", got, tc.wantMissed, events[0].Detail)
				}
			})
		})
	}
}
