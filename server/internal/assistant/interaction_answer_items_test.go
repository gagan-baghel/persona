//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func answerItemsArgs(id string, items any) map[string]any {
	args := answerArgs(id, nil)
	delete(args, "answers")
	args["answer_items"] = items
	return args
}

// Structured answers carry free-text questions as values, never as JSON property names. Single and multi-select cards
// retain the same downstream map and comma-joined representation as the App.
func TestInteractionAnswerItemsAnswerQuestionCards(t *testing.T) {
	for _, tc := range []struct {
		name       string
		question   string
		multi      bool
		options    []string
		want       string
		legacyNull bool
	}{
		{"single choice with punctuation and newline", "发吗？ 请选一项：\n（立即 / 稍后）", false, []string{"发"}, "发", false},
		{"multi select with spaces and punctuation", "哪几个？ 用空格、标点：\nA / B / C", true, []string{"A", "C"}, "A, C", false},
		{"null legacy field is absent", "发吗？", false, []string{"发"}, "发", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, q, _ := answerService(t)
			id := "ix_structured_" + strings.ReplaceAll(tc.name, " ", "_")
			offered := []string{"发", "不发"}
			if tc.multi {
				offered = []string{"A", "B", "C"}
			}
			ix := askOn(id, tc.question, tc.multi, offered...)
			q.pending[ix.ID] = ix
			args := answerItemsArgs(ix.ID, []any{map[string]any{"question": tc.question, "options": tc.options}})
			if tc.legacyNull {
				args["answers"] = nil
			}
			if _, err := runTool(s, "conv-assistant", "interaction_answer", args); err != nil {
				t.Fatal(err)
			}
			if got := q.answered[ix.ID][tc.question]; got != tc.want {
				t.Fatalf("answer = %q, want %q", got, tc.want)
			}
		})
	}
}

// The legacy form keeps its string and comma-joined multi-select behavior. A null structured field is absent, not a
// conflict with a real legacy answer.
func TestInteractionAnswerLegacyAndNullCompatibility(t *testing.T) {
	t.Run("legacy comma joined multi select", func(t *testing.T) {
		s, _, q, _ := answerService(t)
		ix := askOn("ix_legacy_comma", "哪几个？", true, "A", "B", "C")
		q.pending[ix.ID] = ix
		if _, err := runTool(s, "conv-assistant", "interaction_answer", answerArgs(ix.ID, map[string]any{"哪几个？": "A, C"})); err != nil {
			t.Fatal(err)
		}
		if got := q.answered[ix.ID]["哪几个？"]; got != "A, C" {
			t.Fatalf("answer = %q", got)
		}
	})
	t.Run("null structured field with legacy answer", func(t *testing.T) {
		s, _, q, ix := answerService(t)
		args := answerArgs(ix.ID, map[string]string{"发吗？": "发"})
		args["answer_items"] = nil
		if _, err := runTool(s, "conv-assistant", "interaction_answer", args); err != nil {
			t.Fatal(err)
		}
		if got := q.answered[ix.ID]["发吗？"]; got != "发" {
			t.Fatalf("answer = %q", got)
		}
	})
}

