package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func saturatedManagerReport() assistantwire.HealthDeepReport {
	return assistantwire.HealthDeepReport{
		OK:          false,
		DBReachable: true,
		Pools: []assistantwire.PoolStatView{
			{Role: "fg", Application: "persona-manager:fg", MaxConns: 12, Total: 12, Acquired: 12, Idle: 0, Waiting: 5, Saturated: true},
			{Role: "bg", Application: "persona-manager:bg", MaxConns: 6, Total: 2, Acquired: 0, Idle: 2, Waiting: 0, Saturated: false},
			{Role: "ctl", Application: "persona-manager:ctl", MaxConns: 2, Total: 1, Acquired: 0, Idle: 1, Waiting: 0, Saturated: false},
		},
		AgedIdleInTx:                  2,
		DBPoolReentrantAcquireTotal:   1,
		DBPoolSaturatedTotal:          4,
		DBLockWaiting:                 1,
		DBLockNotAvailableTotal:       2,
		ExtensionLeaseRenewAgeSeconds: 120.5,
		Timestamp:                     time.Now().UTC(),
	}
}

func healthyManagerReport() assistantwire.HealthDeepReport {
	return assistantwire.HealthDeepReport{
		OK:          true,
		DBReachable: true,
		Pools: []assistantwire.PoolStatView{
			{Role: "fg", Application: "persona-manager:fg", MaxConns: 12, Total: 4, Acquired: 1, Idle: 3, Waiting: 0, Saturated: false},
			{Role: "bg", Application: "persona-manager:bg", MaxConns: 6, Total: 2, Acquired: 0, Idle: 2, Waiting: 0, Saturated: false},
			{Role: "ctl", Application: "persona-manager:ctl", MaxConns: 2, Total: 1, Acquired: 0, Idle: 1, Waiting: 0, Saturated: false},
		},
		AgedIdleInTx:                  0,
		DBPoolReentrantAcquireTotal:   0,
		DBPoolSaturatedTotal:          0,
		ExtensionLeaseRenewAgeSeconds: 45.0,
		Timestamp:                     time.Now().UTC(),
	}
}

