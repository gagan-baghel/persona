//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

// The autonomous to-do gate keeps the card for every privacy boundary todoPolicyBlocked knows, not only the origin
// conversation's own space: a to-do linked to a private space, one whose offline supervisor was noted in one, and one
// whose noted spaces cannot be read (failing closed). A plain to-do still runs cardless; guided and model_led keep
// every card.
func TestTodoManageGuardCoversEveryTodoPrivacyBoundary(t *testing.T) {
	st := &driftPolicyTestStore{
		infoCategoryMemStore: &infoCategoryMemStore{trackRegistryStore: &trackRegistryStore{memStore: &memStore{}}},
		spaces:               map[string]string{"lead-offline": SpaceHealth},
	}
	s, _ := newQuietServiceOn(t, st)
	ctx := t.Context()
	now := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.loaded = true
	if s.todos.todos == nil {
		s.todos.todos = map[string]*Todo{}
	}
	s.todos.todos["todo_plain"] = &Todo{ID: "todo_plain", Title: "Water the plants", CreatedAt: now}
	s.todos.todos["todo_linked"] = &Todo{ID: "todo_linked", Title: "Clinic follow-up", CreatedAt: now,
		Spaces: []TodoSpace{{MachineID: "server", Space: SpaceHealth, LinkedAt: now}}}
	s.todos.todos["todo_supervised"] = &Todo{ID: "todo_supervised", Title: "Sleep tracking", CreatedAt: now,
		Supervision: &Supervision{Supervisor: "lead-offline"}}
	s.todos.todos["todo_origin"] = &Todo{ID: "todo_origin", Title: "Lab results", CreatedAt: now, Origin: "lead-offline"}
	s.todos.mu.Unlock()

	card := func(id string) proto.Interaction {
		return proto.Interaction{ID: "ix_" + id, MachineID: "server", SessionID: "main-1", Kind: proto.IxPermission,
			ToolName: "todo_delete", Summary: "Delete a to-do", ToolInput: json.RawMessage(`{"id":"` + id + `"}`)}
	}
	noBoundary := func() bool { return false }
	trusted := autonomy.EvaluateCaller(autonomy.NewCallerContext(settings.OrchestrationAutonomous, "server", "main-1").WithRoles(true, false, false, false))
	guard := s.todoManageGuard(ctx, "server")

	// The old guard read only the origin's policy: it let the linked and the supervised to-do through.
	for _, id := range []string{"todo_linked", "todo_supervised"} {
		if pol := s.todoPolicy(ctx, todoNow(s, id)); pol.ConfirmOutbound || pol.Redact {
			t.Fatalf("%s: the origin policy alone already blocks it, so this case proves nothing", id)
		}
	}
	for _, id := range []string{"todo_linked", "todo_supervised", "todo_origin", "todo_gone"} {
		if g := autonomy.EvaluateTodoManage(trusted, card(id), id, noBoundary, guard); g.Allowed() || g.Reason() != "privacy_space_outbound_protected" {
			t.Errorf("%s: allowed=%v reason=%q, want the card kept for its privacy space", id, g.Allowed(), g.Reason())
		}
	}
	if g := autonomy.EvaluateTodoManage(trusted, card("todo_plain"), "todo_plain", noBoundary, guard); !g.Allowed() {
		t.Fatalf("plain to-do: reason=%q, want it cardless under autonomous", g.Reason())
	}
	if !autonomy.ExecuteTodoManage(ctx, s.autonomyEngine(), s.store(), trusted, card("todo_plain"), "todo_plain", noBoundary, guard) {
		t.Fatal("plain to-do: not run cardless with its audit entry")
	}
	for _, policy := range []string{settings.OrchestrationGuided, settings.LegacyOrchestrationModelLed} {
		caller := autonomy.EvaluateCaller(autonomy.NewCallerContext(policy, "server", "main-1").WithRoles(true, false, false, false))
		if g := autonomy.EvaluateTodoManage(caller, card("todo_plain"), "todo_plain", noBoundary, guard); g.Allowed() || g.Reason() != "policy_not_autonomous" {
			t.Fatalf("%s: allowed=%v reason=%q, want the card kept", policy, g.Allowed(), g.Reason())
		}
	}

	// A noted space that cannot be read fails closed for a supervisor the book has not seen.
	st.spacesErr = errors.New("the database is down")
	s.todos.mu.Lock()
	s.todos.todos["todo_unread"] = &Todo{ID: "todo_unread", Title: "Unread supervisor", CreatedAt: now,
		Supervision: &Supervision{Supervisor: "lead-unseen"}}
	s.todos.mu.Unlock()
	if g := autonomy.EvaluateTodoManage(trusted, card("todo_unread"), "todo_unread", noBoundary, guard); g.Allowed() || g.Reason() != "privacy_space_outbound_protected" {
		t.Fatalf("unreadable noted space: allowed=%v reason=%q, want the card kept", g.Allowed(), g.Reason())
	}
}