// Invalid structured input fails closed with a useful reason, and a refused answer never resolves the card.
func TestInteractionAnswerItemsRejectInvalidInput(t *testing.T) {
	validItem := func(question string, options ...string) map[string]any {
		return map[string]any{"question": question, "options": options}
	}
	for _, tc := range []struct {
		name   string
		items  any
		legacy any
		want   string
	}{
		{"not an array", map[string]any{}, nil, "answer_items must be an array"},
		{"empty array", []any{}, nil, "answer_items must not be empty"},
		{"missing question", []any{map[string]any{"options": []string{"发"}}}, nil, "question is required"},
		{"null question", []any{map[string]any{"question": nil, "options": []string{"发"}}}, nil, "question is required"},
		{"missing options", []any{map[string]any{"question": "发吗？"}}, nil, "at least one"},
		{"null options", []any{map[string]any{"question": "发吗？", "options": nil}}, nil, "at least one"},
		{"empty options", []any{validItem("发吗？")}, nil, "at least one"},
		{"non-string option", []any{map[string]any{"question": "发吗？", "options": []any{1}}}, nil, "answer_items"},
		{"extra item property", []any{map[string]any{"question": "发吗？", "options": []string{"发"}, "unexpected": true}}, nil, "answer_items"},
		{"duplicate question", []any{validItem("发吗？", "发"), validItem("发吗？", "不发")}, nil, "duplicate question"},
		{"unknown question", []any{validItem("另一个问题？", "发")}, nil, "not a question"},
		{"invalid option", []any{validItem("发吗？", "也许")}, nil, "not one of"},
		{"two options for single choice", []any{validItem("发吗？", "发", "不发")}, nil, "one option"},
		{"both answer forms", []any{validItem("发吗？", "发")}, map[string]string{"发吗？": "发"}, "only one of answers and answer_items"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, q, ix := answerService(t)
			args := answerItemsArgs(ix.ID, tc.items)
			if tc.legacy != nil {
				args["answers"] = tc.legacy
			}
			_, err := runTool(s, "conv-assistant", "interaction_answer", args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			if len(q.answered) != 0 {
				t.Fatalf("refused input resolved a card: %v", q.answered)
			}
		})
	}
}

// The answer forms are mutually exclusive for approval cards too, before either approval path can resolve from allow.
func TestInteractionAnswerRejectsBothFormsForApprovals(t *testing.T) {
	for _, internal := range []bool{false, true} {
		t.Run(fmt.Sprintf("internal=%t", internal), func(t *testing.T) {
			e := newRouteEnv(t, nil, internal)
			ix := askPermission("ix_dual_approval", "worker-1")
			ix.ToolInput = json.RawMessage(`{"command":"go test ./internal/assistant"}`)
			to := "conv1"
			if internal {
				ix.MachineID, ix.SessionID = "server", "lead1"
			}
			answered := e.raise(ix)
			e.noticeWith(to, "interaction_id="+ix.ID)
			_, err := runJSON(t, e.s, to, "interaction_answer", map[string]any{
				"machine": ix.MachineID, "session_id": ix.SessionID, "interaction_id": ix.ID, "allow": true,
				"answers":      map[string]string{"q": "Yes"},
				"answer_items": []any{map[string]any{"question": "q", "options": []string{"Yes"}}},
			})
			if err == nil || !strings.Contains(err.Error(), "only one of answers and answer_items") {
				t.Fatalf("error = %v", err)
			}
			select {
			case got := <-answered:
				t.Fatalf("conflicting input resolved the approval: %+v", got)
			default:
			}
		})
	}
}

