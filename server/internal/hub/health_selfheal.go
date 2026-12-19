package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/db"
)

// EnvSelfHealAutoRestart controls whether threshold 4 of the four-threshold hysteresis circuit
// actively restarts a saturated child manager process. Default is OFF (observe + /ready 503 +
// alert log + goroutine stack dump only); set to "1", "true", or "on" to enable auto-restart
// (#18578).
const EnvSelfHealAutoRestart = "PERSONA_SELF_HEAL_AUTO_RESTART"

func selfHealAutoRestartEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvSelfHealAutoRestart))) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

type healthProbeStore interface {
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
	PoolStats() db.PoolStatsReport
	AgedIdleInTx(ctx context.Context, minAge time.Duration) ([]db.IdleInTx, error)
	LockWaits(ctx context.Context, minAge time.Duration) ([]db.LockWait, error)
}

type healthCircuitConfig struct {
	ProbeInterval       time.Duration
	WarnAfter           time.Duration // threshold 1: log warning
	ReadyAfter          time.Duration // threshold 2: flip /api/v1/ready to 503
	DumpAfter           time.Duration // threshold 3: capture goroutine stack dump
	RestartAfter        time.Duration // threshold 4: trigger self-heal restart (when enabled)
	RecoverSamples      int           // consecutive healthy samples required to recover /ready -> 200
	RestartCooldown     time.Duration // minimum gap between self-heal restarts
	RestartWindow       time.Duration // sliding window for max restarts
	MaxRestartsInWindow int
}

func defaultHealthCircuitConfig() healthCircuitConfig {
	return healthCircuitConfig{
		ProbeInterval:       5 * time.Second,
		WarnAfter:           10 * time.Second,
		ReadyAfter:          20 * time.Second,
		DumpAfter:           40 * time.Second,
		RestartAfter:        60 * time.Second,
		RecoverSamples:      2,
		RestartCooldown:     5 * time.Minute,
		RestartWindow:       30 * time.Minute,
		MaxRestartsInWindow: 3,
	}
}

type healthSample struct {
	Now              time.Time
	HubPGReachable   bool
	ManagerConnected bool
	ManagerSaturated bool
	Reason           string
}

type healthCircuitState struct {
	Ready              bool       `json:"ready"`
	Stage              string     `json:"stage"` // healthy | postgres_unreachable | warn | not_ready | stack_dump | self_heal
	Reason             string     `json:"reason,omitempty"`
	AutoRestartEnabled bool       `json:"auto_restart_enabled"`
	ConsecutiveBad     int        `json:"consecutive_bad"`
	ConsecutiveGood    int        `json:"consecutive_good"`
	UnhealthySince     *time.Time `json:"unhealthy_since,omitempty"`
	StackDumps         int        `json:"stack_dumps"`
	LastStackDumpAt    *time.Time `json:"last_stack_dump_at,omitempty"`
	Restarts           int        `json:"restarts"`
	RestartsSuppressed int        `json:"restarts_suppressed"`
	LastRestartAt      *time.Time `json:"last_restart_at,omitempty"`
}

// healthCircuit implements the four-threshold hysteresis circuit breaker for child manager health.
// Invariant: when Hub's own Postgres probe is unreachable, readiness flips 503 immediately and the
// saturation timer/counters freeze and reset so a Postgres outage NEVER causes a restart storm.
type healthCircuit struct {
	mu                 sync.Mutex
	cfg                healthCircuitConfig
	autoRestart        func() bool
	onDump             func(stack string)
	onRestart          func() bool
	logf               func(string, ...any)
	ready              bool
	stage              string
	reason             string
	unhealthySince     time.Time
	consecutiveBad     int
	consecutiveGood    int
	warnedThisEpisode  bool
	dumpedThisEpisode  bool
	stackDumps         int
	lastStackDumpAt    time.Time
	lastStackDump      string
	restarts           int
	restartsSuppressed int
	lastRestartAt      time.Time
	restartHistory     []time.Time
}

func newHealthCircuit(cfg healthCircuitConfig, autoRestart func() bool, onDump func(string), onRestart func() bool, logf func(string, ...any)) *healthCircuit {
	if cfg.RecoverSamples <= 0 {
		cfg.RecoverSamples = 2
	}
	if autoRestart == nil {
		autoRestart = selfHealAutoRestartEnabled
	}
	return &healthCircuit{
		cfg:         cfg,
		autoRestart: autoRestart,
		onDump:      onDump,
		onRestart:   onRestart,
		logf:        logf,
		ready:       true,
		stage:       "healthy",
	}
}

