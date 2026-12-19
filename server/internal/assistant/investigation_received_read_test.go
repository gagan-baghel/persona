//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func receivedFindingReadFixture(t *testing.T, supervised bool) (*Service, Todo, Todo) {
	t.Helper()
	ctx := context.Background()
	s, parent := findingTask(t, nil)
	reportFindings(t, s, parent, []investigationFinding{{
		ID: "source-gap", Summary: strings.Repeat("summary ", 23),
		Next: strings.Repeat("next action ", 16), Source: strings.Repeat("source evidence ", 30),
	}})
	receiver, err := s.newTodo(ctx, "Follow-up", "", "conv1", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if supervised {
		if err := s.superviseTodo(ctx, receiver.ID, "conv1", []string{"Handle the finding"}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.updateSupervision(ctx, parent.ID, func(v *Supervision) bool {
		v.Investigation.Items[0].Disposition = findingDisposition{ID: "source-gap", FollowUps: []string{receiver.ID, "todo_other_followup"}}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	return s, todoNow(s, parent.ID), todoNow(s, receiver.ID)
}

func TestTodoGetReceivedInvestigationFindings(t *testing.T) {
	for _, supervised := range []bool{false, true} {
		name := "no_supervision"
		if supervised {
			name = "no_own_investigation"
		}
		t.Run(name, func(t *testing.T) {
			s, parent, receiver := receivedFindingReadFixture(t, supervised)
			if len(receiver.Agents) != 0 || receiver.Supervision != nil && receiver.Supervision.Investigation != nil {
				t.Fatal("fixture must have no agents or own investigation")
			}
			before := parent.Supervision.Investigation.clone()
			raw, _ := json.Marshal(map[string]any{"id": receiver.ID})
			out, err := s.toolTodoGet(context.Background(), "", "conv1", raw)
			if err != nil {
				t.Fatal(err)
			}
			_, body, ok := strings.Cut(out, "received_investigation_findings: ")
			if !ok {
				t.Fatal("todo_get omitted received investigation findings")
			}
			body, _, _ = strings.Cut(body, "\n")
			// Decode the wire field names independently of the implementation's tags.
			var got []struct {
				ParentID  string          `json:"parent_todo_id"`
				FindingID string          `json:"finding_id"`
				Finding   recordedFinding `json:"finding"`
			}
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].ParentID != parent.ID || got[0].FindingID != before.Items[0].ID || !reflect.DeepEqual(got[0].Finding, before.Items[0]) {
				t.Fatalf("incomplete received finding projection: %s", body)
			}
			for _, hint := range []string{"parent to-do's supervisor", "findings_review", "owner_drop_decision_id"} {
				if !strings.Contains(out, hint) {
					t.Fatalf("missing disposition guidance %q", hint)
				}
			}
			if !reflect.DeepEqual(before, todoNow(s, parent.ID).Supervision.Investigation) {
				t.Fatal("read mutated parent findings")
			}
			yes := true
			if _, err := s.editTodo(context.Background(), receiver.ID, db.TodoEdit{Done: &yes}); err == nil {
				t.Fatal("reading the projection bypassed the received-finding close guard")
			}
			if todoNow(s, receiver.ID).DoneAt != nil {
				t.Fatal("receiver was closed")
			}
		})
	}
}

func TestReceivedInvestigationCloseErrorIdentifiesSource(t *testing.T) {
	s, parent, receiver := receivedFindingReadFixture(t, false)
	err := s.receivedFindingsCloseError(receiver, nil)
	if err == nil {
		t.Fatal("unresolved received finding did not block closing")
	}
	for _, lang := range i18n.Langs {
		text := i18n.Localize(err, lang)
		for _, want := range []string{parent.ID, parent.Supervision.Investigation.Items[0].ID, parent.Supervision.Investigation.Items[0].Summary} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s close error missing source %q: %s", lang, want, text)
			}
		}
	}
}
