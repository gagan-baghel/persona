package models

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Terminal model-unavailable cooldown (#31977).
//
// A deterministic "the selected model is not supported for this account/key" answer (ai.FailureModelUnavailable,
// e.g. a free ChatGPT account routed to codex/gpt-6.1-sol) is a terminal fact about one (provider, model) pair:
// retrying it will not help, and every purpose sharing that pair (info.tag, inbox.triage, capture.sort, …) must
// stop spending requests on it. The pair is therefore cooled down across purposes, unlike PurposeHealthBook which
// tracks one purpose's error-rate window.
//
// State machine mirrors the purpose circuit: closed serves normally; the first terminal failure opens a cooldown;
// while open every acquire routes to a caller-configured fallback or fails fast; once the cooldown elapses exactly
// one half-open probe is admitted, whose success closes the book and whose failure re-opens it for another term.
const (
	// ModelTerminalCooldownKey is the hub setting (JSON object {"cooldown":"15m"}) overriding the default term.
	ModelTerminalCooldownKey = "assistant.model_terminal_cooldown"
	// ModelTerminalCooldownDefault is the cooldown after a deterministic model-unavailable answer.
	ModelTerminalCooldownDefault = 15 * time.Minute
	modelTerminalCooldownMin     = time.Minute
	modelTerminalCooldownMax     = 2 * time.Hour
	// modelTerminalCooldownEnv is an operator override (Go duration), highest precedence.
	modelTerminalCooldownEnv = "PERSONA_MODEL_TERMINAL_COOLDOWN"
	// modelTerminalConfigTTL bounds how often the stored setting is read.
	modelTerminalConfigTTL = 30 * time.Second
)

// terminalCooldownKey is the model/account channel the terminal fact belongs to, independent of purpose.
type terminalCooldownKey struct {
	Provider string
	Model    string
}

type terminalCooldownEntry struct {
	state        assistantwire.PurposeCircuitState
	openedAt     time.Time
	openUntil    time.Time
	probing      bool
	probeStarted time.Time
	probeSeq     uint64
	failures     int
	lastFailedAt time.Time
}

// terminalCooldownBook is the in-memory (provider, model) terminal-failure cooldown. Its zero value is ready.
type terminalCooldownBook struct {
	mu      sync.Mutex
	entries map[terminalCooldownKey]*terminalCooldownEntry
	// Now is the clock; tests inject a fixed/advancing clock.
	Now func() time.Time
	// Cooldown overrides the default term when positive (tests and the resolved setting).
	Cooldown time.Duration
	// ProbeTimeout bounds an in-flight half-open probe before another may be admitted.
	ProbeTimeout time.Duration
	// disabled gates both new trips and the routing decision. The zero value means enabled so a bare book keeps
	// the shipped behavior; SetEnabled(false) drops open entries so turning the switch off releases cooling pairs at
	// once.
	disabled bool
}

func (b *terminalCooldownBook) clock() time.Time {
	if b.Now != nil {
		return b.Now().UTC()
	}
	return time.Now().UTC()
}

func (b *terminalCooldownBook) term() time.Duration {
	if b.Cooldown > 0 {
		return b.Cooldown
	}
	return ModelTerminalCooldownDefault
}

// SetCooldown updates the active term under the book lock (config refresh).
func (b *terminalCooldownBook) SetCooldown(d time.Duration) {
	b.mu.Lock()
	b.Cooldown = d
	b.mu.Unlock()
}

// Configure applies the resolved term and gate in one critical section. Disabling drops every open entry so pairs
// already cooling down are served again immediately rather than waiting for their term; enabling starts with an
// empty book.
func (b *terminalCooldownBook) Configure(d time.Duration, enabled bool) {
	b.mu.Lock()
	b.Cooldown = d
	b.disabled = !enabled
	if !enabled {
		b.entries = nil
	}
	b.mu.Unlock()
}

// SetEnabled switches the gate. Disabling drops every open entry so pairs already cooling down are served again
// immediately rather than waiting for their term; enabling starts with an empty book.
func (b *terminalCooldownBook) SetEnabled(on bool) {
	b.mu.Lock()
	b.disabled = !on
	if !on {
		b.entries = nil
	}
	b.mu.Unlock()
}

// Enabled reports whether trips and routing gates are active.
func (b *terminalCooldownBook) Enabled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.disabled
}

func (b *terminalCooldownBook) probeLimit() time.Duration {
	if b.ProbeTimeout > 0 {
		return b.ProbeTimeout
	}
	return purposeCircuitProbeTimeout
}

func (b *terminalCooldownBook) entryLocked(key terminalCooldownKey) *terminalCooldownEntry {
	e := b.entries[key]
	if e == nil {
		if b.entries == nil {
			b.entries = map[terminalCooldownKey]*terminalCooldownEntry{}
		}
		e = &terminalCooldownEntry{state: assistantwire.PurposeCircuitClosed}
		b.entries[key] = e
	}
	return e
}

