package idleclose

import (
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// LiveFingerprint captures all live-session attributes whose change indicates activity, state transition, or a new
// node connection. Any change resets the manager's local monotonic idle observation window for that session.
type liveFingerprint struct {
	connNano  int64
	status    string
	state     string
	pane      string
	host      string
	rev       int64
	updatedAt int64
	lastText  string
	activity  string
	actAt     int64
	pendingIx int
	queuedLen int
	bgLen     int
	subRun    int
	wfRun     int
	hasLoop   bool
	portsLen  int
	starting  bool
	woke      bool
}

type liveObservation struct {
	fp          liveFingerprint
	idle        bool
	since       time.Time
	fromConnect bool
}

// FingerprintOf builds the activity fingerprint for one live session on its current node connection.
func FingerprintOf(connected time.Time, s proto.Session) liveFingerprint {
	subRun := 0
	for _, c := range s.Subagents {
		if c.Running {
			subRun++
		}
	}
	wfRun := 0
	for _, w := range s.Workflows {
		if w.Running {
			wfRun++
		}
	}
	var actAt int64
	if s.ActivityAt != nil {
		actAt = s.ActivityAt.UnixNano()
	}
	return liveFingerprint{
		connNano:  connected.UTC().UnixNano(),
		status:    s.Status,
		state:     s.State,
		pane:      s.PaneID,
		host:      s.Host,
		rev:       s.Rev,
		updatedAt: s.UpdatedAt.UnixNano(),
		lastText:  s.LastText,
		activity:  s.Activity,
		actAt:     actAt,
		pendingIx: s.PendingInteractions,
		queuedLen: len(s.Queued),
		bgLen:     s.BlockingBackgroundCount(),
		subRun:    subRun,
		wfRun:     wfRun,
		hasLoop:   s.Loop != nil,
		portsLen:  len(s.Ports),
		starting:  s.Starting,
		woke:      s.WokeByTask,
	}
}

// ObservationBook keeps the manager-local monotonic idle observations keyed by canonical machine and session. It is
// concurrency-safe; the root supplies the canonical machine id, the node connection time and its clock.
type ObservationBook struct {
	mu   sync.Mutex
	live map[string]map[string]liveObservation
	conn map[string]int64
}

// Observe replaces one machine's observation map from its current session list on the connection connected at
// connected. A zero connected time drops the machine's observations (disconnect). Any activity version, status, pane,
// output, or connection change resets the continuous observation window.
func (b *ObservationBook) Observe(machine string, list []proto.Session, connected, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if connected.IsZero() {
		delete(b.live, machine)
		delete(b.conn, machine)
		return
	}
	if b.live == nil {
		b.live = map[string]map[string]liveObservation{}
	}
	if b.conn == nil {
		b.conn = map[string]int64{}
	}
	connNano := connected.UTC().UnixNano()
	sameConn := b.conn[machine] == connNano
	prevMap := b.live[machine]
	nextMap := make(map[string]liveObservation, len(list))
	for i := range list {
		sess := list[i]
		if sess.Status == proto.StatusOffline && sess.PaneID == "" && sess.Host == "" {
			continue
		}
		fp := FingerprintOf(connected, sess)
		safeIdle := LiveStatusSafe(sess) && !BusyForIdleArchive(sess) && !HasUnresolvedCard(sess)
		if !safeIdle {
			nextMap[sess.SessionID] = liveObservation{fp: fp, idle: false, since: now}
			continue
		}
		if sameConn {
			if prev, ok := prevMap[sess.SessionID]; ok && prev.idle && prev.fp == fp {
				nextMap[sess.SessionID] = prev
				continue
			}
			_, existedOnConn := prevMap[sess.SessionID]
			nextMap[sess.SessionID] = liveObservation{
				fp:          fp,
				idle:        true,
				since:       now,
				fromConnect: !existedOnConn,
			}
			continue
		}
		nextMap[sess.SessionID] = liveObservation{
			fp:          fp,
			idle:        true,
			since:       now,
			fromConnect: true,
		}
	}
	b.live[machine] = nextMap
	b.conn[machine] = connNano
}

// Reset marks a live session as freshly active on the monotonic clock when a hook event or interaction arrives between
// session list pushes. An unknown session is a no-op.
func (b *ObservationBook) Reset(machine, sid string, now time.Time) {
	if sid == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := b.live[machine]; m != nil {
		if obs, ok := m[sid]; ok {
			obs.idle = false
			obs.since = now
			obs.fromConnect = false
			m[sid] = obs
		}
	}
}

// Verify returns the continuous idle observation for one raw session. A zero connection time fails closed. When the
// session is unobserved or its fingerprint changed, it (re)arms a fresh window and reports verified=false with a true
// fromConnect marker, preserving the original fail-closed semantics.
func (b *ObservationBook) Verify(machine string, raw proto.Session, connected, now time.Time) (elapsed time.Duration, fromConnect bool, verified bool) {
	if connected.IsZero() {
		return 0, true, false
	}
	fp := FingerprintOf(connected, raw)
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.live[machine]
	obs, exists := m[raw.SessionID]
	if !exists || !obs.idle || obs.fp != fp {
		if b.live == nil {
			b.live = map[string]map[string]liveObservation{}
		}
		if b.conn == nil {
			b.conn = map[string]int64{}
		}
		if b.live[machine] == nil || b.conn[machine] != fp.connNano {
			b.live[machine] = map[string]liveObservation{}
			b.conn[machine] = fp.connNano
		}
		b.live[machine][raw.SessionID] = liveObservation{
			fp:          fp,
			idle:        true,
			since:       now,
			fromConnect: !exists || obs.fp.connNano != fp.connNano,
		}
		return 0, true, false
	}
	elapsed = now.Sub(obs.since)
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed, obs.fromConnect, true
}

// ResetAll drops every observation and connection stamp. It is used by tests that need to simulate a session that was
// never observed; production disconnects go through Observe with a zero connection time.
func (b *ObservationBook) ResetAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.live = nil
	b.conn = nil
}