func captureGoroutineStack() string {
	buf := make([]byte, 64<<10)
	n := runtime.Stack(buf, true)
	return string(buf[:n])
}

func (c *healthCircuit) Evaluate(s healthSample) healthCircuitState {
	now := s.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var doDump bool
	var doRestart bool
	var logMsg string

	c.mu.Lock()
	autoOn := c.autoRestart()

	// Hard safety valve: if Postgres itself is unreachable from the hub, report not-ready
	// immediately and reset the saturation episode so PG outages NEVER trigger restart storms.
	if !s.HubPGReachable {
		c.ready = false
		c.stage = "postgres_unreachable"
		c.reason = "postgres_unreachable"
		c.unhealthySince = time.Time{}
		c.consecutiveBad = 0
		c.consecutiveGood = 0
		c.warnedThisEpisode = false
		c.dumpedThisEpisode = false
		st := c.snapshotLocked(autoOn)
		c.mu.Unlock()
		return st
	}

	if !s.ManagerSaturated {
		c.consecutiveBad = 0
		c.consecutiveGood++
		if c.ready || c.stage == "postgres_unreachable" || c.consecutiveGood >= c.cfg.RecoverSamples {
			c.ready = true
			c.stage = "healthy"
			c.reason = ""
			c.unhealthySince = time.Time{}
			c.warnedThisEpisode = false
			c.dumpedThisEpisode = false
		}
		st := c.snapshotLocked(autoOn)
		c.mu.Unlock()
		return st
	}

	// Hub PG is healthy, but the manager is saturated / aged idle-in-tx / unresponsive.
	c.consecutiveGood = 0
	c.consecutiveBad++
	if c.unhealthySince.IsZero() {
		c.unhealthySince = now
		c.warnedThisEpisode = false
		c.dumpedThisEpisode = false
	}
	elapsed := now.Sub(c.unhealthySince)
	if s.Reason != "" {
		c.reason = s.Reason
	} else {
		c.reason = "manager_pool_saturated"
	}

	// Threshold 1: Observe & Warn.
	if elapsed >= c.cfg.WarnAfter {
		if c.stage == "healthy" || c.stage == "postgres_unreachable" {
			c.stage = "warn"
		}
		if !c.warnedThisEpisode {
			c.warnedThisEpisode = true
			logMsg = "health: threshold-1 warn: child manager unhealthy (" + c.reason + ")"
		}
	}

	// Threshold 2: Trip readiness (/api/v1/ready -> 503), keeping /api/v1/health at 200.
	if elapsed >= c.cfg.ReadyAfter {
		c.ready = false
		c.stage = "not_ready"
	}

	// Threshold 3: Capture goroutine stack dump once per unhealthy episode.
	if elapsed >= c.cfg.DumpAfter {
		c.stage = "stack_dump"
		if !c.dumpedThisEpisode {
			c.dumpedThisEpisode = true
			c.stackDumps++
			c.lastStackDumpAt = now
			doDump = true
		}
	}

	// Threshold 4: Self-heal restart (strictly gated by cooldown, sliding window, and kill switch).
	if elapsed >= c.cfg.RestartAfter {
		c.stage = "self_heal"
		if !autoOn {
			c.restartsSuppressed++
			if logMsg == "" {
				logMsg = "health: threshold-4 reached but self-heal auto-restart is disabled (" + EnvSelfHealAutoRestart + "=off)"
			}
		} else if c.canRestartLocked(now) {
			doRestart = true
		}
	}

	st := c.snapshotLocked(autoOn)
	c.mu.Unlock()

	if logMsg != "" && c.logf != nil {
		c.logf("%s", logMsg)
	}
	if doDump {
		stack := captureGoroutineStack()
		c.mu.Lock()
		c.lastStackDump = stack
		c.mu.Unlock()
		if c.onDump != nil {
			c.onDump(stack)
		} else if c.logf != nil {
			head := stack
			if len(head) > 4096 {
				head = head[:4096]
			}
			c.logf("health: threshold-3 goroutine stack dump:\n%s", head)
		}
	}
	if doRestart && c.onRestart != nil {
		if c.onRestart() {
			c.mu.Lock()
			c.restarts++
			c.lastRestartAt = now
			c.restartHistory = append(c.restartHistory, now)
			// Reset episode timers after triggering restart so the restarted manager gets a fresh window.
			c.unhealthySince = time.Time{}
			c.warnedThisEpisode = false
			c.dumpedThisEpisode = false
			st = c.snapshotLocked(autoOn)
			c.mu.Unlock()
			if c.logf != nil {
				c.logf("health: threshold-4 triggered self-heal restart of child manager (count=%d)", st.Restarts)
			}
		}
	}
	return st
}

