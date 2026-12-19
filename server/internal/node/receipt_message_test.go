package node

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/hooks"
	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Current managers supply a complete receipt. Only legacy replies use the phone prefix.
func TestPlanDenialUsesHubActorReceipt(t *testing.T) {
	for _, tc := range []struct{ actor, receipt, feedback string }{
		{"", "Read-only policy denied the plan.", "Stay in plan mode."},
		{proto.AnsweredByAssistant, "Supervisor declined the plan.", "Use JSON."},
		{"", "", "add tests first"},
	} {
		n := codexTestNode(t)
		fh := withFakeHub(t, n)
		fh.answer = func(ix proto.Interaction) proto.Resolution {
			if ix.Kind != proto.IxPlan || ix.ToolName != "ExitPlanMode" {
				t.Errorf("plan exit interaction = %+v", ix)
			}
			return proto.Resolution{Approve: new(false), AnsweredBy: tc.actor, Feedback: tc.feedback, ReceiptMessage: tc.receipt}
		}
		out, _ := runPermissionHook(t, n, hookInput{HookEventName: "PermissionRequest", SessionID: decidedSession, PermissionMode: "plan", ToolName: "ExitPlanMode", ToolInput: hookwire.Payload(`{"plan":"Check"}`)})
		msg := out.(map[string]any)["hookSpecificOutput"].(map[string]any)["decision"].(map[string]any)["message"].(string)
		if tc.receipt != "" && msg != tc.receipt || tc.receipt == "" && (!strings.Contains(msg, "用户在手机上打回了这个计划") || !strings.Contains(msg, "修改意见：add tests first")) {
			t.Fatalf("unexpected denial for %+v: %q", tc, msg)
		}
	}
}

func TestDelegatedResultContext(t *testing.T) {
	n := codexTestNode(t)
	fh := withFakeHub(t, n)
	fh.answer = func(ix proto.Interaction) proto.Resolution {
		if !ix.CanAttachReceipt {
			t.Error("missing result capability")
		}
		r := proto.Resolution{AttachReceipt: true, AnsweredBy: proto.AnsweredByAssistant, ReceiptMessage: ix.ToolName + " " + ix.ID}
		switch ix.Kind {
		case proto.IxPlan:
			r.Approve = new(true)
		case proto.IxPermission:
			r.Allow = new(true)
		case proto.IxQuestion:
			r.Answers = map[string]string{"Which?": "A"}
		}
		return r
	}
	for _, tc := range []struct{ tool, input string }{
		{"ExitPlanMode", `{}`},
		{"ExitPlanMode", `{"plan":"Check"}`},
		{"Bash", `{"command":"echo first"}`},
		{"Bash", `{"command":"echo second"}`},
		{"AskUserQuestion", `{"questions":[{"question":"Which?"}]}`},
	} {
		in := hookInput{SessionID: decidedSession, HookEventName: "PermissionRequest", ToolName: tc.tool, ToolInput: hookwire.Payload(tc.input)}
		want := tc.tool + " " + hooks.InteractionID(in, tc.input)
		for _, event := range []string{"PermissionRequest", "PostToolUse"} {
			if event == "PostToolUse" && tc.tool == "Bash" {
				for _, boundary := range []struct {
					event, agent string
					resume       bool
				}{
					{"Stop", "", true}, {"SessionStart", "", true}, {"Stop", "child", false}, {"UserPromptSubmit", "", false},
				} {
					raw, _ := json.Marshal(hookInput{SessionID: decidedSession, AgentID: hookwire.AgentID(boundary.agent), HookEventName: boundary.event})
					if _, err := n.handleHook(t.Context(), sockRequest{Input: raw, Resume: boundary.resume}); err != nil {
						t.Fatal(err)
					}
				}
			}
			in.HookEventName = event
			if event == "PostToolUse" && tc.tool == "ExitPlanMode" {
				in.ToolInput = hookwire.Payload(`{"plan":"Check","planFilePath":"plan.md"}`)
			}
			raw, _ := json.Marshal(in)
			out, err := n.handleHook(t.Context(), sockRequest{Input: raw, ResultContext: event == "PermissionRequest", Attempt: tc.input})
			if err != nil || out == nil {
				t.Fatalf("%s %s: %v %v", tc.tool, event, out, err)
			}
			encoded, _ := json.Marshal(out)
			var wire struct {
				Result map[string]any `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			result := wire.Result
			if event == "PostToolUse" {
				if result["additionalContext"] != want {
					t.Fatalf("wrong receipt: %v, want %s", out, want)
				}
			} else if d := result["decision"].(map[string]any); d["behavior"] != "allow" || d["updatedInput"] == nil || tc.tool == "ExitPlanMode" && d["updatedPermissions"] == nil {
				t.Fatalf("native decision changed: %v", out)
			}
		}
	}
}
