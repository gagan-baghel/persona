package memrecall

import (
	"container/list"
	"strings"
	"sync"
)

// DefaultMaxSessions is the default LRU session cap for TurnRecallLedger.
const DefaultMaxSessions = 1024

// TurnDedup accumulates entry IDs and normalized text lines delivered by Context()
// channels within one turn (standing, leader rulebooks, entity, and leader project)
// so downstream channels and decisions_query do not repeat them. A nil *TurnDedup is
// a safe no-op.
type TurnDedup struct {
	ids       map[string]bool
	normTexts map[string]bool
}

// NewTurnDedup returns an empty per-turn deduplication set.
func NewTurnDedup() *TurnDedup {
	return &TurnDedup{
		ids:       map[string]bool{},
		normTexts: map[string]bool{},
	}
}

// Add records a delivered entry ID and/or normalized text line.
func (d *TurnDedup) Add(id, normText string) {
	if d == nil {
		return
	}
	if id = strings.TrimSpace(id); id != "" {
		if d.ids == nil {
			d.ids = map[string]bool{}
		}
		d.ids[id] = true
	}
	if normText = strings.TrimSpace(normText); normText != "" {
		if d.normTexts == nil {
			d.normTexts = map[string]bool{}
		}
		d.normTexts[normText] = true
	}
}

// Has reports whether id or normText has already been recorded in this turn.
func (d *TurnDedup) Has(id, normText string) bool {
	if d == nil {
		return false
	}
	if id = strings.TrimSpace(id); id != "" && d.ids[id] {
		return true
	}
	if normText = strings.TrimSpace(normText); normText != "" && d.normTexts[normText] {
		return true
	}
	return false
}

// TurnRecallLedger tracks per-session turn generations, delivered memory entries, and
// cumulative per-turn Tier 1 (weak body-only) recall bytes across Context() channels
// and concurrent decisions_query calls within one turn.
//
// Per-call recall budgets stay unchanged, there is no query-fingerprint reset and no
// TTL, and an empty ledger after a restart degrades to unfiltered recall until the next
// normal Context() turn starts.
//
// The zero TurnRecallLedger is ready to use with DefaultMaxSessions (1,024) capacity.
type TurnRecallLedger struct {
	mu          sync.Mutex
	maxSessions int
	order       *list.List
	slots       map[string]*sessionSlot
}

type sessionSlot struct {
	mu         sync.Mutex
	turnGen    uint64
	delivered  map[string]bool
	normTexts  map[string]bool
	tier1Bytes int
	turnQuery  string
	turnCwd    string
	fatigue    turnFatigueCooler // guarded by sessionSlot.mu
	elem       *list.Element     // guarded by TurnRecallLedger.mu
}

// NewTurnRecallLedger returns a TurnRecallLedger capped at maxSessions (defaulting to
// DefaultMaxSessions when maxSessions <= 0).
func NewTurnRecallLedger(maxSessions int) *TurnRecallLedger {
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}
	return &TurnRecallLedger{
		maxSessions: maxSessions,
		order:       list.New(),
		slots:       make(map[string]*sessionSlot),
	}
}

func (l *TurnRecallLedger) capLocked() int {
	if l.maxSessions <= 0 {
		return DefaultMaxSessions
	}
	return l.maxSessions
}

func (l *TurnRecallLedger) getOrCreateSlot(session string) *sessionSlot {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.slots == nil {
		l.slots = make(map[string]*sessionSlot)
		l.order = list.New()
	}
	if slot, ok := l.slots[session]; ok {
		l.order.MoveToFront(slot.elem)
		return slot
	}
	limit := l.capLocked()
	for len(l.slots) >= limit {
		back := l.order.Back()
		if back == nil {
			break
		}
		l.order.Remove(back)
		if evicted, ok := back.Value.(string); ok {
			delete(l.slots, evicted)
		}
	}
	slot := &sessionSlot{
		delivered: map[string]bool{},
		normTexts: map[string]bool{},
	}
	slot.elem = l.order.PushFront(session)
	l.slots[session] = slot
	return slot
}

func (l *TurnRecallLedger) lookupSlot(session string) *sessionSlot {
	l.mu.Lock()
	defer l.mu.Unlock()
	slot := l.slots[session]
	if slot != nil && l.order != nil && slot.elem != nil {
		l.order.MoveToFront(slot.elem)
	}
	return slot
}

// BeginTurn starts a new turn for session, increments its turnGen, and seeds its
// delivered set from Context()'s TurnDedup snapshot. Callers must not invoke BeginTurn
// for Ack or RecoveryOnly Context() calls.
func (l *TurnRecallLedger) BeginTurn(session string, delivered *TurnDedup) uint64 {
	return l.BeginTurnWithContext(session, delivered, "", "")
}

// BeginTurnWithContext starts a new turn for session like BeginTurn and records the
// single-turn user query and working directory for downstream recall helpers within the
// same turn. Both values are replaced on every new turn so prior turns never leak forward.
func (l *TurnRecallLedger) BeginTurnWithContext(session string, delivered *TurnDedup, query, cwd string) uint64 {
	session = strings.TrimSpace(session)
	if l == nil || session == "" {
		return 0
	}
	slot := l.getOrCreateSlot(session)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	slot.turnGen++
	nextIDs := make(map[string]bool)
	nextTexts := make(map[string]bool)
	if delivered != nil {
		for id := range delivered.ids {
			nextIDs[id] = true
		}
		for text := range delivered.normTexts {
			nextTexts[text] = true
		}
	}
	slot.delivered = nextIDs
	slot.normTexts = nextTexts
	slot.tier1Bytes = 0
	slot.turnQuery = strings.TrimSpace(query)
	slot.turnCwd = strings.TrimSpace(cwd)
	beginTurnFatigue(session, slot)
	return slot.turnGen
}

