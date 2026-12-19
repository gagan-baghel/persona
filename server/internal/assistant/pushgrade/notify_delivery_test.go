package pushgrade

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The hub answers that count as "deliberately suppressed" are exactly the ones that get no channel copy and no
// promotion: held by push grading or the decision-rights gate, muted, and the keyless cooldown. Every other outcome,
// including no_device, filtered, kept and queued, goes through as before.
func TestSuppressesCopies(t *testing.T) {
	zero := 0
	for _, tc := range []struct {
		name string
		res  assistantwire.NotifyResult
		want bool
	}{
		{"held by push grading", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held", Devices: &zero}, true},
		{"held by the decision-rights gate", assistantwire.NotifyResult{OK: true, Held: true, Reason: assistantwire.PushHeldDecisionGate}, true},
		{"muted", assistantwire.NotifyResult{OK: true, Reason: ReasonMuted, Devices: &zero}, true},
		{"keyless cooldown", assistantwire.NotifyResult{OK: true, Reason: ReasonNotifyCooldown, Devices: &zero}, true},
		{"a real push", assistantwire.NotifyResult{OK: true, Devices: &zero}, false},
		{"no device", assistantwire.NotifyResult{OK: true, Reason: MissedNoDevice, Devices: &zero}, false},
		{"filtered", assistantwire.NotifyResult{OK: true, Reason: MissedFiltered, Devices: &zero}, false},
		{"kept for an offline device", assistantwire.NotifyResult{OK: true, Kept: 1, Reason: MissedNoDevice, Devices: &zero}, false},
		{"queued while the hub is away", assistantwire.NotifyResult{OK: true, Queued: true}, false},
		{"a hub that does not report devices", assistantwire.NotifyResult{OK: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SuppressesCopies(tc.res); got != tc.want {
				t.Fatalf("SuppressesCopies = %v, want %v", got, tc.want)
			}
		})
	}
}

// Only the decision-rights gate's reasons are gate-held; every other reason is not.
func TestIsDecisionGateHeldReason(t *testing.T) {
	for reason, want := range map[string]bool{
		assistantwire.PushHeldDecisionGate:                true,
		assistantwire.PushHeldDecisionGateQuoteUnverified: true,
		assistantwire.PushHeldDecisionGateQuoteUsed:       true,
		"ln_p1_held":   false,
		ReasonMuted:    false,
		MissedHeld:     false,
		MissedFiltered: false,
		"":             false,
	} {
		if got := IsDecisionGateHeldReason(reason); got != want {
			t.Errorf("IsDecisionGateHeldReason(%q) = %v, want %v", reason, got, want)
		}
	}
}

// Why no device took a notice, from the hub's answer: a deliberate suppression first (held, then a mute or the keyless
// cooldown), then a real device, then the outcomes a hub that reports devices names (kept, filtered, no_device). A hub
// that reports no device count is counted as before unless it names a suppression.
func TestMissed(t *testing.T) {
	devices := func(n int) *int { return &n }
	for _, tc := range []struct {
		name string
		res  assistantwire.NotifyResult
		want string
	}{
		{"queued", assistantwire.NotifyResult{OK: true, Queued: true}, MissedHubAway},
		{"a device took it", assistantwire.NotifyResult{OK: true, Devices: devices(2)}, ""},
		{"muted", assistantwire.NotifyResult{OK: true, Reason: ReasonMuted}, ReasonMuted},
		{"cooldown", assistantwire.NotifyResult{OK: true, Reason: ReasonNotifyCooldown}, ReasonNotifyCooldown},
		{"a hub that does not report devices", assistantwire.NotifyResult{OK: true}, ""},
		{"held", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held", Devices: devices(0)}, MissedHeld},
		{"held by a hub that does not report devices", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held"}, MissedHeld},
		{"held while also reporting devices", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held", Devices: devices(2)}, MissedHeld},
		{"held and kept for a later connection", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held", Kept: 1}, MissedHeld},
		{"held by the decision-rights gate without a device count", assistantwire.NotifyResult{OK: true, Held: true, Reason: assistantwire.PushHeldDecisionGate}, MissedHeld},
		{"kept", assistantwire.NotifyResult{OK: true, Kept: 1, Reason: MissedNoDevice, Devices: devices(0)}, MissedKept},
		{"filtered", assistantwire.NotifyResult{OK: true, Reason: MissedFiltered, Devices: devices(0)}, MissedFiltered},
		{"no device", assistantwire.NotifyResult{OK: true, Reason: MissedNoDevice, Devices: devices(0)}, MissedNoDevice},
		{"an old hub's filtered without a device count", assistantwire.NotifyResult{OK: true, Reason: MissedFiltered}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Missed(tc.res); got != tc.want {
				t.Fatalf("Missed = %q, want %q", got, tc.want)
			}
		})
	}
}

// The whole combination matrix: whatever its device or kept count says, a notice the hub deliberately suppressed is
// never an interruption, and Missed and SuppressesCopies agree on every combination.
func TestMissedSuppressionMatrix(t *testing.T) {
	ptr := func(n int) *int { return &n }
	devices := []struct {
		name string
		val  *int
	}{
		{"no device count", nil},
		{"zero devices", ptr(0)},
		{"two devices", ptr(2)},
	}
	reasons := []struct {
		name string
		val  string
	}{
		{"no reason", ""},
		{"muted", ReasonMuted},
		{"cooldown", ReasonNotifyCooldown},
		{"filtered", MissedFiltered},
		{"no_device", MissedNoDevice},
		{"held reason", "ln_p1_held"},
		{"decision gate", assistantwire.PushHeldDecisionGate},
	}
	for _, held := range []bool{false, true} {
		for _, d := range devices {
			for _, r := range reasons {
				for _, kept := range []int{0, 1} {
					res := assistantwire.NotifyResult{OK: true, Held: held, Reason: r.val, Devices: d.val, Kept: kept}
					name := fmt.Sprintf("held=%v/%s/%s/kept=%d", held, d.name, r.name, kept)
					t.Run(name, func(t *testing.T) {
						got := Missed(res)
						if SuppressesCopies(res) {
							// A suppressed notice never interrupted the owner, so it is always missed.
							if got == "" {
								t.Fatalf("Missed = %q, but SuppressesCopies is true: a suppressed notice counted as an interruption", got)
							}
							switch {
							case held:
								if got != MissedHeld {
									t.Fatalf("Missed = %q, want %q for a held notice", got, MissedHeld)
								}
							case r.val == ReasonMuted || r.val == ReasonNotifyCooldown:
								if got != r.val {
									t.Fatalf("Missed = %q, want the drop reason %q", got, r.val)
								}
							}
							return
						}
						// Not suppressed: a device that took it is never missed, and a hub with no device count is unknown.
						switch {
						case d.val != nil && *d.val > 0:
							if got != "" {
								t.Fatalf("Missed = %q, want %q when a device took it", got, "")
							}
						case d.val == nil:
							if got != "" {
								t.Fatalf("Missed = %q, want %q for a hub that reports no device count", got, "")
							}
						case kept > 0:
							if got != MissedKept {
								t.Fatalf("Missed = %q, want %q", got, MissedKept)
							}
						case r.val == MissedFiltered:
							if got != MissedFiltered {
								t.Fatalf("Missed = %q, want %q", got, MissedFiltered)
							}
						default:
							if got != MissedNoDevice {
								t.Fatalf("Missed = %q, want %q", got, MissedNoDevice)
							}
						}
					})
				}
			}
		}
	}
}

// The devices-only answer names each outcome, and a skipped copy is not mentioned at all.
func TestDevicesTextAndSkippedCopies(t *testing.T) {
	zero, one := 0, 1
	en := i18n.Lang("en")
	for _, tc := range []struct {
		name string
		res  assistantwire.NotifyResult
		key  string
	}{
		{"queued", assistantwire.NotifyResult{OK: true, Queued: true}, "assistant-notify.hub_away_notice"},
		{"muted", assistantwire.NotifyResult{OK: true, Reason: ReasonMuted}, "assistant-notify.muted_notice"},
		{"cooldown", assistantwire.NotifyResult{OK: true, Reason: ReasonNotifyCooldown}, "assistant-notify.cooldown_notice"},
		{"held by grading", assistantwire.NotifyResult{OK: true, Held: true, Reason: "ln_p1_held"}, "assistant-notify.ln_held_notice"},
		{"a hub that does not report devices", assistantwire.NotifyResult{OK: true}, "assistant-notify.dispatched_notice"},
		{"sent to one", assistantwire.NotifyResult{OK: true, Devices: &one}, "assistant-notify.sent_notice"},
		{"filtered", assistantwire.NotifyResult{OK: true, Reason: MissedFiltered, Devices: &zero}, "assistant-notify.filtered_notice"},
		{"no device", assistantwire.NotifyResult{OK: true, Reason: MissedNoDevice, Devices: &zero}, "assistant-notify.no_device_notice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := i18n.Args(nil)
			if tc.key == "assistant-notify.sent_notice" {
				args = i18n.Args{"count": 1}
			}
			if got, want := DevicesText(en, tc.res), i18n.T(en, tc.key, args); got != want {
				t.Fatalf("DevicesText = %q, want %q", got, want)
			}
		})
	}
	// A skipped copy (a hub without that channel) is left out, so the answer equals the devices-only one.
	skipped := []Copy{{Channel: "feishu", State: CopySkipped}}
	for _, res := range []assistantwire.NotifyResult{
		{OK: true, Devices: &one},
		{OK: true, Devices: &zero, Reason: MissedNoDevice},
	} {
		if got, want := AnswerText(en, res, skipped), DevicesText(en, res); got != want {
			t.Fatalf("AnswerText with a skipped copy = %q, want %q", got, want)
		}
	}
}

// The decision-rights gate has its own receipts: an unverified or reused quote says so, not the generic held copy.
func TestDecisionGateText(t *testing.T) {
	en := i18n.Lang("en")
	for _, reason := range []string{
		assistantwire.PushHeldDecisionGate,
		assistantwire.PushHeldDecisionGateQuoteUnverified,
		assistantwire.PushHeldDecisionGateQuoteUsed,
	} {
		res := assistantwire.NotifyResult{OK: true, Held: true, Reason: reason}
		if got, want := DevicesText(en, res), DecisionGateText(en, reason); got != want {
			t.Fatalf("%s: DevicesText = %q, want the gate copy %q", reason, got, want)
		}
	}
	if DecisionGateText(en, assistantwire.PushHeldDecisionGateQuoteUnverified) == DecisionGateText(en, assistantwire.PushHeldDecisionGate) {
		t.Fatal("an unverified quote reads like the generic gate")
	}
}

// What the answer says for each devices outcome once copies went out, in English and Chinese.
func TestAnswerTextWithCopies(t *testing.T) {
	devices := func(n int) *int { return &n }
	feishu := func(state string) Copy { return Copy{Channel: "feishu", State: state} }
	for _, c := range []struct {
		lang   i18n.Lang
		res    assistantwire.NotifyResult
		copies []Copy
		want   string
	}{
		{"en", assistantwire.NotifyResult{OK: true, Devices: devices(0), Reason: "no_device"}, []Copy{feishu(CopyPending)},
			"No phone, computer or browser took the push (0 devices). Copied to Feishu (delivery not confirmed)."},
		{"en", assistantwire.NotifyResult{OK: true, Devices: devices(0), Reason: "no_device"}, []Copy{feishu(CopySent)},
			"No phone, computer or browser took the push (0 devices). Copied to Feishu: delivered."},
		{"en", assistantwire.NotifyResult{OK: true, Devices: devices(2)}, []Copy{feishu(CopySent), {Channel: "examplechat", Name: "Example Chat", State: CopyFailed}},
			"Notification dispatched to 2 devices (delivery not yet confirmed). Copied to Feishu: delivered. The copy to Example Chat failed to send."},
		{"en", assistantwire.NotifyResult{OK: true, Devices: devices(0), Reason: "filtered"}, []Copy{feishu(CopyFailed)},
			"No device took the push (0 devices): every device that could has these notifications turned off. The copy to Feishu failed to send. The user was not alerted. Do not say the user was notified."},
		{"en", assistantwire.NotifyResult{OK: true}, []Copy{feishu(CopySent)}, "Notification dispatched (delivery not yet confirmed). Copied to Feishu: delivered."},
		{"en", assistantwire.NotifyResult{OK: true, Queued: true}, []Copy{feishu(CopySent)},
			"The hub is unreachable now: the push to the devices is kept and goes out once it is back. Copied to Feishu: delivered."},
		// Another language reads the same words from the message catalog: the parts are the translated ones, in order.
		{"zh-Hans", assistantwire.NotifyResult{OK: true, Devices: devices(0), Reason: "no_device"}, []Copy{feishu(CopyPending)},
			i18n.T("zh-Hans", "assistant-notify.then", i18n.Args{"first": i18n.T("zh-Hans", "assistant-notify.no_device_copied"),
				"second": i18n.T("zh-Hans", "assistant-notify.copy_pending", i18n.Args{"name": i18n.T("zh-Hans", "assistant-channels_runs.feishu")})})},
		{"zh-Hans", assistantwire.NotifyResult{OK: true, Devices: devices(0), Kept: 1, Reason: "no_device"}, []Copy{feishu(CopySent)},
			i18n.T("zh-Hans", "assistant-notify.then", i18n.Args{"first": i18n.T("zh-Hans", "assistant-notify.kept_copied", i18n.Args{"count": 1}),
				"second": i18n.T("zh-Hans", "assistant-notify.copy_sent", i18n.Args{"name": i18n.T("zh-Hans", "assistant-channels_runs.feishu")})})},
	} {
		if got := AnswerText(c.lang, c.res, c.copies); got != c.want {
			t.Errorf("%s %+v %+v:\n got %q\nwant %q", c.lang, c.res, c.copies, got, c.want)
		}
	}
}
