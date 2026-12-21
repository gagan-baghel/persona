package assistant

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// deviceSessionSeen tells a node the user saw one of its sessions (node runtimes_calls.go): a runtime keeping an unread
// mark of its own clears it there too (Paseo, #6299).
const deviceSessionSeen = "session.seen"

// seenCallTimeout bounds telling the node (the runtime's own answer is bounded at 10 s).
var seenCallTimeout = 15 * time.Second

// ---- seen ----

// loadSeen reads the seen times from the store, merging the ones marked meanwhile, unless that was done already. It
// answers whether this call read them; a failed read is tried again by the next call.
func (s *Service) loadSeen(ctx context.Context) bool {
	s.fleet.mu.Lock()
	loaded := s.fleet.seenLoaded
	s.fleet.mu.Unlock()
	if loaded {
		return false
	}
	st := s.fleetStore()
	if st == nil {
		return false
	}
	m, err := st.SeenTimes(ctx)
	if err != nil {
		if errors.Is(err, errNoTable) { // a store that does not keep them: nothing to read again
			s.fleet.mu.Lock()
			s.fleet.seenLoaded = true
			s.fleet.mu.Unlock()
		} else {
			s.logf("load seen times: %v", err)
		}
		return false
	}
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	if s.fleet.seenLoaded { // another call read them meanwhile
		return false
	}
	for k, v := range s.fleet.seen { // one marked meanwhile is newer
		m[k] = v
	}
	s.fleet.seen = m
	s.fleet.seenLoaded = true
	return true
}

const (
	openEMAHalfLife  = 7 * 24 * time.Hour
	openEMADampenFor = 5 * time.Minute
)

// nextOpenEMA updates the 7-day decayed visit counter with 5-minute repeat dampening per session (#18806).
func nextOpenEMA(prev float64, prevAt, now time.Time) float64 {
	if prev < 0 || math.IsNaN(prev) || math.IsInf(prev, 0) {
		prev = 0
	}
	if prevAt.IsZero() || prev == 0 {
		return prev + 1
	}
	elapsed := now.Sub(prevAt)
	if elapsed < openEMADampenFor {
		return prev
	}
	decayed := prev * math.Pow(2, -elapsed.Hours()/openEMAHalfLife.Hours())
	return decayed + 1
}

// loadEngagement loads recent session engagement rows from the store once, merging any in-memory updates recorded
// before the load completed.
func (s *Service) loadEngagement(ctx context.Context) bool {
	s.fleet.mu.Lock()
	loaded := s.fleet.engagementLoaded
	s.fleet.mu.Unlock()
	if loaded {
		return false
	}
	st, ok := s.fleetStore().(sessionEngagementStore)
	if !ok {
		return false
	}
	m, err := st.SessionEngagements(ctx)
	if err != nil {
		if errors.Is(err, errNoTable) {
			s.fleet.mu.Lock()
			s.fleet.engagementLoaded = true
			s.fleet.mu.Unlock()
		} else {
			s.logf("load session engagements: %v", err)
		}
		return false
	}
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	if s.fleet.engagementLoaded {
		return false
	}
	for k, mem := range s.fleet.engagement {
		dbRec := m[k]
		if mem.SeenAt.After(dbRec.SeenAt) {
			dbRec.SeenAt = mem.SeenAt
		}
		if mem.LastOpenedAt.After(dbRec.LastOpenedAt) {
			dbRec.LastOpenedAt = mem.LastOpenedAt
			dbRec.OpenEMA = mem.OpenEMA
		}
		if mem.LastUserMsgAt.After(dbRec.LastUserMsgAt) {
			dbRec.LastUserMsgAt = mem.LastUserMsgAt
		}
		m[k] = dbRec
	}
	s.fleet.engagement = m
	s.fleet.engagementLoaded = true
	return true
}

// recordSessionOpened updates real user open engagement (EventClients.Viewing) without touching seen_at.
func (s *Service) recordSessionOpened(ctx context.Context, machine, session string) {
	s.recordSessionOpenedAt(ctx, machine, session, time.Now().UTC())
}

func (s *Service) recordSessionOpenedAt(ctx context.Context, machine, session string, now time.Time) {
	if machine == "" || session == "" {
		return
	}
	key := [2]string{machine, session}
	s.fleet.mu.Lock()
	if s.fleet.engagement == nil {
		s.fleet.engagement = map[[2]string]db.SessionEngagement{}
	}
	rec := s.fleet.engagement[key]
	rec.OpenEMA = nextOpenEMA(rec.OpenEMA, rec.LastOpenedAt, now)
	if now.After(rec.LastOpenedAt) {
		rec.LastOpenedAt = now
	}
	s.fleet.engagement[key] = rec
	openEMA := rec.OpenEMA
	s.fleet.mu.Unlock()
	if st, ok := s.fleetStore().(sessionEngagementStore); ok {
		if err := st.RecordSessionOpened(context.WithoutCancel(ctx), machine, session, now, openEMA); err != nil && !errors.Is(err, errNoTable) {
			s.logf("record session opened: %v", err)
		}
	}
}

// recordSessionUserMessage updates last_user_msg_at and last_opened_at when the user sends a message or resolves
// an interaction card, without touching seen_at or open_ema.
func (s *Service) recordSessionUserMessage(ctx context.Context, machine, session string) {
	s.recordSessionUserMessageAt(ctx, machine, session, time.Now().UTC())
}