func (c *healthCircuit) canRestartLocked(now time.Time) bool {
	if !c.lastRestartAt.IsZero() && now.Sub(c.lastRestartAt) < c.cfg.RestartCooldown {
		return false
	}
	if c.cfg.MaxRestartsInWindow > 0 && c.cfg.RestartWindow > 0 {
		cutoff := now.Add(-c.cfg.RestartWindow)
		kept := c.restartHistory[:0]
		for _, ts := range c.restartHistory {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		c.restartHistory = kept
		if len(c.restartHistory) >= c.cfg.MaxRestartsInWindow {
			return false
		}
	}
	return true
}

func (c *healthCircuit) snapshotLocked(autoOn bool) healthCircuitState {
	st := healthCircuitState{
		Ready:              c.ready,
		Stage:              c.stage,
		Reason:             c.reason,
		AutoRestartEnabled: autoOn,
		ConsecutiveBad:     c.consecutiveBad,
		ConsecutiveGood:    c.consecutiveGood,
		StackDumps:         c.stackDumps,
		Restarts:           c.restarts,
		RestartsSuppressed: c.restartsSuppressed,
	}
	if !c.unhealthySince.IsZero() {
		ts := c.unhealthySince
		st.UnhealthySince = &ts
	}
	if !c.lastStackDumpAt.IsZero() {
		ts := c.lastStackDumpAt
		st.LastStackDumpAt = &ts
	}
	if !c.lastRestartAt.IsZero() {
		ts := c.lastRestartAt
		st.LastRestartAt = &ts
	}
	return st
}

func (c *healthCircuit) State() healthCircuitState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked(c.autoRestart())
}

// healthMonitor holds the Hub's deep-health circuit and optional test hooks.
type healthMonitor struct {
	once    sync.Once
	circuit *healthCircuit
	// probeHubPG overrides Hub Postgres reachability check in tests.
	probeHubPG func(context.Context) (bool, string)
	// probeManager overrides manager assistant.health_deep RPC in tests.
	probeManager func(context.Context) (assistantwire.HealthDeepReport, bool, error)
}

func (h *Hub) ensureHealthCircuit() *healthCircuit {
	h.healthMon.once.Do(func() {
		if h.healthMon.circuit == nil {
			h.healthMon.circuit = newHealthCircuit(
				defaultHealthCircuitConfig(),
				selfHealAutoRestartEnabled,
				nil,
				func() bool { return h.assistantProc.restartIfRunning() },
				h.logf,
			)
		}
	})
	return h.healthMon.circuit
}

func (h *Hub) healthMonitorLoop(ctx context.Context) {
	c := h.ensureHealthCircuit()
	interval := c.cfg.ProbeInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, _, _ = h.probeDeepHealth(pctx, true)
		cancel()
	}
}

type hubDeepSection struct {
	DBReachable                 bool                          `json:"db_reachable"`
	DBError                     assistantwire.HealthDBFailure `json:"db_error,omitempty"`
	DBErrorMessage              string                        `json:"db_error_message,omitempty"`
	Pools                       []assistantwire.PoolStatView  `json:"pools"`
	AgedIdleInTx                int                           `json:"aged_idle_in_tx"`
	DBPoolReentrantAcquireTotal int64                         `json:"db_pool_reentrant_acquire_total"`
	DBPoolSaturatedTotal        int64                         `json:"db_pool_saturated_total"`
	DBLockWaiting               int                           `json:"db_lock_waiting"`
	DBLockNotAvailableTotal     int64                         `json:"db_lock_not_available_total"`
}