// TurnContext returns the single-turn query and working directory recorded by the most
// recent BeginTurnWithContext for session (empty strings if untracked or unset).
func (l *TurnRecallLedger) TurnContext(session string) (query, cwd string) {
	session = strings.TrimSpace(session)
	if l == nil || session == "" {
		return "", ""
	}
	l.mu.Lock()
	slot := l.slots[session]
	l.mu.Unlock()
	if slot == nil {
		return "", ""
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.turnQuery, slot.turnCwd
}

// SessionGen returns the current turn generation for session (0 if untracked or evicted).
func (l *TurnRecallLedger) SessionGen(session string) uint64 {
	session = strings.TrimSpace(session)
	if l == nil || session == "" {
		return 0
	}
	l.mu.Lock()
	slot := l.slots[session]
	l.mu.Unlock()
	if slot == nil {
		return 0
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.turnGen
}

// SessionTier1Bytes returns the cumulative Tier 1 recall bytes recorded in session's
// active turn (0 if untracked, evicted, or not started).
func (l *TurnRecallLedger) SessionTier1Bytes(session string) int {
	session = strings.TrimSpace(session)
	if l == nil || session == "" {
		return 0
	}
	l.mu.Lock()
	slot := l.slots[session]
	l.mu.Unlock()
	if slot == nil {
		return 0
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.tier1Bytes
}

// SessionCount returns the number of sessions currently retained in the LRU table.
func (l *TurnRecallLedger) SessionCount() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.slots)
}

func neverDeliveredSubjects(_, _ string, _ []string) bool { return false }
func noopCommit(_, _ string)                              {}
func noopAddTier1(int)                                    {}

// SelectAndCommit runs selectFn under session's fine-grained mutex so concurrent
// decisions_query calls atomically check already-delivered entries, reserve their
// chosen entries, and commit them before another call inspects the slot.
//
// When session has no active turn (e.g. before the first Context() after restart),
// selectFn runs unlocked with no-op dedup hooks and SelectAndCommit returns false,
// degrading cleanly to pre-ledger behavior.
func (l *TurnRecallLedger) SelectAndCommit(session string, selectFn func(delivered func(id, normText string) bool, commit func(id, normText string))) bool {
	if selectFn == nil {
		return false
	}
	return l.SelectAndCommitWithTier1(session, func(delivered func(string, string) bool, commit func(string, string), _ int, _ func(int)) {
		selectFn(delivered, commit)
	})
}

// SelectAndCommitWithTier1 runs selectFn under session's fine-grained mutex, exposing
// both per-turn deduplication hooks and the cumulative Tier 1 byte accounting
// (tier1Used, addTier1Bytes) for the active turn. Non-positive increments passed to
// addTier1Bytes are ignored.
//
// When session has no active turn (or l == nil), selectFn runs unlocked with no-op hooks
// and tier1Used == 0, and SelectAndCommitWithTier1 returns false.
func (l *TurnRecallLedger) SelectAndCommitWithTier1(
	session string,
	selectFn func(
		delivered func(id, normText string) bool,
		commit func(id, normText string),
		tier1Used int,
		addTier1Bytes func(n int),
	),
) bool {
	if selectFn == nil {
		return false
	}
	return l.selectAndCommitWithTier1Subjects(session, func(
		delivered func(id, normText string, subjects []string) bool,
		commit func(id, normText string),
		tier1Used int,
		addTier1Bytes func(n int),
	) {
		selectFn(func(id, normText string) bool {
			return delivered(id, normText, nil)
		}, commit, tier1Used, addTier1Bytes)
	})
}

func (l *TurnRecallLedger) selectAndCommitWithSubjects(
	session string,
	selectFn func(delivered func(id, normText string, subjects []string) bool, commit func(id, normText string)),
) bool {
	if selectFn == nil {
		return false
	}
	return l.selectAndCommitWithTier1Subjects(session, func(
		delivered func(id, normText string, subjects []string) bool,
		commit func(id, normText string),
		_ int,
		_ func(int),
	) {
		selectFn(delivered, commit)
	})
}

func (l *TurnRecallLedger) selectAndCommitWithTier1Subjects(
	session string,
	selectFn func(
		delivered func(id, normText string, subjects []string) bool,
		commit func(id, normText string),
		tier1Used int,
		addTier1Bytes func(n int),
	),
) bool {
	if selectFn == nil {
		return false
	}
	session = strings.TrimSpace(session)
	if l == nil || session == "" {
		selectFn(neverDeliveredSubjects, noopCommit, 0, noopAddTier1)
		return false
	}
	slot := l.lookupSlot(session)
	if slot == nil {
		selectFn(neverDeliveredSubjects, noopCommit, 0, noopAddTier1)
		return false
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.turnGen == 0 {
		selectFn(neverDeliveredSubjects, noopCommit, 0, noopAddTier1)
		return false
	}
	delivered := func(id, normText string, subjects []string) bool {
		if id = strings.TrimSpace(id); id != "" && slot.delivered[id] {
			return true
		}
		if normText = strings.TrimSpace(normText); normText != "" && slot.normTexts[normText] {
			return true
		}
		if turnFatigueSuppressed(slot, id, normText, subjects) {
			return true
		}
		return false
	}
	commit := func(id, normText string) {
		if id = strings.TrimSpace(id); id != "" {
			slot.delivered[id] = true
		}
		if normText = strings.TrimSpace(normText); normText != "" {
			slot.normTexts[normText] = true
		}
		turnFatigueCommit(slot, id, normText)
	}
	addTier1 := func(n int) {
		if n > 0 {
			slot.tier1Bytes += n
		}
	}
	selectFn(delivered, commit, slot.tier1Bytes, addTier1)
	return true
}
