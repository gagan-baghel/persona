//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func TestInvestigationCurrentReportCancellation(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		name := "unconfirmed"
		if confirmed {
			name = "confirmed_unresolved"
		}
		t.Run(name, func(t *testing.T) {
			s, todo := findingTask(t, nil)
			report := reportFindings(t, s, todo, []investigationFinding{investigateLogs})
			if confirmed {
				if _, err := confirmTestFindings(s, todo.ID, report.Version); err != nil {
					t.Fatal(err)
				}
			}
			before := todoNow(s, todo.ID).Supervision.Investigation.clone()
			if _, err := reviewErr(s, todo.ID, map[string]any{"verdict": reviewAccepted, "user_check": true}); err == nil {
				t.Fatal("unresolved findings must still block acceptance")
			}
			if _, err := reviewErr(s, todo.ID, map[string]any{"verdict": reviewCancelled, "note": "The owner chose to stop this investigation without further work."}); err != nil {
				t.Fatalf("cancel current investigation: %v", err)
			}
			got := todoNow(s, todo.ID)
			if got.DoneAt == nil || got.DoneBy != db.DoneByCancelled {
				t.Fatalf("not cancelled: %+v", got)
			}
			if !reflect.DeepEqual(before, got.Supervision.Investigation) {
				t.Fatal("cancellation changed findings")
			}
		})
	}
}

func TestTodoGetInvestigationReportReadable(t *testing.T) {
	s, todo := findingTask(t, nil)
	reportFindings(t, s, todo, []investigationFinding{investigateLogs})
	for _, stale := range []bool{false, true} {
		if stale {
			s.supervisedWorking(context.Background(), todoNow(s, todo.ID))
		}
		before := todoNow(s, todo.ID).Supervision.Investigation.clone()
		raw, _ := json.Marshal(map[string]any{"id": todo.ID})
		out, err := s.toolTodoGet(context.Background(), "", "conv1", raw)
		if err != nil {
			t.Fatal(err)
		}
		_, body, ok := strings.Cut(out, "investigation_findings: ")
		if !ok {
			t.Fatal("todo_get omitted investigation findings")
		}
		body, _, _ = strings.Cut(body, "\n")
		var got investigationFindings
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, &got) {
			t.Fatalf("findings read lost fields: got %+v, want %+v", &got, before)
		}
		if !reflect.DeepEqual(before, todoNow(s, todo.ID).Supervision.Investigation) {
			t.Fatal("reading findings mutated them")
		}
	}
}

func TestInvestigationCancellationKeepsReceivedFindingGuard(t *testing.T) {
	ctx := context.Background()
	s, parent := findingTask(t, nil)
	report := reportFindings(t, s, parent, []investigationFinding{investigateLogs})
	receiver, err := s.newTodo(ctx, investigateLogs.Next, "", "conv1", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.superviseTodo(ctx, receiver.ID, "conv1", []string{investigateLogs.Next}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := confirmTestFindings(s, parent.ID, report.Version, findingDisposition{ID: investigateLogs.ID, FollowUp: receiver.ID}); err != nil {
		t.Fatal(err)
	}
	// Even a receiver with its own current report must finish the action it received.
	if _, _, err := s.updateSupervision(ctx, receiver.ID, func(v *Supervision) bool {
		v.Investigation = report.clone()
		v.Investigation.Round = v.Round
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewErr(s, receiver.ID, map[string]any{"verdict": reviewCancelled, "note": "Stop this investigation"}); err == nil {
		t.Fatal("cancellation hid an unresolved finding received from another investigation")
	}
	if todoNow(s, receiver.ID).DoneAt != nil {
		t.Fatal("receiver closed despite an unresolved handoff")
	}
}