func (s *Service) recordSessionUserMessageAt(ctx context.Context, machine, session string, now time.Time) {
	if machine == "" || session == "" {
		return
	}
	key := [2]string{machine, session}
	s.fleet.mu.Lock()
	if s.fleet.engagement == nil {
		s.fleet.engagement = map[[2]string]db.SessionEngagement{}
	}
	rec := s.fleet.engagement[key]
	if now.After(rec.LastOpenedAt) {
		rec.LastOpenedAt = now
	}
	if now.After(rec.LastUserMsgAt) {
		rec.LastUserMsgAt = now
	}
	s.fleet.engagement[key] = rec
	s.fleet.mu.Unlock()
	if st, ok := s.fleetStore().(sessionEngagementStore); ok {
		if err := st.RecordSessionUserMessage(context.WithoutCancel(ctx), machine, session, now); err != nil && !errors.Is(err, errNoTable) {
			s.logf("record session user message: %v", err)
		}
	}
}

// engagementSnapshot returns a copy of known engagement and seen timestamps for Highlights scoring.
func (s *Service) engagementSnapshot(ctx context.Context) map[[2]string]db.SessionEngagement {
	s.loadSeen(ctx)
	s.loadEngagement(ctx)
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	out := make(map[[2]string]db.SessionEngagement, max(len(s.fleet.engagement), len(s.fleet.seen)))
	for k, rec := range s.fleet.engagement {
		out[k] = rec
	}
	for k, seenAt := range s.fleet.seen {
		rec := out[k]
		if seenAt.After(rec.SeenAt) {
			rec.SeenAt = seenAt
		}
		out[k] = rec
	}
	return out
}

// retrySeen reads the seen times again if they could not be read so far, and refreshes the session lists' states
// once they are.
func (s *Service) retrySeen(ctx context.Context) {
	if !s.loadSeen(ctx) {
		return
	}
	for _, m := range s.fleetMachines() {
		s.publishSessions(m.ID)
	}
}

func (s *Service) seenAt(machine, session string) time.Time {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	return s.fleet.seen[[2]string{machine, session}]
}

// recordSessionSeen updates the read receipt without inferring owner activity.
func (s *Service) recordSessionSeen(ctx context.Context, machine, session string) time.Time {
	return recordSessionSeenAt(s, ctx, machine, session, time.Time{})
}

func recordSessionSeenAt(s *Service, ctx context.Context, machine, session string, at time.Time) time.Time {
	if machine == "" || session == "" {
		return time.Time{}
	}
	s.fleet.mu.Lock()
	if s.fleet.seen == nil {
		s.fleet.seen = map[[2]string]time.Time{}
	}
	key := [2]string{machine, session}
	now, updated := archiveread.ReceiptTime(time.Now(), at, s.fleet.seen[key])
	if updated {
		s.fleet.seen[key] = now
	}
	s.fleet.mu.Unlock()
	if updated {
		if st := s.fleetStore(); st != nil {
			if err := st.MarkSeen(context.WithoutCancel(ctx), machine, session, now); err != nil && !errors.Is(err, errNoTable) {
				s.logf("mark seen: %v", err)
			}
		}
	}
	return now
}

func markArchivedSessionRead(s *Service, ctx context.Context, row proto.Session) {
	for _, id := range archiveread.ReceiptIDs(row, archiveread.SessionIDOf(row)) {
		recordSessionSeenAt(s, ctx, row.MachineID, id, row.UpdatedAt)
	}
}

func (s *Service) markSeen(ctx context.Context, machine, session string, observedAt ...time.Time) bool {
	row, ok := s.listedSession(machine, session)
	obs, stale := s.agentPrefs().StaleSeenReceiptFor(machine, session, observedAt, row.UpdatedAt, ok)
	if stale {
		return false
	}
	now := s.recordSessionSeen(ctx, machine, session)
	s.agentPrefs().ClearUnreadPromoted(ctx, machine, session, now, obs)
	s.SessionSeen(ctx, SessionSeen{MachineID: machine, SessionID: session, At: now})
	s.publishSessions(machine)
	s.seenToRuntime(machine, session)
	s.markSessionOwnerCardsSeen(ctx, machine, session)
	return true
}

func (s *Service) markSessionRead(ctx context.Context, machine, session string) {
	s.markSeen(ctx, machine, session)
}

// seenToRuntime tells the node of a runtime's session the user saw, while its node lists it as unread (done), #6299: a
// runtime that keeps an unread mark of its own (Paseo's requiresAttention) clears it, so the session is not unread in
// the runtime's own app as well. In the background, best effort; a node too old for it says nothing is known of it.
func (s *Service) seenToRuntime(machine, session string) {
	row, ok := s.nodeSession(machine, session)
	if !ok || row.SourceKind != proto.SourceRuntime || row.Status != proto.StatusDone {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), seenCallTimeout)
		defer cancel()
		err := s.nodeCall(ctx, machine, deviceSessionSeen, map[string]any{"session_id": session}, nil)
		var re *rpc.Error
		if err != nil && !(errors.As(err, &re) && strings.HasPrefix(re.Message, "unknown method")) {
			s.logf("seen %s on %s: %v", session, machine, err)
		}
	}()
}
