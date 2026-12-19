//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownconfig"
	"github.com/nwverse/persona/server/internal/assistant/privacy"
)

// infoTagExitBudget resolves the manager.json override carried by the hello, falling back to the mutable package
// budget (the built-in default tests compress). Out-of-range or absent values keep the fallback.
func TestInfoTagExitBudgetResolution(t *testing.T) {
	ctx := context.Background()
	orig := infoTagExitTimeout
	t.Cleanup(func() { infoTagExitTimeout = orig })
	infoTagExitTimeout = defaultInfoTagExitTimeout

	if got := (&Service{}).infoTagExitBudget(ctx); got != defaultInfoTagExitTimeout {
		t.Fatalf("nil hub budget = %s, want default %s", got, defaultInfoTagExitTimeout)
	}

	f := newFakeHub()
	s := &Service{hub: f}
	const maxSeconds = ownconfig.InfoTagExitTimeoutMaxSeconds
	for _, tc := range []struct {
		seconds *int
		want    time.Duration
	}{
		{nil, defaultInfoTagExitTimeout}, {ptr(12), 12 * time.Second},
		{ptr(0), defaultInfoTagExitTimeout}, {ptr(-1), defaultInfoTagExitTimeout},
		{ptr(ownconfig.InfoTagExitTimeoutMinSeconds - 1), defaultInfoTagExitTimeout},
		{ptr(maxSeconds + 1), defaultInfoTagExitTimeout}, {ptr(maxSeconds), time.Duration(maxSeconds) * time.Second},
	} {
		f.setHello(func(h *Hello) { h.Assistant.InfoTagExitTimeoutSeconds = tc.seconds })
		if got := s.infoTagExitBudget(ctx); got != tc.want {
			t.Fatalf("budget = %s, want %s", got, tc.want)
		}
	}
}

// The built-in default is unchanged at 3s: shipping the knob must not alter behavior unless manager.json sets it.
// It also stays under ai.MinNormalTimeoutBudget so a default-budget deadline is still logged timeout_fallback and
// exempt from failure/circuit accounting.
func TestDefaultInfoTagExitTimeoutStaysThreeSeconds(t *testing.T) {
	if defaultInfoTagExitTimeout != 3*time.Second || infoTagExitTimeout != 3*time.Second {
		t.Fatalf("default must stay 3s for a zero-behavior-change rollout, got const=%s var=%s", defaultInfoTagExitTimeout, infoTagExitTimeout)
	}
	if defaultInfoTagExitTimeout >= ai.MinNormalTimeoutBudget {
		t.Fatalf("default %s must be < %s to keep timeout_fallback accounting", defaultInfoTagExitTimeout, ai.MinNormalTimeoutBudget)
	}
}

// A slow fake model: a compressed package budget times out, while the hello's manager.json override extends the
// budget enough for the same call to tag successfully. This pins the config wiring end to end.
func TestInfoTagExitBudgetConfigChangesOutcome(t *testing.T) {
	orig := infoTagExitTimeout
	t.Cleanup(func() { infoTagExitTimeout = orig })
	infoTagExitTimeout = 80 * time.Millisecond

	for _, tc := range []struct {
		name    string
		seconds *int
		want    privacy.Tag
	}{
		{"compressed default times out", nil, privacy.TagTimedOut()},
		{"hello override lets it complete", ptr(1), privacy.TagTagged()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := infoUseService(t)
			f.mu.Lock()
			f.infoTagModelDelay = 250 * time.Millisecond
			f.hello.Assistant.InfoTagExitTimeoutSeconds = tc.seconds
			f.mu.Unlock()
			_, tag := s.exitUseTagged(t.Context(), tc.name, "qa-plain-1", "qa-plain")
			if tag != tc.want {
				t.Fatalf("tag = %v, want %v", tag, tc.want)
			}
		})
	}
}
