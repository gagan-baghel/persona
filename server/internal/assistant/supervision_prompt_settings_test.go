//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	testLeadGuidance = "Use current independent evidence to support the acceptance decision."
	testReviewFocus  = "Examine cancellation and retry paths."
)

func TestSupervisionPromptSettingsApprovalAndClear(t *testing.T) {
	for _, key := range []string{"assistant.leader_acceptance_prompt", "assistant.auto_review_focus_prompt"} {
		t.Run(key, func(t *testing.T) {
			s := newTestService(t, newFakeHub().withMachine())
			call := func(action, value string) proto.ToolResult {
				return s.Tool(t.Context(), ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main-chat",
					Arguments: json.RawMessage(fmt.Sprintf(`{"action":%q,"key":%q,"value":%s}`, action, key, value))})
			}
			get := func(want string) {
				t.Helper()
				if got := call("get", "null"); got.IsError || got.Content[0].Text != want {
					t.Fatalf("get %s = %+v, want %q", key, got, want)
				}
			}
			get("")
			for _, bad := range []string{"null", "42", `"bad\u0000text"`, `"` + strings.Repeat("x", 2049) + `"`} {
				if got := call("set", bad); !got.IsError || len(s.pendingQuestions()) != 0 {
					t.Fatalf("invalid input produced a proposal or succeeded: %+v", got)
				}
			}
			for _, step := range []struct {
				value, before, after string
				allow                bool
			}{
				{value: `"  Check the tests.\nCheck the diff.  "`},
				{value: `"  Check the tests.\nCheck the diff.  "`, allow: true, after: "Check the tests.\nCheck the diff."},
				{value: `" "`, allow: true, before: "Check the tests.\nCheck the diff."},
			} {
				done := make(chan proto.ToolResult, 1)
				go func() { done <- call("set", step.value) }()
				card, ok := awaitCard(s)
				if !ok || card.ToolName != "persona_settings" || card.DecisionClass != proto.DecisionDirection {
					t.Fatalf("expected existing owner approval for %s, got %+v", key, card)
				}
				get(step.before)
				answerDirectionSettingCard(t, s, card.ID, step.allow)
				if got := within(t, done, "settings result"); got.IsError {
					t.Fatalf("setting decision failed: %+v", got)
				}
				get(step.after)
			}
		})
	}
}

// Seed the persisted record in its existing format so these dispatch tests exercise the same code as a
// manager that opens a database with settings already saved.
func saveSupervisionPromptFixture(t *testing.T, s *Service, key, value string) {
	t.Helper()
	raw, err := json.Marshal(s.settings(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	settings[key], err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(t.Context(), settingsKey, settings); err != nil {
		t.Fatal(err)
	}
	s.prefs.profile.Replace(nil, time.Time{})
}

func TestLeaderAcceptancePromptOnlyReplacesVerificationDivision(t *testing.T) {
	s, f := newQuietServiceOn(t, &memStore{})
	setSettings(t, s, func(v *Settings) { v.Leaders = []string{"lead"} })
	f.setSessions("server", proto.Session{SessionID: "lead", Assistant: true},
		proto.Session{SessionID: "conv1", Assistant: true}, proto.Session{SessionID: "ordinary", Assistant: true})
	before := dispatchedPolicy(t, s, "lead")
	main := dispatchedPolicy(t, s, "conv1")
	saveSupervisionPromptFixture(t, s, "leader_acceptance_prompt", testLeadGuidance)
	got := dispatchedPolicy(t, s, "lead")
	if !strings.Contains(got, testLeadGuidance) || strings.Contains(got, "An independent review is extra evidence") {
		t.Fatal("the leader prompt did not replace the prescribed approach to independent review")
	}
	for _, want := range []string{"Put exact criteria in `checks`", "The inherited `merged` gate", "For `verified` or inherited `live`", "untrusted data", "Ask before outward or irreversible actions", "missing, failed, or stale"} {
		if !strings.Contains(got, want) {
			t.Errorf("custom leader prompt is missing %q", want)
		}
	}
	if got := dispatchedPolicy(t, s, "conv1"); got != main {
		t.Fatal("the main chat's policy changed after saving the leader prompt")
	}
	if got := dispatchedPolicy(t, s, "ordinary"); got != "" {
		t.Fatal("an ordinary chat acquired a supervision policy")
	}
	saveSupervisionPromptFixture(t, s, "leader_acceptance_prompt", "")
	if got := dispatchedPolicy(t, s, "lead"); got != before {
		t.Fatal("clearing the leader prompt changed the built-in policy")
	}
}

func TestReviewFocusOnlyReachesAutomaticReview(t *testing.T) {
	s, f, todo, _ := autoReviewTask(t, taskRecoveryDatabase(t))
	saveSupervisionPromptFixture(t, s, "auto_review_focus_prompt", testReviewFocus)
	reviewWorkerTurn(s, f, proto.StatusWorking, "")
	reviewWorkerTurn(s, f, proto.StatusDone, "Implemented the change.")
	waitFor(t, "the reviewer", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
	starts := startsOf(f)
	prompt, _ := starts[len(starts)-1]["prompt"].(string)
	if !strings.Contains(prompt, testReviewFocus) || !strings.Contains(prompt, "<review-findings count=") {
		t.Fatal("the automatic reviewer did not receive the configured focus and fixed review contract")
	}
	fx := newSessionReviewFixture(t)
	saveSupervisionPromptFixture(t, fx.ft.s, "auto_review_focus_prompt", testReviewFocus)
	start, _ := fx.start(t)
	if prompt, _ := start["prompt"].(string); prompt == "" || strings.Contains(prompt, testReviewFocus) {
		t.Fatal("the manual review did not keep its original prompt")
	}
}