// Ordinary supervised terminal cards accept structured labels and numbers through the same answer path as questions.
func TestInteractionAnswerItemsAnswerOrdinaryScreen(t *testing.T) {
	for _, tc := range []struct {
		name, pick, option string
	}{
		{"label", "Yes", "1"},
		{"number", "2", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newRouteEnv(t, nil, false)
			ix := commandScreen("ix_structured_screen_"+tc.name, "worker-1")
			answered := e.raise(ix)
			e.noticeWith("conv1", "interaction_id="+ix.ID)
			_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
				"machine": "mac", "session_id": "worker-1", "interaction_id": ix.ID,
				"answer_items": []any{map[string]any{"question": ix.Dialog.Question, "options": []string{tc.pick}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := answerOf(t, answered); got.Option != tc.option || got.AnsweredBy != proto.AnsweredByAssistant {
				t.Fatalf("answer = %+v", got)
			}
			e.settle()
		})
	}
}

// Both terminal answer forms reject a mismatched question and empty answers; neither can fall through to allow.
func TestInteractionAnswerScreenValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  func(ix proto.Interaction) map[string]any
		allow *bool
		want  string
	}{
		{"legacy mismatched question", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answers": map[string]string{"Another question": "Yes"}}
		}, nil, "not the terminal dialog's question"},
		{"structured mismatched question", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answer_items": []any{map[string]any{"question": "Another question", "options": []string{"Yes"}}}}
		}, nil, "not the terminal dialog's question"},
		{"legacy empty answers do not use allow", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answers": map[string]string{}}
		}, func() *bool { v := true; return &v }(), "answers takes one entry"},
		{"structured empty answers do not use allow", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answer_items": []any{}}
		}, func() *bool { v := true; return &v }(), "answer_items must not be empty"},
		{"structured multiple options do not use allow", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answer_items": []any{map[string]any{"question": ix.Dialog.Question, "options": []string{"Yes", "No"}}}}
		}, func() *bool { v := true; return &v }(), "exactly one option"},
		{"structured invalid option", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answer_items": []any{map[string]any{"question": ix.Dialog.Question, "options": []string{"Maybe"}}}}
		}, nil, "not one of"},
		{"both answer forms", func(ix proto.Interaction) map[string]any {
			return map[string]any{"answers": map[string]string{ix.Dialog.Question: "Yes"},
				"answer_items": []any{map[string]any{"question": ix.Dialog.Question, "options": []string{"Yes"}}}}
		}, nil, "only one of answers and answer_items"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newRouteEnv(t, nil, false)
			ix := commandScreen("ix_invalid_screen_"+tc.name, "worker-1")
			answered := e.raise(ix)
			e.noticeWith("conv1", "interaction_id="+ix.ID)
			args := tc.args(ix)
			args["machine"], args["session_id"], args["interaction_id"] = "mac", "worker-1", ix.ID
			args["allow"] = tc.allow
			_, err := runJSON(t, e.s, "conv1", "interaction_answer", args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			select {
			case got := <-answered:
				t.Fatalf("refused input resolved the screen: %+v", got)
			default:
			}
		})
	}

}

// Internal question cards use the same structured normalization as ordinary Agent cards.
func TestInternalAskUserAcceptsAnswerItems(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	done := make(chan error, 1)
	go func() {
		_, err := e.s.toolAskUser(context.Background(), "mac", "worker-1", json.RawMessage(`{"decision_scope":"internal","wait":true,"questions":[{"question":"哪个验证范围？\n请选一项。","options":[{"label":"受影响包"},{"label":"全部"}]}]}`))
		done <- err
	}()
	var ix proto.Interaction
	waitFor(t, "internal structured question", func() bool {
		for _, q := range e.s.pendingQuestions() {
			if q.SessionID == "worker-1" {
				ix = q
				return true
			}
		}
		return false
	})
	e.noticeWith("lead1", "interaction_id="+ix.ID)
	_, err := runJSON(t, e.s, "lead1", "interaction_answer", map[string]any{
		"machine": "mac", "session_id": "worker-1", "interaction_id": ix.ID,
		"answer_items": []any{map[string]any{"question": "哪个验证范围？\n请选一项。", "options": []string{"受影响包"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A supervising conversation's own terminal card is an internal card and takes the same structured input.
func TestInternalScreenAcceptsAnswerItems(t *testing.T) {
	// lead1 is listed as blocked on its dialog from the first list on, so a background syncScreenInteractions pass (the
	// origins backfill republishes server's sessions) sees a live screen dialog, not a stale card for an idle session
	// (#18868), whichever list it read.
	e := newRouteEnvWith(t, nil, true, func(convs []proto.Session) { convs[1].Status = proto.StatusBlocked })
	ix := commandScreen("ix_internal_structured_screen", "lead1")
	ix.MachineID = "server"
	answered := e.raise(ix)
	e.noticeWith("conv1", "interaction_id="+ix.ID)
	_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": "server", "session_id": "lead1", "interaction_id": ix.ID,
		"answer_items": []any{map[string]any{"question": ix.Dialog.Question, "options": []string{"No"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := answerOf(t, answered); got.Option != "2" || got.AnsweredBy != proto.AnsweredByAssistant {
		t.Fatalf("answer = %+v", got)
	}
}