// TestHealthEndpointsAndFourThresholdCircuit verifies:
//   - /api/v1/health stays pure in-memory 200 regardless of saturation or PG outage
//   - /api/v1/ready flips 503 after threshold 2 (20s) when manager :fg is saturated
//   - /api/v1/health/deep exposes :fg/:bg/:ctl pools, aged_idle_in_tx, db_pool_reentrant_acquire_total,
//     and extension_lease_renew_age_seconds
//   - threshold 3 captures a goroutine stack dump
//   - threshold 4 suppresses auto-restart by default, and restarts once when PERSONA_SELF_HEAL_AUTO_RESTART=1
//   - hysteresis recovers /ready back to 200 after RecoverSamples consecutive healthy samples.
func TestHealthEndpointsAndFourThresholdCircuit(t *testing.T) {
	h := newTestHub(t)

	var (
		dumpCount    atomic.Int32
		lastDump     atomic.Value
		restartCount atomic.Int32
		autoOn       atomic.Bool
		saturated    atomic.Bool
	)
	saturated.Store(true)

	h.healthMon.probeHubPG = func(context.Context) (bool, string) { return true, "" }
	h.healthMon.probeManager = func(context.Context) (assistantwire.HealthDeepReport, bool, error) {
		if saturated.Load() {
			return saturatedManagerReport(), true, nil
		}
		return healthyManagerReport(), true, nil
	}
	h.healthMon.circuit = newHealthCircuit(
		defaultHealthCircuitConfig(),
		func() bool { return autoOn.Load() },
		func(stack string) {
			dumpCount.Add(1)
			lastDump.Store(stack)
		},
		func() bool {
			restartCount.Add(1)
			return true
		},
		func(string, ...any) {},
	)

	t0 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	evalAt := func(offset time.Duration, sat bool) healthCircuitState {
		return h.healthMon.circuit.Evaluate(healthSample{
			Now:              t0.Add(offset),
			HubPGReachable:   true,
			ManagerConnected: true,
			ManagerSaturated: sat,
			Reason:           "manager_fg_pool_saturated",
		})
	}

	// Default kill switch must be OFF.
	if selfHealAutoRestartEnabled() {
		t.Fatalf("expected %s to default to false", EnvSelfHealAutoRestart)
	}

	// Start unhealthy episode at t+0s; at t+10s threshold-1 warn fires, /ready still 200 (hysteresis).
	evalAt(0, true)
	st1 := evalAt(10*time.Second, true)
	if !st1.Ready || st1.Stage != "warn" {
		t.Fatalf("t+10s state = %+v, want ready=true stage=warn", st1)
	}

	// At t+20s threshold-2 trips readiness -> /api/v1/ready returns 503, /api/v1/health stays 200.
	st2 := evalAt(20*time.Second, true)
	if st2.Ready || st2.Stage != "not_ready" {
		t.Fatalf("t+20s state = %+v, want ready=false stage=not_ready", st2)
	}

	// Verify HTTP /api/v1/health stays 200, /api/v1/ready returns 503, and /api/v1/health/deep exposes all telemetry.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqHealth.RemoteAddr = "127.0.0.1:12345"
	recHealth := httptest.NewRecorder()
	h.health(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("/api/v1/health status = %d, want 200", recHealth.Code)
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil)
	reqReady.RemoteAddr = "127.0.0.1:12345"
	recReady := httptest.NewRecorder()
	h.ready(recReady, reqReady)
	if recReady.Code != http.StatusServiceUnavailable {
		t.Fatalf("/api/v1/ready status = %d, want 503", recReady.Code)
	}

	reqDeep := httptest.NewRequest(http.MethodGet, "/api/v1/health/deep", nil)
	reqDeep.RemoteAddr = "127.0.0.1:12345"
	recDeep := httptest.NewRecorder()
	h.healthDeep(recDeep, reqDeep)
	if recDeep.Code != http.StatusServiceUnavailable {
		t.Fatalf("/api/v1/health/deep status = %d, want 503 when not ready", recDeep.Code)
	}
	var deep healthDeepResponse
	if err := json.Unmarshal(recDeep.Body.Bytes(), &deep); err != nil {
		t.Fatalf("decode /api/v1/health/deep: %v", err)
	}
	if deep.Ready || deep.Manager == nil || len(deep.Manager.Pools) != 3 {
		t.Fatalf("unexpected /api/v1/health/deep payload: %+v", deep)
	}
	if deep.AgedIdleInTx != 2 || deep.DBPoolReentrantAcquireTotal != 1 || deep.ExtensionLeaseRenewAgeSeconds < 120 {
		t.Fatalf("missing deep metrics: aged=%d reentrant=%d leaseAge=%v",
			deep.AgedIdleInTx, deep.DBPoolReentrantAcquireTotal, deep.ExtensionLeaseRenewAgeSeconds)
	}
	if deep.DBLockWaiting != 1 || deep.DBLockNotAvailableTotal != 2 {
		t.Fatalf("missing lock metrics: waiting=%d not_available=%d", deep.DBLockWaiting, deep.DBLockNotAvailableTotal)
	}

	// At t+40s threshold-3 captures a goroutine stack dump.
	st3 := evalAt(40*time.Second, true)
	if st3.Stage != "stack_dump" || dumpCount.Load() != 1 {
		t.Fatalf("t+40s state = %+v dumpCount=%d, want stage=stack_dump dumpCount=1", st3, dumpCount.Load())
	}
	if gotStack, _ := lastDump.Load().(string); !strings.Contains(gotStack, "goroutine") {
		t.Fatalf("expected goroutine stack dump, got %q", gotStack)
	}

	// At t+60s with auto-restart OFF (default), threshold-4 suppresses restart.
	st4Off := evalAt(60*time.Second, true)
	if st4Off.Stage != "self_heal" || restartCount.Load() != 0 || st4Off.RestartsSuppressed == 0 {
		t.Fatalf("t+60s (auto-restart off) state = %+v restarts=%d", st4Off, restartCount.Load())
	}

	// Enable auto-restart: threshold-4 triggers exactly one restart, then cooldown prevents a second.
	autoOn.Store(true)
	st4On := evalAt(65*time.Second, true)
	if restartCount.Load() != 1 || st4On.Restarts != 1 {
		t.Fatalf("t+65s (auto-restart on) restarts=%d state=%+v, want 1", restartCount.Load(), st4On)
	}
	// Another full 60s unhealthy episode within the 5m cooldown must NOT trigger a second restart.
	evalAt(70*time.Second, true)
	evalAt(140*time.Second, true)
	if restartCount.Load() != 1 {
		t.Fatalf("cooldown violated: restarts=%d, want 1", restartCount.Load())
	}

	// Hysteresis recovery: 1 healthy sample keeps ready=false; 2nd consecutive healthy sample flips ready=true.
	saturated.Store(false)
	rec1 := evalAt(150*time.Second, false)
	if rec1.Ready {
		t.Fatalf("expected hysteresis to hold ready=false after 1 healthy sample, got %+v", rec1)
	}
	rec2 := evalAt(155*time.Second, false)
	if !rec2.Ready || rec2.Stage != "healthy" {
		t.Fatalf("expected recovery after 2 healthy samples, got %+v", rec2)
	}

	recReady2 := httptest.NewRecorder()
	h.ready(recReady2, reqReady)
	if recReady2.Code != http.StatusOK {
		t.Fatalf("/api/v1/ready after recovery = %d, want 200", recReady2.Code)
	}
}

