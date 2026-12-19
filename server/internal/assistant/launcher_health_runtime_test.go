//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/proto"
)

// A runtime's launcher as a node lists it (node/runtimes_registry.go: the source is the runtime's id): agy, which can
// run the main chat.
var agyRuntimeLauncher = proto.Launcher{Name: "agy", Source: "antigravity", Agent: "agy", Assistant: true}

const agyRouteError = `API Error: 400 no account match for model example-model`

// The main chat's "Test" (readiness ?probe=1) on a launcher whose health record fails (#10369): one timeout leaves the
// record (the round's rule), another failure refreshes it, so it says the launcher fails now; a pass clears it, and the
// setup card with it, on that same answer and on the next read without a probe.
func TestReadinessProbeRefreshesTheMainChatsHealthRecord(t *testing.T) {
	f, s, _ := readyMachine(t)
	f.mu.Lock()
	f.launcherList = []proto.Launcher{agyRuntimeLauncher}
	f.mu.Unlock()
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy"})
	ctx := context.Background()
	s.models().RecordHealth(ctx, "server", "agy", models.HealthResult{Err: agyRouteError, Source: models.HealthSourceStart, At: time.Now().Add(-45 * time.Minute)})
	if r := getReadiness(t, s, "", "en"); r.Mode != readiness.ReadinessSetup || readinessStep(t, r, readiness.StepModel).Code != proto.TurnErrorModelRoute {
		t.Fatalf("before: %+v", r)
	}

	old := *readiness.ProbeReuseWindow()
	*readiness.ProbeReuseWindow() = 0
	t.Cleanup(func() { *readiness.ProbeReuseWindow() = old })
	f.mu.Lock()
	f.checks = map[string]proto.LauncherCheck{"server/agy": {Agent: "agy", Error: "context deadline exceeded"}}
	f.mu.Unlock()
	getReadiness(t, s, "probe=1", "en")
	if h := healthState(s, "server", "agy"); h.Fails != 1 || h.Kind != models.ErrKindModelRoute || h.Source != models.HealthSourceStart {
		t.Fatalf("one timeout should leave the record as it was: %+v", h)
	}

	f.mu.Lock()
	f.checks = map[string]proto.LauncherCheck{"server/agy": {Agent: "agy", Error: agyRouteError}}
	f.mu.Unlock()
	if r := getReadiness(t, s, "probe=1", "en"); r.Probe == nil || r.Probe.OK || r.Mode != readiness.ReadinessSetup {
		t.Fatalf("failing test: %+v", r)
	}
	if h := healthState(s, "server", "agy"); !h.Unusable() || h.Fails != 2 || h.Source != models.HealthSourceCheck || time.Since(h.CheckedAt) > time.Minute {
		t.Fatalf("a failing test should say the launcher fails now: %+v", h)
	}

	f.mu.Lock()
	f.checks = nil
	f.mu.Unlock()
	r := getReadiness(t, s, "probe=1", "en")
	if r.Probe == nil || !r.Probe.OK || r.Mode != readiness.ReadinessFull || readinessStep(t, r, readiness.StepModel).State != readiness.StepOK {
		t.Fatalf("passing test: %+v", r)
	}
	if h := healthState(s, "server", "agy"); h.State != models.HealthOK || h.Fails != 0 {
		t.Fatalf("a passing test should clear the record: %+v", h)
	}
	if r := getReadiness(t, s, "", "en"); r.Mode != readiness.ReadinessFull {
		t.Fatalf("after: %+v", r)
	}
}

// A test of a launcher with no health record keeps none, and a failing one never starts a record (Test's rule).
func TestReadinessProbeKeepsNoNewHealthRecord(t *testing.T) {
	f, s, _ := readyMachine(t)
	f.mu.Lock()
	f.checks = map[string]proto.LauncherCheck{"server/claude": {Error: agyRouteError}}
	f.mu.Unlock()
	getReadiness(t, s, "probe=1", "")
	if r, ok := s.models().LauncherHealth(context.Background(), "server", "claude"); ok {
		t.Fatalf("a failing test started a record: %+v", r)
	}
}