type healthDeepResponse struct {
	Ready                         bool                            `json:"ready"`
	Reason                        string                          `json:"reason,omitempty"`
	Hub                           hubDeepSection                  `json:"hub"`
	Manager                       *assistantwire.HealthDeepReport `json:"manager,omitempty"`
	ManagerError                  string                          `json:"manager_error,omitempty"`
	AgedIdleInTx                  int                             `json:"aged_idle_in_tx"`
	DBPoolReentrantAcquireTotal   int64                           `json:"db_pool_reentrant_acquire_total"`
	DBLockWaiting                 int                             `json:"db_lock_waiting"`
	DBLockNotAvailableTotal       int64                           `json:"db_lock_not_available_total"`
	ExtensionLeaseRenewAgeSeconds float64                         `json:"extension_lease_renew_age_seconds"`
	Circuit                       healthCircuitState              `json:"circuit"`
	Timestamp                     time.Time                       `json:"timestamp"`
}

func (h *Hub) probeHubDB(ctx context.Context) hubDeepSection {
	sec := hubDeepSection{DBReachable: true}
	if h.healthMon.probeHubPG != nil {
		ok, errMsg := h.healthMon.probeHubPG(ctx)
		sec.DBReachable = ok
		if !ok {
			sec.DBError, sec.DBErrorMessage = assistantwire.HealthDBUnreachable, errMsg
		}
		return sec
	}
	hdb, ok := h.store.(healthProbeStore)
	if !ok {
		return sec
	}
	stats := hdb.PoolStats()
	sec.DBPoolReentrantAcquireTotal = stats.ReentrantAcquireTotal
	sec.DBPoolSaturatedTotal = stats.SaturatedTotal
	sec.DBLockNotAvailableTotal = stats.LockNotAvailableTotal
	for _, p := range stats.Pools {
		sat := p.MaxConns > 0 && p.Acquired >= p.MaxConns && p.Waiting > 0
		sec.Pools = append(sec.Pools, assistantwire.PoolStatView{
			Role:        assistantwire.PoolRole(p.Role),
			Application: p.Application,
			MaxConns:    p.MaxConns,
			Total:       p.Total,
			Acquired:    p.Acquired,
			Idle:        p.Idle,
			Waiting:     p.Waiting,
			Saturated:   sat,
		})
	}
	pctx, cancel := context.WithTimeout(db.Control(ctx), 1500*time.Millisecond)
	defer cancel()
	var one int
	if err := hdb.QueryRow(pctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		sec.DBReachable = false
		if err != nil {
			sec.DBError, sec.DBErrorMessage = assistantwire.HealthDBPingFailure(err), err.Error()
		} else {
			sec.DBError = assistantwire.HealthDBUnexpectedPing
		}
		return sec
	}
	if aged, err := hdb.AgedIdleInTx(pctx, 5*time.Second); err == nil {
		sec.AgedIdleInTx = len(aged)
	}
	if waits, err := hdb.LockWaits(pctx, 0); err == nil {
		sec.DBLockWaiting = len(waits)
	}
	return sec
}

func (h *Hub) probeManagerHealthDeep(ctx context.Context) (assistantwire.HealthDeepReport, bool, error) {
	if h.healthMon.probeManager != nil {
		return h.healthMon.probeManager(ctx)
	}
	if h.busConnOf(assistantwire.AssistantID) == nil {
		return assistantwire.HealthDeepReport{}, false, nil
	}
	mctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	rep, err := buswire.Call(mctx, h.managerCaller(assistantwire.AssistantID), assistantwire.HealthDeepMethod, buswire.None{})
	if err != nil {
		return assistantwire.HealthDeepReport{}, true, err
	}
	return rep, true, nil
}

func managerReportSaturated(rep assistantwire.HealthDeepReport) (bool, string) {
	if !rep.DBReachable {
		return true, "manager_db_unreachable"
	}
	for _, p := range rep.Pools {
		if (p.Role == assistantwire.PoolRoleForeground || p.Role == assistantwire.PoolRoleSingle) && p.MaxConns > 0 && p.Acquired >= p.MaxConns && p.Waiting > 0 {
			return true, "manager_fg_pool_saturated"
		}
	}
	if rep.AgedIdleInTx > 0 {
		return true, "manager_aged_idle_in_tx"
	}
	return false, ""
}