// Acquire decides the route for one call on key: purposeRoutePrimary (send), PurposeRouteProbe (the single
// half-open recovery probe) or purposeRouteFallback (cooling down: use a fallback or fail fast).
func (b *terminalCooldownBook) Acquire(key terminalCooldownKey) (int, uint64) {
	if key.Provider == "" || key.Model == "" {
		return purposeRoutePrimary, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.disabled {
		return purposeRoutePrimary, 0
	}
	e := b.entryLocked(key)
	now := b.clock()
	switch e.state {
	case assistantwire.PurposeCircuitOpen:
		if now.Before(e.openUntil) {
			return purposeRouteFallback, 0
		}
		e.state = assistantwire.PurposeCircuitHalfOpen
		e.probing = true
		e.probeStarted = now
		e.probeSeq++
		return PurposeRouteProbe, e.probeSeq
	case assistantwire.PurposeCircuitHalfOpen:
		if !e.probing || (!e.probeStarted.IsZero() && now.Sub(e.probeStarted) >= b.probeLimit()) {
			e.probing = true
			e.probeStarted = now
			e.probeSeq++
			return PurposeRouteProbe, e.probeSeq
		}
		return purposeRouteFallback, 0
	default:
		return purposeRoutePrimary, 0
	}
}

// Trip opens the cooldown for key from a deterministic model-unavailable failure. A repeated terminal failure
// while already open extends the term from now; a half-open probe failure re-opens for another term. It reports
// whether this trip starts a new cooldown period (a closed/half-open entry transitioning to open), which is the one
// moment that owes the owner a reminder; repeated trips inside the same open period return false.
func (b *terminalCooldownBook) Trip(key terminalCooldownKey) bool {
	if key.Provider == "" || key.Model == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.disabled {
		return false
	}
	e := b.entryLocked(key)
	now := b.clock()
	newPeriod := e.state != assistantwire.PurposeCircuitOpen
	e.failures++
	e.lastFailedAt = now
	e.state = assistantwire.PurposeCircuitOpen
	e.openedAt = now
	e.openUntil = now.Add(b.term())
	e.probing = false
	e.probeStarted = time.Time{}
	return newPeriod
}

// RecordProbe observes the single half-open probe: success closes the book and resets the streak; failure re-opens.
// A stale token (a probe superseded by timeout) is ignored.
func (b *terminalCooldownBook) RecordProbe(key terminalCooldownKey, token uint64, success bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[key]
	if e == nil || !e.probing || (token != 0 && e.probeSeq != token) {
		return
	}
	now := b.clock()
	e.probing = false
	e.probeStarted = time.Time{}
	if success {
		e.state = assistantwire.PurposeCircuitClosed
		e.openUntil = time.Time{}
		e.failures = 0
		return
	}
	e.state = assistantwire.PurposeCircuitOpen
	e.openedAt = now
	e.openUntil = now.Add(b.term())
}

// ReleaseProbe clears an in-flight probe that never reached the upstream (local pause, cancellation, panic), so the
// next acquire can probe again immediately. A matching token is required.
func (b *terminalCooldownBook) ReleaseProbe(key terminalCooldownKey, token uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[key]
	if e == nil || !e.probing || (token != 0 && e.probeSeq != token) {
		return
	}
	e.probing = false
	e.probeStarted = time.Time{}
	if e.state == assistantwire.PurposeCircuitHalfOpen {
		e.state = assistantwire.PurposeCircuitOpen
	}
}

// DeferProbeUntil releases an in-flight probe that cannot run (local ai.Held pause, offline via machine) and re-arms
// the open term until at least until (or a fresh full term when zero), preventing a tight probe loop.
func (b *terminalCooldownBook) DeferProbeUntil(key terminalCooldownKey, token uint64, until time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[key]
	if e == nil || !e.probing || (token != 0 && e.probeSeq != token) {
		return
	}
	now := b.clock()
	e.probing = false
	e.probeStarted = time.Time{}
	e.state = assistantwire.PurposeCircuitOpen
	next := until.UTC()
	if next.IsZero() || !next.After(now) {
		next = now.Add(b.term())
	}
	if next.After(e.openUntil) {
		e.openUntil = next
	}
}

// CoolingDown reports whether key is open and its term has not elapsed (the caller must skip the call). Half-open
// with an in-flight probe also counts as cooling down.
func (b *terminalCooldownBook) CoolingDown(key terminalCooldownKey) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.disabled {
		return false
	}
	e := b.entries[key]
	if e == nil || e.state == assistantwire.PurposeCircuitClosed {
		return false
	}
	now := b.clock()
	switch e.state {
	case assistantwire.PurposeCircuitOpen:
		return now.Before(e.openUntil)
	case assistantwire.PurposeCircuitHalfOpen:
		return e.probing && (e.probeStarted.IsZero() || now.Sub(e.probeStarted) < b.probeLimit())
	default:
		return false
	}
}

// ActiveKeys reports the keys currently in the open/half-open state, for diagnostics and tests.
func (b *terminalCooldownBook) ActiveKeys() []terminalCooldownKey {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]terminalCooldownKey, 0, len(b.entries))
	for k, e := range b.entries {
		if e.state != assistantwire.PurposeCircuitClosed {
			out = append(out, k)
		}
	}
	return out
}

// parseTerminalCooldown parses a Go duration with sane bounds. Empty/invalid values fall back to the default; an
// operator override is clamped to [min, max] so a typo cannot disable the protection or freeze it for a day.
func parseTerminalCooldown(text string) time.Duration {
	text = strings.TrimSpace(text)
	if text == "" {
		return ModelTerminalCooldownDefault
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return ModelTerminalCooldownDefault
	}
	if d < modelTerminalCooldownMin {
		return modelTerminalCooldownMin
	}
	if d > modelTerminalCooldownMax {
		return modelTerminalCooldownMax
	}
	return d
}

// terminalCooldownFromEnv reads the operator override; zero when unset, so the stored setting/default wins. An
// invalid value is ignored (the parse helper otherwise falls back to the default, which must not masquerade as an
// explicit override).
func terminalCooldownFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv(modelTerminalCooldownEnv))
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0
	}
	if d < modelTerminalCooldownMin {
		d = modelTerminalCooldownMin
	}
	if d > modelTerminalCooldownMax {
		d = modelTerminalCooldownMax
	}
	return d
}
