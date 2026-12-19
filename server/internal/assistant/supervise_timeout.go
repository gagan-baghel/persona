package assistant

import (
	"context"
	"fmt"
	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	"slices"
	"time"
)

// supervisorRelayEscalateAfter bounds how long an actionable supervision relay waits for an assigned Assistant
var supervisorRelayEscalateAfter = 30 * time.Minute

type staleSupervisorRelay struct {
	to  string
	msg relayMsg
}

// escalateStaleSupervisorRelays covers queues whose recipient cannot appear in an ordinary session-list drain.
func (s *Service) escalateStaleSupervisorRelays(ctx context.Context, now time.Time) {
	here := s.settings(ctx)
	if here.Main == "" || here.MachineID == "" {
		return
	}
	b := &s.relays
	b.mu.Lock()
	if !s.relayLocked(ctx) {
		b.mu.Unlock()
		return
	}
	var stale []staleSupervisorRelay
	for to, queue := range b.st.Queue {
		if to == here.Main || to == here.BackgroundSupervisor || b.draining[to] || b.replacingLocked(to) {
			continue
		}
		for _, msg := range queue {
			if msg.Tool != superviseTool || msg.Withdrawn || !msg.TriedAt.IsZero() || !msg.DoubtedAt.IsZero() || msg.Looks != 0 || !msg.LookAfter.IsZero() || msg.Due.After(now) || !b.doubted[relayMsgID(to, msg)].IsZero() {
				continue
			}
			signals, structured := decodeDigestSignals(msg.Signals)
			if !structured || len(signals) == 0 || !slices.ContainsFunc(signals, func(g superviseSignal) bool { return g.waitsOnDecision() }) {
				continue // informational-only messages never become a new decision for main
			}
			queuedAt := msg.QueuedAt
			if queuedAt.IsZero() {
				queuedAt = msg.At // queues written before QueuedAt was persisted still have their original timestamp
			}
			if queuedAt.IsZero() || now.Sub(queuedAt) < supervisorRelayEscalateAfter {
				continue
			}
			stale = append(stale, staleSupervisorRelay{to: to, msg: msg})
		}
	}
	b.mu.Unlock()
	if len(stale) == 0 {
		return
	}
	var ids []string
	for _, item := range stale {
		ids = append(ids, item.to)
	}
	list, missing := supervisequeue.MissingSupervisors(ctx, here.MachineID, s.assistantMachines(ctx, here), ids, s.sessions, s.canonical, func(id string) (string, string) {
		home := s.directionMachine(ctx, here, id)
		if seat, _ := s.activeSupervisor(ctx, id); seat.IsSpace() {
			return home, s.logicalExecutionMachine(ctx, home, id)
		}
		return home, home
	})
	changed := false
	for _, candidate := range stale {
		if !missing[candidate.to] {
			continue
		}
		to := candidate.to
		_, _, keep := s.recheckQueuedDigestAt(ctx, to, candidate.msg, true, func(g superviseSignal) (superviseSignal, bool) {
			if !g.waitsOnDecision() {
				return g, false // keep progress and other informational entries with their assigned supervisor
			}
			if s.recheckDigestTarget(ctx, here, g) != to {
				return g, false // a reassignment follows current routing, not the old recipient's timeout
			}
			why := fmt.Sprintf("Its assigned supervisor conversation %s could not receive this supervision within %s; take over the worker's follow-up (%s: %s).", short(to), supervisorRelayEscalateAfter, g.Kind, clip(oneLine(g.Detail), 300))
			seat, _ := s.activeSupervisor(ctx, to)
			if s.privateSupervisor(ctx, seat.Space) {
				why = sigDecide
			}
			return superviseSignal{Todo: g.Todo, SpaceSlug: seat.Space, RaisedBy: to, Kind: sigDecide, To: here.Main, Unreachable: true, Recipient: to, Key: "supervisor-unreachable@" + g.Todo + "@" + g.Kind + "@" + g.Key, Detail: why, At: g.At}, true
		})
		changed = changed || !keep
	}
	if changed {
		// A missing source has no list event of its own. Deliver to main (or a newly assigned recipient) from its list.
		mainMachine := here.mainRouteMachine()
		if s.sameMachine(mainMachine, here.MachineID) {
			s.drainRelays(here.MachineID, list)
		} else if mainList, err := s.sessions(ctx, mainMachine); err == nil {
			s.drainRelays(mainMachine, mainList)
		}
	}
}
