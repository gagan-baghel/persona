package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A card that asks the user only comes from a structured ask: ask_user, an Agent's own question (AskUserQuestion, a
// terminal dialog), or a permission or approval request. Nothing reads a reply's prose into one (workByModel). These
// are an assistant conversation the user opened themselves, as a morning briefing is, not the main one.

func proseReplyRig(t *testing.T, reply string) (*Service, *fakeHub) {
	t.Helper()
	s, f := workService(t)
	c := stopped("brief", reply)
	c.Assistant, c.UpdatedAt = true, time.Now().UTC()
	f.sessions["box"] = []proto.Session{c}
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		return map[string]any{"items": []proto.Item{
			{Role: "user", Kind: proto.KindText, Text: "Prepare the notes for today's meeting."},
			{Role: "assistant", Kind: proto.KindText, Text: reply},
		}}, nil
	})
	return s, f
}

func TestAssistantProseReplyNeverAsks(t *testing.T) {
	replies := []string{
		"So whether to resend the list is settled. The point worth raising is whether old marks should refresh on a rerun, or every rerun repeats the work.",
		"Shall I publish the update?",
		"Do you want me to push it to beta now? Option A: now. Option B: tomorrow.",
		"Please confirm which environment to use.",
		"The update is deployed.",
	}
	ss, fs := make([]*Service, len(replies)), make([]*fakeHub, len(replies)) // a service and hub of its own for each
	for i, reply := range replies {
		ss[i], fs[i] = proseReplyRig(t, reply)
		ss[i].TurnEnded(context.Background(), SessionRef{MachineID: "box", SessionID: "brief"})
	}
	time.Sleep(300 * time.Millisecond) // sleep-ok: one wait for all, as long as each had; a check that nothing happens: TurnEnded's hooks run on untracked goroutines and settle timers, with nothing to wait on
	for i, reply := range replies {
		t.Run(reply, func(t *testing.T) {
			s, f, ctx := ss[i], fs[i], context.Background()
			if cards := s.workCards(); len(cards) != 0 {
				t.Fatalf("a reply's prose became a card: %+v", cards)
			}
			if asks := s.pendingQuestions(); len(asks) != 0 {
				t.Fatalf("a reply's prose became a question: %+v", asks)
			}
			if snap := s.snapshotWithCards(ctx); len(snap.Interactions) != 0 {
				t.Fatalf("a reply's prose reached the snapshot: %+v", snap.Interactions)
			}
			if report := s.workReport(ctx); len(report.Sessions) != 0 {
				t.Fatalf("a reply's prose became pending work: %+v", report.Sessions)
			}
			if got := f.pushed(); len(got) != 0 {
				t.Fatalf("a reply's prose was pushed: %v", got)
			}
			if got := f.sentToAgents(); len(got) != 0 {
				t.Fatalf("a reply's prose woke the conversation: %v", got)
			}
			// Nor does the next round's context nudge the assistant to turn its own prose into a card.
			out := s.contextResult(ctx, ContextParams{MachineID: "box", SessionID: "brief"}, "Live snapshot", "", true)
			if strings.Contains(out.Text, "ask_user") {
				t.Fatalf("the next context was told to ask: %s", out.Text)
			}
		})
	}
}

// A scheduled patrol closed on this statement; the conversation_reply classifier of builds before #22124 read its
// 要不要 as a question to the user, opened a card, and kept it through the next turn and after the conversation moved
// on (#22188). It leaves the decision to someone else: no card, no question, then or after the next turn.
func TestAssistantStatementLeavingTheDecisionToOthersNeverCards(t *testing.T) {
	s, f := proseReplyRig(t, "它的独立验收判定是「不通过」，报告已经交给负责人。要不要返工，由负责人决定。")
	ctx := context.Background()
	s.TurnEnded(ctx, SessionRef{MachineID: "box", SessionID: "brief"})
	time.Sleep(300 * time.Millisecond) // sleep-ok: a check that nothing happens; TurnEnded's hooks run on untracked goroutines and settle timers, with nothing to wait on
	if cards, asks := s.workCards(), s.pendingQuestions(); len(cards) != 0 || len(asks) != 0 {
		t.Fatalf("the statement became a card %+v or a question %+v", cards, asks)
	}
	s.workStarted(ctx, "box", "brief", time.Now()) // the next scheduled turn starts
	f.mu.Lock()
	f.sessions["box"][0].UpdatedAt = time.Now().Add(time.Minute) // and ends: the conversation moved on
	f.mu.Unlock()
	s.cardTick(ctx, s.newWorkView(ctx), [2]string{"box", "brief"}, time.Now())
	if cards, asks := s.workCards(), s.pendingQuestions(); len(cards) != 0 || len(asks) != 0 {
		t.Fatalf("after the next turn: card %+v, question %+v", cards, asks)
	}
}

func TestAssistantStructuredAskStillReachesTheUser(t *testing.T) {
	s, _ := proseReplyRig(t, "Here is what I found.")
	ctx := context.Background()
	if _, err := s.toolAskUser(ctx, "box", "brief", json.RawMessage(`{"prior_decision":"none","new_context":"new case","questions":[{"recommend":"Yes","question":"Publish the update?"}],"why_owner":"irreversible","wait":false}`)); err != nil {
		t.Fatal(err)
	}
	asks := s.pendingQuestions()
	if len(asks) != 1 || asks[0].SessionID != "brief" || asks[0].ToolName != "ask_user" {
		t.Fatalf("ask_user did not reach the user: %+v", asks)
	}
	if len(s.workCards()) != 0 {
		t.Fatal("a structured ask became an inferred card too")
	}
}

// An Agent's own question and a permission request reach the user from the user-opened assistant chat and from a
// coding Agent's session alike.
func TestAgentStructuredQuestionAndPermissionStillReachTheUser(t *testing.T) {
	for _, sid := range []string{"brief", "agent"} {
		for _, ix := range []proto.Interaction{
			{ID: "agent-question", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: "Which build?", Options: []proto.QuestionOption{{Label: "A"}, {Label: "B"}}}}},
			{ID: "agent-permission", Kind: proto.IxPermission, OutwardWrite: true, Summary: "Run the deploy script"},
		} {
			t.Run(sid+"/"+ix.ID, func(t *testing.T) {
				s, f := proseReplyRig(t, "Here is what I found.")
				f.mu.Lock()
				f.sessions["box"] = append(f.sessions["box"], stopped("agent", "Here is what I found."))
				f.mu.Unlock()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ix.MachineID, ix.SessionID, ix.ExpiresAt = "box", sid, time.Now().Add(time.Minute)
				go func() { _, _ = s.waitInteraction(ctx, ix) }()
				waitFor(t, ix.ID, func() bool { _, ok := s.pendingIx(ix.ID); return ok })
				if len(s.workCards()) != 0 {
					t.Fatal("a structured ask became an inferred card too")
				}
			})
		}
	}
}
