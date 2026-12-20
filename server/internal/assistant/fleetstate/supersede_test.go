package fleetstate

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSupersededRule(t *testing.T) {
	cases := []struct {
		name      string
		closed    bool
		detached  bool
		successor bool
		want      bool
	}{
		{name: "done todo", closed: true, want: true},
		{name: "cancelled todo", closed: true, want: true},
		{name: "reassigned to a new active agent", detached: true, successor: true, want: true},
		{name: "released without successor stays", detached: true, want: false},
		{name: "active link keeps needs you", want: false},
		{name: "active link with a parallel worker keeps needs you", successor: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Superseded(tc.closed, tc.detached, tc.successor); got != tc.want {
				t.Fatalf("Superseded(%v,%v,%v) = %v, want %v",
					tc.closed, tc.detached, tc.successor, got, tc.want)
			}
		})
	}
}

func hasKey(keys map[[2]string]struct{}, machine, session string) bool {
	_, ok := keys[[2]string{machine, session}]
	return ok
}

func task(closed bool, agents ...OwnedAgent) OwnedTask {
	return NewOwnedTask(closed, agents)
}

func agent(machine, session string, active bool) OwnedAgent {
	return NewOwnedAgent(machine, session, active)
}

// The four mandated fault-injection scenarios, plus the cross-to-do protection.
func TestSupersededKeysScenarios(t *testing.T) {
	const m = "box"
	t.Run("reassigned", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{task(false,
			agent(m, "old", false), // released
			agent(m, "new", true),
		)})
		if !hasKey(keys, m, "old") {
			t.Fatalf("reassigned old session must be superseded: %+v", keys)
		}
		if hasKey(keys, m, "new") {
			t.Fatalf("the active successor must stay: %+v", keys)
		}
	})
	t.Run("closed", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{task(true, agent(m, "done-agent", true))})
		if !hasKey(keys, m, "done-agent") {
			t.Fatalf("closed todo session must be superseded: %+v", keys)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{task(true, agent(m, "cancel-agent", true))})
		if !hasKey(keys, m, "cancel-agent") {
			t.Fatalf("cancelled todo session must be superseded: %+v", keys)
		}
	})
	t.Run("active open todo stays", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{task(false, agent(m, "active", true))})
		if hasKey(keys, m, "active") {
			t.Fatalf("active open todo session must stay: %+v", keys)
		}
	})
	t.Run("detached without successor stays", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{task(false, agent(m, "orphan", false))})
		if hasKey(keys, m, "orphan") {
			t.Fatalf("detached link without a successor must stay: %+v", keys)
		}
	})
	t.Run("reused on another open todo stays", func(t *testing.T) {
		keys := SupersededKeys([]OwnedTask{
			task(true, agent(m, "reused", false)),
			task(false, agent(m, "reused", true)),
		})
		if hasKey(keys, m, "reused") {
			t.Fatalf("session actively owning another open todo must stay: %+v", keys)
		}
	})
}

func TestDowngradeStateLeavesNeedsYou(t *testing.T) {
	seen := time.Now()
	waiting := proto.Session{Status: proto.StatusBlocked, PendingInteractions: 1}
	if got := AgentState(waiting, seen); got != proto.StateNeedsYou {
		t.Fatalf("precondition: AgentState = %q, want needs_you", got)
	}
	if got := DowngradeState(waiting, seen); got == proto.StateNeedsYou {
		t.Fatalf("DowngradeState still reports needs_you: %q", got)
	}
	working := proto.Session{Status: proto.StatusWorking}
	if got := DowngradeState(working, seen); got != proto.StateWorking {
		t.Fatalf("working state changed to %q", got)
	}
	// A stale blocked terminal settles to a definite resting state, not unknown.
	blocked := proto.Session{Status: proto.StatusBlocked, UpdatedAt: seen.Add(-time.Hour)}
	if got := DowngradeState(blocked, seen); got != proto.StateIdle {
		t.Fatalf("stale blocked downgrade = %q, want idle", got)
	}
}

func TestOwnedTimesAreSnapshots(t *testing.T) {
	at := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	closed, released, dismissed := at, at.Add(time.Minute), at.Add(2*time.Minute)
	tasks := []OwnedTask{
		NewOwnedTaskAt(true, &closed, []OwnedAgent{NewOwnedAgentAt("m", "done", nil, nil)}),
		NewOwnedTaskAt(false, &closed, []OwnedAgent{NewOwnedAgentAt("m", "retry", nil, nil)}),
		NewOwnedTaskAt(false, nil, []OwnedAgent{
			NewOwnedAgentAt("m", "released", &released, &dismissed),
			NewOwnedAgentAt("m", "dismissed", nil, &dismissed),
			NewOwnedAgentAt("m", "successor", nil, nil),
		}),
	}
	closed, released, dismissed = time.Time{}, time.Time{}, time.Time{}
	got := SupersededCutoffs(tasks)
	if len(got) != 3 || got[[2]string{"m", "done"}] != at ||
		got[[2]string{"m", "released"}] != at.Add(time.Minute) ||
		got[[2]string{"m", "dismissed"}] != at.Add(2*time.Minute) {
		t.Fatalf("task changes affected snapshot: %v", got)
	}
}

func TestVisiblePendingCardsAtCutoff(t *testing.T) {
	at := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	cutoffs := map[[2]string]time.Time{{"m", "s"}: at}
	cards := []proto.Interaction{
		{ID: "old", MachineID: "alias", SessionID: "s", CreatedAt: at},
		{ID: "new", MachineID: "alias", SessionID: "s", CreatedAt: at.Add(time.Second)},
		{ID: "hidden", MachineID: "alias", SessionID: "private", CreatedAt: at},
		{ID: "other", MachineID: "other", SessionID: "s", CreatedAt: at},
	}
	told := map[string]bool{"old": true, "new": true, "hidden": true}
	canonical := func(machine string) string {
		if machine == "alias" {
			return "m"
		}
		return machine
	}
	hidden := func(machine, session string) bool { return machine == "alias" && session == "private" }
	got, visible := VisiblePendingCards(cards, told, cutoffs, nil, canonical, hidden)
	if len(got) != 2 || got[0].ID != "new" || got[1].ID != "other" || len(visible) != 1 || !visible["new"] {
		t.Fatalf("visible cards %v and told IDs %v", got, visible)
	}
}
