package models

import (
	"testing"
	"time"
)

// Through recordTerminalOutcome (the real call-result hook), the default strict mode opens the book only for the
// strong model-unavailable wording: the reported false positive "model output was invalid" must not stop the model,
// while the exact incident wording and machine codes still trip. Broad mode restores the shipped behavior.
func TestTerminalCooldownRecordOutcomeStrictTable(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		match string
		trip  bool
	}{
		{
			name:  "strict rejects output-invalid false positive",
			body:  `{"error":{"message":"model output was invalid"}}`,
			match: terminalCooldownMatchStrict,
			trip:  false,
		},
		{
			name:  "strict trips exact codex unsupported wording",
			body:  `{"error":{"message":"Codex: The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."}}`,
			match: terminalCooldownMatchStrict,
			trip:  true,
		},
		{
			name:  "strict trips model_not_found code",
			body:  `{"error":{"code":"model_not_found","message":"request rejected"}}`,
			match: terminalCooldownMatchStrict,
			trip:  true,
		},
		{
			name:  "strict trips key authorization wording",
			body:  `{"error":{"message":"model example-model is not available to this key"}}`,
			match: terminalCooldownMatchStrict,
			trip:  true,
		},
		{
			name:  "broad keeps the output-invalid classification as a trip",
			body:  `{"error":{"message":"model output was invalid"}}`,
			match: terminalCooldownMatchBroad,
			trip:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newServiceOn(t, f, newMemStoreL3())
			now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
			s.terminalCooldown.Now = func() time.Time { return now }
			s.terminalCfgMu.Lock()
			s.terminalCfg = terminalCooldownConfig{Duration: 15 * time.Minute, Enabled: true, Match: tc.match, Notify: false}
			// The config TTL is wall-clock based: pin the cache timestamp to now, not the book's fixed clock, so a
			// run later than the fixed instant does not expire the pinned mode and fall back to strict.
			s.terminalCfgAt = time.Now()
			s.terminalCfgMu.Unlock()
			s.terminalCooldown.SetEnabled(true)

			key := terminalCooldownKey{Provider: "launcher.trigger", Model: "m"}
			err := classifiedCooldownError(t, 400, tc.body)
			s.recordTerminalOutcome(key, false, 0, err)
			if got := s.terminalCooldown.CoolingDown(key); got != tc.trip {
				t.Fatalf("CoolingDown = %v, want trip=%v (match=%s)", got, tc.trip, tc.match)
			}
		})
	}
}

// A half-open probe failure is recorded without re-running the strict gate: the probe already passed the gate when
// it was admitted, and RecordProbe re-opens the book for another term regardless of wording.
func TestTerminalCooldownProbeFailureReopensWithoutRegate(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3())
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	s.terminalCooldown.Now = func() time.Time { return now }
	s.terminalCooldown.Cooldown = time.Minute
	s.terminalCfgMu.Lock()
	s.terminalCfg = terminalCooldownConfig{Duration: time.Minute, Enabled: true, Match: terminalCooldownMatchStrict, Notify: false}
	s.terminalCfgAt = time.Now()
	s.terminalCfgMu.Unlock()

	key := terminalCooldownKey{Provider: "p", Model: "m"}
	// A direct Trip (as the strong first failure did) opens the period.
	if !s.terminalCooldown.Trip(key) {
		t.Fatal("first trip must start a period")
	}
	now = now.Add(time.Minute + time.Second)
	d, tok := s.terminalCooldown.Acquire(key)
	if d != PurposeRouteProbe {
		t.Fatalf("acquire = %v, want probe", d)
	}
	// The probe comes back with any model-unavailable answer; RecordProbe(false) reopens.
	s.recordTerminalOutcome(key, true, tok, classifiedCooldownError(t, 400, `{"error":{"message":"model output was invalid"}}`))
	if !s.terminalCooldown.CoolingDown(key) {
		t.Fatal("failed probe must reopen the cooldown even under strict wording")
	}
}