// TestHealthCircuitPostgresOutageNeverTriggersRestartStorm proves that when Postgres is down or
// unreachable from the hub, /api/v1/ready flips 503, /api/v1/health stays 200, and self-heal
// NEVER restarts the child manager even with PERSONA_SELF_HEAL_AUTO_RESTART=1 enabled.
func TestHealthCircuitPostgresOutageNeverTriggersRestartStorm(t *testing.T) {
	t.Setenv(EnvSelfHealAutoRestart, "1")
	h := newTestHub(t)

	var dumpCount, restartCount atomic.Int32
	h.healthMon.probeHubPG = func(context.Context) (bool, string) { return false, "connection refused" }
	h.healthMon.probeManager = func(context.Context) (assistantwire.HealthDeepReport, bool, error) {
		return assistantwire.HealthDeepReport{OK: false, DBReachable: false, DBError: assistantwire.HealthDBUnreachable,
			DBErrorMessage: "connection refused"}, true, nil
	}
	h.healthMon.circuit = newHealthCircuit(
		defaultHealthCircuitConfig(),
		selfHealAutoRestartEnabled,
		func(string) { dumpCount.Add(1) },
		func() bool { restartCount.Add(1); return true },
		func(string, ...any) {},
	)

	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	// Simulate 10 full minutes of PG outage with auto-restart ON.
	for step := 0; step <= 120; step++ {
		st := h.healthMon.circuit.Evaluate(healthSample{
			Now:              t0.Add(time.Duration(step) * 5 * time.Second),
			HubPGReachable:   false,
			ManagerConnected: true,
			ManagerSaturated: true,
			Reason:           "postgres_unreachable",
		})
		if st.Ready || st.Stage != "postgres_unreachable" {
			t.Fatalf("step %d: state=%+v, want ready=false stage=postgres_unreachable", step, st)
		}
	}
	if restartCount.Load() != 0 {
		t.Fatalf("PG outage triggered %d child manager restarts (restart storm!), want 0", restartCount.Load())
	}
	if dumpCount.Load() != 0 {
		t.Fatalf("PG outage triggered %d stack dumps, want 0", dumpCount.Load())
	}

	// /api/v1/health must still return 200 (pure in-memory, watchdog safe) while /api/v1/ready returns 503.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqHealth.RemoteAddr = "127.0.0.1:12345"
	recHealth := httptest.NewRecorder()
	h.health(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("/api/v1/health during PG outage = %d, want 200", recHealth.Code)
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil)
	reqReady.RemoteAddr = "127.0.0.1:12345"
	recReady := httptest.NewRecorder()
	h.ready(recReady, reqReady)
	if recReady.Code != http.StatusServiceUnavailable {
		t.Fatalf("/api/v1/ready during PG outage = %d, want 503", recReady.Code)
	}
}
