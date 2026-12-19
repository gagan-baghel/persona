//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The background supervisor's rounds: which conversation gets a task's signals, which tools refuse it, and how it asks
// the owner.

// mainOnlySignals are the signals that always stay with the main conversation; their handling needs tools only it
// calls (task_start_screen, task_start_keys, task_retry, conversation_send).
var mainOnlySignals = []string{sigFailed, sigStarted, sigEscalated, sigLeaderStuck, sigTodoReady}

// roundConnectorTools are the round's tools that come with the Lark extension (lark_search) or the lark-cli connector
// (larkcli_search) rather than the assistant's own list.
var roundConnectorTools = []string{"lark_search", "larkcli_search"}

// New task signals stay with main, including every kind a Fresh legacy round can render. Only an explicitly addressed
// old notice goes to the already configured background conversation; main-only signals never change that default.
func TestBackgroundRoundGetsOnlyExplicitLegacySignals(t *testing.T) {
	s, f, todo := newBackgroundService(t)
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "bg1", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	setSettings(t, s, func(v *Settings) { v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = "bg1", "server" })
	cfg := s.settings(context.Background())
	if own := s.ownSupervisor(cfg); own != "conv1" {
		t.Fatalf("new tasks are followed up by %q, not the main conversation", own)
	}
	for _, kind := range append(slices.Clone(mainOnlySignals), backgroundSignals...) {
		if got := s.digestTo(context.Background(), cfg, superviseSignal{Todo: todo.ID, Kind: kind}); got != "conv1" {
			t.Errorf("new %s goes to %q, not the main conversation", kind, got)
		}
	}
	for _, kind := range backgroundSignals {
		if got := s.digestTo(context.Background(), cfg, superviseSignal{Todo: todo.ID, Kind: kind, To: "bg1"}); got != "bg1" {
			t.Errorf("explicit legacy %s goes to %q, not the existing background conversation", kind, got)
		}
	}
	for name, g := range map[string]superviseSignal{
		"a task leader's decision for main":    {Todo: todo.ID, Kind: sigDecide, To: "conv1"},
		"a card held by the legacy background": {Todo: todo.ID, Kind: sigAsk, To: "bg1"},
	} {
		want := "bg1"
		if g.To == "conv1" {
			want = "conv1"
		}
		if got := s.digestTo(context.Background(), cfg, g); got != want {
			t.Errorf("%s goes to %q, want %q", name, got, want)
		}
	}
}

// The start remedies stay the main conversation's: the background supervisor calling them is refused, whatever a round
// lists.
func TestRemedyToolsRefuseTheBackgroundSupervisor(t *testing.T) {
	s, f, todo := newBackgroundService(t)
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "bg1", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	setSettings(t, s, func(v *Settings) { v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = "bg1", "server" })
	call := func(self, name string, args map[string]any) proto.ToolResult {
		raw, _ := json.Marshal(args)
		return s.Tool(context.Background(), ToolCall{Name: name, Arguments: raw, MachineID: "server", SessionID: self})
	}
	for name, args := range map[string]map[string]any{
		"task_start_screen": {"todo_id": todo.ID, "reason": "read the tab"},
		"task_start_keys":   {"todo_id": todo.ID, "keys": []string{"enter"}, "reason": "answer the shell's question"},
		"task_retry":        {"todo_id": todo.ID, "reason": "the shell was answered"},
	} {
		if r := call("bg1", name, args); !r.IsError || !strings.Contains(toolText(r), "only the main conversation") {
			t.Errorf("the background supervisor's %s: error %v, %q", name, r.IsError, toolText(r))
		}
		// The refusal is the caller's: the main conversation gets past it, to the task's own state (its start did not
		// fail here).
		if r := call("conv1", name, args); !r.IsError || strings.Contains(toolText(r), "only the main conversation") || !strings.Contains(toolText(r), todo.ID) {
			t.Errorf("the main conversation's %s: error %v, %q", name, r.IsError, toolText(r))
		}
	}
}

// The background supervisor asks the owner with task_review needs_user, a tool a round lists: the task waits for the
// owner and the main conversation gets the escalated entry. With the Lark bot on the owner gets one decision card with
// the recommendation and the answer says not to ask again; with it off no card goes out, and the answer has the
// background supervisor push what is to decide with notify_user, once: never when the hub's own push already went out.
func TestBackgroundRoundAsksTheOwnerWithNeedsUser(t *testing.T) {
	if !slices.Contains(roundToolNames, "task_review") || !slices.Contains(roundToolNames, "notify_user") {
		t.Fatal("a round does not list task_review and notify_user")
	}
	for _, bot := range []bool{true, false} {
		name := "the bot off"
		if bot {
			name = "the bot on"
		}
		t.Run(name, func(t *testing.T) {
			if bot {
				needsLarkLayer(t)
			}
			var s *Service
			var f *fakeHub
			var todo Todo
			posts := func() []string { return nil }
			if bot {
				s, f, todo, posts, _ = conclusionService(t, false)
				s.noBackground = false
				f.mu.Lock()
				f.made = 100
				f.mu.Unlock()
			} else {
				s, f, todo = newBackgroundService(t)
			}
			waitsForReview(t, s, f, todo.ID, "Two ways: roll out to 10% first, or to everyone.")
			bg := withBackgroundBG1(t, s, f)
			wakeRound(s, superviseSignal{Todo: todo.ID, Kind: sigReview, Key: "legacy-review"})
			waitFor(t, "the background supervisor's message", func() bool { return len(f.noticesTo(bg)) == 1 })

			raw, _ := json.Marshal(map[string]any{"prior_decision": "none in fixture", "new_context": "new fixture context", "todo_id": todo.ID, "verdict": "needs_user",
				"why_owner": "priority", "reason": "Roll out to 10% first or to everyone", "recommend": "10% first",
				"options": []map[string]string{{"label": "10% first", "leads_to": "a day of watching before everyone gets it"},
					{"label": "Everyone now", "leads_to": "ships today, a bad build reaches everyone"}},
				"cost_of_waiting": "the fix ships a day later"})
			r := s.Tool(context.Background(), ToolCall{Name: "task_review", Arguments: raw, MachineID: "server", SessionID: bg})
			res := toolText(r)
			if r.IsError {
				t.Fatalf("the background supervisor's needs_user: %s", res)
			}
			if st := todoNow(s, todo.ID).Supervision.State; st != reviewNeedsUser {
				t.Fatalf("the task's state is %q, not %q", st, reviewNeedsUser)
			}
			if bot {
				// The decision card's header, in the bots' language, from the same string decisionConclusionCard uses
				// (#19420 gave decisions their own header).
				decision := i18n.T(s.botLang(context.Background()), "assistant-reports.decision_title", i18n.Args{"task": ""})
				waitFor(t, "the decision card", func() bool { return len(cardsWith(posts(), decision)) == 1 })
				card := cardsWith(posts(), decision)[0]
				for _, want := range []string{"Roll out to 10% first or to everyone", "10% first"} {
					if !strings.Contains(card, want) {
						t.Errorf("the decision card lacks %q:\n%s", want, card)
					}
				}
			}
			// Without a card the answer tells the background supervisor that the main conversation was told, and to
			// push the decision with notify_user unless the hub's push went out: each answer's whole text is in
			// testdata/prompts/tool_results/task_review.golden.
			waitFor(t, "the main conversation's escalated entry", func() bool {
				for _, n := range f.noticesTo("conv1") {
					if strings.Contains(n, "signal="+sigEscalated) {
						return true
					}
				}
				return false
			})
		})
	}
}
