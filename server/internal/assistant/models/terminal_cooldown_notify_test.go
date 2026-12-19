package models

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A newly opened cooldown sends exactly one owner notification for the period; repeated classified failures that
// extend the same open period must not send another. The notification names the model, the sanitized reason and
// the term, and uses the assistant push kind.
func TestTerminalCooldownNotifyOncePerPeriod(t *testing.T) {
	f := newFakeHub().withMachine()
	f.hello.Locale = "en"
	s := newServiceOn(t, f, newMemStoreL3())
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s.terminalCooldown.Now = func() time.Time { return now }
	key := terminalCooldownKey{Provider: "launcher.notify", Model: "codex/gpt-6.1-sol"}
	err := classifiedCooldownError(t, 400, `{"error":{"message":"The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."}}`)

	s.recordTerminalOutcome(key, false, 0, err)
	s.recordTerminalOutcome(key, false, 0, err)
	s.recordTerminalOutcome(key, false, 0, err)

	pushes := f.Pushes()
	if len(pushes) != 1 {
		t.Fatalf("pushes = %d, want exactly 1 for one cooldown period: %+v", len(pushes), pushes)
	}
	n := pushes[0]
	if n.Kind != assistantwire.NotifyPush || n.Level != assistantwire.LevelP0 {
		t.Fatalf("notification = kind %q level %q, want %q/%q", n.Kind, n.Level, assistantwire.NotifyPush, assistantwire.LevelP0)
	}
	if n.GateClass != assistantwire.PushGateUrgent {
		t.Fatalf("gate class = %q, want %q (must not be held as a P1 under push grading)", n.GateClass, assistantwire.PushGateUrgent)
	}
	if n.Title == "" || n.Body == "" {
		t.Fatal("notification must carry localized title and body")
	}
	if !strings.Contains(n.Body, "gpt-6.1-sol") || !strings.Contains(n.Body, "15 min") {
		t.Fatalf("body must name the model and cooldown term, got %q", n.Body)
	}
	if n.ID == "" || n.RelatedKey == "" {
		t.Fatal("notification must have a stable id and related key")
	}

	// After the term elapses, the single half-open probe succeeds and closes the period; the next distinct trip is
	// a new period and notifies once more.
	now = now.Add(ModelTerminalCooldownDefault + time.Second)
	decision, token := s.terminalCooldown.Acquire(key)
	if decision != PurposeRouteProbe {
		t.Fatalf("expired acquire = %v, want probe", decision)
	}
	s.terminalCooldown.RecordProbe(key, token, true)
	s.recordTerminalOutcome(key, false, 0, err)
	if got := len(f.Pushes()); got != 2 {
		t.Fatalf("pushes after a new period = %d, want 2", got)
	}
}

// notify=false keeps the cooldown behavior but suppresses the reminder entirely.
func TestTerminalCooldownNotifyDisabled(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3())
	s.terminalCfgMu.Lock()
	s.terminalCfg = terminalCooldownConfig{Duration: 15 * time.Minute, Enabled: true, Match: terminalCooldownMatchStrict, Notify: false}
	s.terminalCfgAt = time.Now()
	s.terminalCfgMu.Unlock()
	key := terminalCooldownKey{Provider: "launcher.notify-off", Model: "m"}
	err := classifiedCooldownError(t, 404, `{"error":{"code":"model_not_found","message":"x"}}`)

	s.recordTerminalOutcome(key, false, 0, err)
	if !s.terminalCooldown.CoolingDown(key) {
		t.Fatal("notify=false must still trip the cooldown")
	}
	if pushes := f.Pushes(); len(pushes) != 0 {
		t.Fatalf("notify=false must not push, got %d", len(pushes))
	}
}

// enabled=false prevents both the trip and the notification, even for a strong wording error.
func TestTerminalCooldownSwitchOffNoTripNoNotify(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3())
	s.terminalCfgMu.Lock()
	s.terminalCfg = terminalCooldownConfig{Duration: ModelTerminalCooldownDefault, Enabled: false, Match: terminalCooldownMatchStrict, Notify: true}
	s.terminalCfgAt = time.Now()
	s.terminalCfgMu.Unlock()
	s.terminalCooldown.SetEnabled(false)
	key := terminalCooldownKey{Provider: "launcher.off", Model: "m"}
	err := classifiedCooldownError(t, 404, `{"error":{"message":"model m does not exist"}}`)

	s.recordTerminalOutcome(key, false, 0, err)
	if s.terminalCooldown.CoolingDown(key) {
		t.Fatal("enabled=false must not open the cooldown")
	}
	if pushes := f.Pushes(); len(pushes) != 0 {
		t.Fatalf("enabled=false must not notify, got %d", len(pushes))
	}
}