func (h *Hub) probeDeepHealth(ctx context.Context, advanceCircuit bool) (healthDeepResponse, bool, error) {
	now := time.Now().UTC()
	c := h.ensureHealthCircuit()
	hubSec := h.probeHubDB(ctx)
	mgrRep, mgrConn, mgrErr := h.probeManagerHealthDeep(ctx)

	var mgrSaturated bool
	var reason string
	if !hubSec.DBReachable {
		reason = "postgres_unreachable"
	} else if mgrConn {
		if mgrErr != nil {
			if !errors.Is(mgrErr, context.Canceled) {
				mgrSaturated = true
				reason = "manager_probe_failed"
			}
		} else {
			mgrSaturated, reason = managerReportSaturated(mgrRep)
		}
	}

	var cState healthCircuitState
	if advanceCircuit {
		cState = c.Evaluate(healthSample{
			Now:              now,
			HubPGReachable:   hubSec.DBReachable,
			ManagerConnected: mgrConn,
			ManagerSaturated: mgrSaturated,
			Reason:           reason,
		})
	} else {
		cState = c.State()
		// Even on read-only /ready requests, an immediate PG outage reflects immediately as not ready.
		if !hubSec.DBReachable {
			cState.Ready = false
			cState.Stage = "postgres_unreachable"
			cState.Reason = "postgres_unreachable"
		}
	}

	resp := healthDeepResponse{
		Ready:                       cState.Ready,
		Reason:                      cState.Reason,
		Hub:                         hubSec,
		AgedIdleInTx:                hubSec.AgedIdleInTx,
		DBPoolReentrantAcquireTotal: hubSec.DBPoolReentrantAcquireTotal,
		DBLockWaiting:               hubSec.DBLockWaiting,
		DBLockNotAvailableTotal:     hubSec.DBLockNotAvailableTotal,
		Circuit:                     cState,
		Timestamp:                   now,
	}
	if mgrConn {
		if mgrErr != nil {
			resp.ManagerError = mgrErr.Error()
		} else {
			repCopy := mgrRep
			resp.Manager = &repCopy
			resp.AgedIdleInTx += mgrRep.AgedIdleInTx
			resp.DBPoolReentrantAcquireTotal += mgrRep.DBPoolReentrantAcquireTotal
			resp.DBLockWaiting += mgrRep.DBLockWaiting
			resp.DBLockNotAvailableTotal += mgrRep.DBLockNotAvailableTotal
			resp.ExtensionLeaseRenewAgeSeconds = mgrRep.ExtensionLeaseRenewAgeSeconds
		}
	}
	return resp, resp.Ready, nil
}

// ready answers GET /api/v1/ready with 200 when Hub PG and child manager are ready,
// or 503 when PG is unreachable or the hysteresis readiness threshold has tripped (#18578).
// GET /api/v1/health stays pure in-memory 200 for the self-update watchdog.
func (h *Hub) ready(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	resp, ok, _ := h.probeDeepHealth(r.Context(), false)
	status := http.StatusOK
	if !ok {
		status = http.StatusServiceUnavailable
	}
	body := map[string]any{"ready": ok}
	if resp.Reason != "" {
		body["reason"] = resp.Reason
	}
	if h.sourceOf(r) != sourcePublic {
		body["stage"] = resp.Circuit.Stage
		body["hub_db_reachable"] = resp.Hub.DBReachable
		body["aged_idle_in_tx"] = resp.AgedIdleInTx
		body["db_pool_reentrant_acquire_total"] = resp.DBPoolReentrantAcquireTotal
		body["extension_lease_renew_age_seconds"] = resp.ExtensionLeaseRenewAgeSeconds
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// healthz answers GET /healthz, the path general-purpose monitors probe: GET /api/v1/ready's answer (200 while the
// hub can serve, else 503, as JSON), and on a member hub also 503 center_unreachable while it has no way to its
// center, since every app request then fails there. Before it was a route it fell through to the web app, whose
// index.html answered 200 whatever the hub's state (#28863). /api/v1/health stays the in-memory liveness answer the
// update watchdog and the container's health check read.
func (h *Hub) healthz(w http.ResponseWriter, r *http.Request) {
	if h.isMember() {
		if l := h.nextLink(h.centerID()); l == nil || l.proxy == nil { // as forwardToCenter finds no way there
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"ready": false, "reason": "center_unreachable"})
			return
		}
	}
	h.ready(w, r)
}

// healthDeep answers GET /api/v1/health/deep with full three-pool (:fg/:bg/:ctl), aged_idle_in_tx,
// db_pool_reentrant_acquire_total, extension_lease_renew_age_seconds, and circuit breaker diagnostics.
// Public unauthenticated callers are denied with 403.
func (h *Hub) healthDeep(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.sourceOf(r) == sourcePublic {
		h.securityError(w, r, http.StatusForbidden, "forbidden", 0)
		return
	}
	resp, ok, _ := h.probeDeepHealth(r.Context(), false)
	status := http.StatusOK
	if !ok {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}
