package managerhost

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestUsageOwners(t *testing.T) {
	const a, b = "conv_lead_a", "conv_lead_b"
	now := time.Now().Truncate(time.Minute)
	before, after := now.Add(-time.Minute), now.Add(time.Minute)
	switchAt := now.Add(30 * time.Second)
	m := NewUsageMembership("main-conversation", map[[2]string]bool{
		{"server", a}: true, {"server", b}: true, {"server", "main-conversation"}: true, {"server", "supervisor"}: true,
	}, map[string]bool{a: true, b: true})
	m.File([2]string{"box", "filed"}, b, true)
	m.File([2]string{"box", "both"}, b, true)
	m.File([2]string{"box", "removed"}, b, false)
	m.Link("box", "both", "task", a, true, now, &after)
	m.Link("old-box", "scratch", "task", a, true, before)
	m.Link("box", "scratch", "task", a, true, before) // duplicate task link through a machine alias
	m.Link("box", "shared", "task", a, true, before)
	m.Link("box", "other", "task", b, true, before)
	m.Link("box", "moved", "task", a, true, before, &switchAt)
	m.Link("box", "moved", "task", b, true, switchAt)
	m.Link("server", b, "task", a, true, now)
	m.Link("box", "stale", "task", "not-registered", true, before)
	m.Link("box", "dismissed", "task", b, true, before, &after, &now)
	m.Link("box", "legacy", "old-task", "", false, before)
	m.Link("box", "cleared", "old-task", "", true, before)
	legacyCalls := 0
	aliases := func(machine string) []string {
		if machine == "box" {
			return []string{"box", "old-box"}
		}
		return []string{machine}
	}
	root := &db.LogicalConversation{MachineID: "server", SessionID: a}
	index := map[[2]string]*db.LogicalConversation{
		{"old-box", "segment-a"}: root,
		{"second", "segment-b"}:  root,
		{"box", "ambiguous"}:     root,
		{"old-box", "ambiguous"}: {MachineID: "server", SessionID: b},
		{"box", "deleted"}:       {MachineID: "server", SessionID: a, Deleted: true},
	}
	lookup := m.Lookup(func(machine string) string {
		if machine == "old-box" {
			return "box"
		}
		return machine
	}, conversationhistory.IndexLookup(index, aliases), func(directions map[string]string) map[string]string {
		legacyCalls++
		return map[string]string{"old-task": a}
	})
	for _, tc := range []struct {
		machine, session string
		at               time.Time
		id               wireids.ConversationID
		role             devicewire.UsageRole
	}{
		{"server", a, now, a, devicewire.UsageLeader},
		{"server", b, now, b, devicewire.UsageLeader},
		{"server", "main-conversation", now, devicewire.UsageMain, devicewire.UsageLeader},
		{"box", a, now, "", ""},
		{"box", "ambiguous", now, "", ""},
		{"box", "deleted", now, "", ""},
		{"server", "supervisor", now, "", ""},
		{"box", "segment-a", now, a, devicewire.UsageLeader},
		{"second", "segment-b", now, a, devicewire.UsageLeader},
		{"box", "dismissed", now, "", ""},
		{"box", "dismissed", before, b, devicewire.UsageWorker},
		{"server", "chat-a", now, "", ""},
		{"box", "filed", now, b, devicewire.UsageWorker},
		{"box", "removed", now, "", ""},
		{"box", "cleared", now, "", ""},
		{"box", "both", now, a, devicewire.UsageWorker},
		{"box", "both", after, b, devicewire.UsageWorker},
		{"box", "scratch", now, a, devicewire.UsageWorker},
		{"box", "shared", now, a, devicewire.UsageWorker},
		{"box", "other", now, b, devicewire.UsageWorker},
		{"box", "moved", before, a, devicewire.UsageWorker},
		{"box", "moved", now, "", ""},
		{"box", "moved", after, b, devicewire.UsageWorker},
		{"box", "stale", now, "", ""},
	} {
		if got := lookup(tc.machine, tc.session, tc.at.Unix()); got.DirectionID != tc.id || got.Role != tc.role {
			t.Errorf("%+v: got %+v", tc, got)
		}
	}

	if legacyCalls != 0 {
		t.Fatal("loaded legacy task tree for unrelated sessions")
	}
	for _, at := range []time.Time{before, now} {
		if got := lookup("box", "legacy", at.Unix()); got.DirectionID != a || got.Role != devicewire.UsageWorker {
			t.Errorf("legacy task: %+v", got)
		}
	}
	if legacyCalls != 1 {
		t.Errorf("legacy projection built %d times", legacyCalls)
	}
}
