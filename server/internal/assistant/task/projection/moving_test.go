package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// MovingWithin decides whether a task past a deadline the hub derived from its estimate still counts as moving, so
// the overdue check holds back (only for a derived deadline; an explicit one is the caller's to keep).
func TestMovingWithin(t *testing.T) {
	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	window := time.Hour
	recent, stale := now.Add(-10*time.Minute), now.Add(-2*time.Hour)
	working := func(at time.Time) proto.Session {
		return proto.Session{Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: at}
	}
	idle := func(at time.Time) proto.Session {
		return proto.Session{Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: at}
	}
	for _, tc := range []struct {
		name     string
		agents   []proto.Session
		progress []time.Time
		want     bool
	}{
		{"working with recent session activity", []proto.Session{working(recent)}, nil, true},
		{"working with a recent progress report", []proto.Session{working(stale)}, []time.Time{stale, recent}, true},
		{"working with a recently linked agent", []proto.Session{working(stale)}, []time.Time{recent}, true},
		{"working but silent past the window", []proto.Session{working(stale)}, []time.Time{stale}, false},
		{"exactly at the window is silent", []proto.Session{working(now.Add(-window))}, nil, false},
		{"stopped agent with recent progress", []proto.Session{idle(recent)}, []time.Time{recent}, false},
		{"offline agent with live background work", []proto.Session{func() proto.Session {
			c := working(recent)
			c.Status = proto.StatusOffline
			c.Subagents = []proto.Subagent{{Running: true}}
			return c
		}()}, []time.Time{recent}, false},
		{"stopped agent with a running workflow", []proto.Session{func() proto.Session {
			c := idle(stale)
			c.Workflows = []proto.Workflow{{Status: proto.WorkflowRunning}}
			return c
		}()}, nil, true},
		{"stopped agent with a running subagent", []proto.Session{func() proto.Session {
			c := idle(stale)
			c.Subagents = []proto.Subagent{{Running: true}}
			return c
		}()}, nil, true},
		{"stopped agent with a live monitor", []proto.Session{func() proto.Session {
			c := idle(stale)
			until := now.Add(time.Hour)
			c.Background = []proto.BackgroundTask{{Kind: "monitor", ExpiresAt: &until}}
			return c
		}()}, nil, true},
		{"stopped agent with an expired monitor", []proto.Session{func() proto.Session {
			c := idle(stale)
			until := now.Add(-time.Minute)
			c.Background = []proto.BackgroundTask{{Kind: "monitor", ExpiresAt: &until}}
			return c
		}()}, nil, false},
		{"one working agent among stopped ones", []proto.Session{idle(stale), working(recent)}, nil, true},
		{"no agents, recent progress", nil, []time.Time{recent}, false},
		{"no agents at all", nil, nil, false},
	} {
		if got := MovingWithin(tc.agents, tc.progress, now, window); got != tc.want {
			t.Errorf("%s: MovingWithin = %v, want %v", tc.name, got, tc.want)
		}
	}
}
