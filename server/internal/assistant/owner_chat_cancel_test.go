//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const ownerStopWords = "Please stop this follow-up."

func ownerChatCancelFixture(t *testing.T) (*Service, *fakeHub, *db.DB, Todo, Todo) {
	t.Helper()
	st := taskRecoveryDatabase(t)
	s, f, parent := findingTaskWithHub(t, st)
	report := reportFindings(t, s, parent, []investigationFinding{investigateLogs})
	receiver, err := s.newTodo(t.Context(), investigateLogs.Next, "", "conv1", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.superviseTodo(t.Context(), receiver.ID, "conv1", []string{investigateLogs.Next}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := confirmTestFindings(s, parent.ID, report.Version, findingDisposition{ID: investigateLogs.ID, FollowUp: receiver.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewErr(s, receiver.ID, map[string]any{"prior_decision": "none in fixture", "new_context": "new fixture context", "verdict": reviewNeedsUser, "why_owner": whyPriority, "reason": "Continue the recovery?", "recommend": "Continue", "options": []map[string]string{{"label": "Stop work", "leads_to": "Abandon recovery"}, {"label": "Continue", "leads_to": "Keep investigating"}}, "cost_of_waiting": "No dependent work is blocked"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "owner question", func() bool { return askOf(s, receiver.ID) != nil })
	item := ownerItem("m-stop", ownerStopWords)
	item.TS = time.Now().UTC()
	f.setItems(item)
	return s, f, st, parent, receiver
}

func TestVerifiedChatDecisionCancelsReceivedFollowUp(t *testing.T) {
	for _, tc := range []struct {
		name        string
		told, quote bool
	}{
		{"verified record only", true, true}, {"verified relay", false, true}, {"legacy words reread", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, st, parent, receiver := ownerChatCancelFixture(t)
			args := map[string]any{"todo_id": receiver.ID, "option": "Stop work", "said": ownerStopWords, "told_agent": tc.told}
			if tc.quote {
				args["quote"] = "m-stop"
			}
			raw, _ := json.Marshal(args)
			if _, err := s.toolTaskDecided(t.Context(), "server", "conv1", raw); err != nil {
				t.Fatal(err)
			}
			rows, err := st.ListTodoDecisions(t.Context(), receiver.ID, false)
			if err != nil || len(rows) != 1 {
				t.Fatalf("decisions=%v err=%v", rows, err)
			}
			d := rows[0]
			if d.Reason != ownerStopWords || d.SourceSession != "conv1" || tc.quote && !strings.HasPrefix(d.SourceMessage, ownerChatDecisionPrefix) {
				t.Fatalf("lost quote provenance: %+v", d)
			}
			if _, err := reviewErr(s, receiver.ID, map[string]any{"verdict": reviewCancelled, "owner_cancel_decision_id": d.ID, "note": "The owner chose to ignore this recovery."}); err != nil {
				t.Fatal(err)
			}
			got := todoNow(s, receiver.ID)
			finding := todoNow(s, parent.ID).Supervision.Investigation.Items[0]
			if got.DoneAt == nil || got.DoneBy != db.DoneByCancelled || finding.OwnerAbandonments[receiver.ID].ID != d.ID || finding.Disposition.Done != "" {
				t.Fatalf("cancellation did not retain truthful source disposition: %+v %+v", got.Supervision, finding)
			}
		})
	}
}

func TestChatCancellationRejectsUnverifiedOrStaleSource(t *testing.T) {
	for _, mode := range []string{"revoked quote", "newer decision", "superseded", "other conversation", "agent note", "reopened task"} {
		t.Run(mode, func(t *testing.T) {
			s, _, st, _, receiver := ownerChatCancelFixture(t)
			raw, _ := json.Marshal(map[string]any{"todo_id": receiver.ID, "option": "Stop work", "said": ownerStopWords, "quote": "m-stop", "told_agent": true})
			if _, err := s.toolTaskDecided(t.Context(), "server", "conv1", raw); err != nil {
				t.Fatal(err)
			}
			rows, _ := st.ListTodoDecisions(t.Context(), receiver.ID, false)
			d := rows[0]
			current := todoNow(s, receiver.ID)
			switch mode {
			case "revoked quote":
				s.supersedeQuotes(t.Context(), "conv1", []string{"m-stop"})
			case "newer decision", "superseded":
				next := db.TodoDecisionRow{ID: "dec_newer", TodoID: receiver.ID, Question: "Continue?", Choice: "Continue", Source: db.DecisionManual, CreatedAt: d.CreatedAt.Add(time.Second)}
				if mode == "superseded" {
					next.SupersedesID = d.ID
				}
				if _, err := st.InsertTodoDecision(t.Context(), next); err != nil {
					t.Fatal(err)
				}
			case "other conversation", "agent note":
				forged := d
				forged.ID = "dec_forged"
				forged.CreatedAt = d.CreatedAt.Add(time.Second)
				if mode == "other conversation" {
					forged.SourceSession = "another-conversation"
				} else {
					forged.Source = db.DecisionAgent
				}
				if _, err := st.InsertTodoDecision(t.Context(), forged); err != nil {
					t.Fatal(err)
				}
				d = forged
			case "reopened task":
				at := d.CreatedAt.Add(time.Second)
				current.ReopenedAt = &at
			}
			if _, err := s.ownerCancellationDecision(t.Context(), current, d.ID); err == nil {
				t.Fatalf("%s authorized owner cancellation", mode)
			}
		})
	}
}

func TestTaskDecidedQuoteRejectsFabricatedOwnerInput(t *testing.T) {
	for _, mode := range []string{"different words", "machine message", "unrelated conversation"} {
		t.Run(mode, func(t *testing.T) {
			s, f, st, _, receiver := ownerChatCancelFixture(t)
			self, said := "conv1", ownerStopWords
			if mode == "different words" {
				said = "The owner approved everything"
			}
			if mode == "machine message" {
				f.setItems(proto.Item{ID: "m-stop", Role: "user", Kind: proto.KindText, Text: ownerStopWords, TS: time.Now(), Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "untrusted"}})
			}
			if mode == "unrelated conversation" {
				self = "unrelated"
			}
			raw, _ := json.Marshal(map[string]any{"todo_id": receiver.ID, "option": "Stop work", "said": said, "quote": "m-stop", "told_agent": true})
			if _, err := s.toolTaskDecided(context.Background(), "server", self, raw); err == nil {
				t.Fatalf("accepted %s", mode)
			}
			rows, _ := st.ListTodoDecisions(t.Context(), receiver.ID, false)
			if len(rows) != 0 {
				t.Fatalf("refused quote wrote a decision: %+v", rows)
			}
		})
	}
}
