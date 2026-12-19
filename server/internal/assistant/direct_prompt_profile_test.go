//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Under autonomous the main conversation's policy is the direct pointer (a leader's is not) and supervision still works
// through it; prompt_direct = false and stepping down to guided restore the complete policy.
func TestDirectPromptProfileMainSupervisionFlow(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	ctx := context.Background()
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	t.Cleanup(func() { stopRelayTimer(s, "conv1") })
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", orchestrationAutonomous
	})
	cfg, pointer := s.settings(ctx), sendMainPolicy(t, s, f)
	leader := cfg.supervisionParts(supervisionrole.RoleLeader())
	if pointer != prompts.RenderSupervisionPointer(cfg.supervisionParts(supervisionrole.RoleMain())) || len(pointer) > 600 || leader.Direct {
		t.Fatalf("direct main policy = %q, leader direct %v", pointer, leader.Direct)
	}
	_, _, _ = s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool { v.State = reviewPending; return true })
	g := superviseSignal{Todo: todo.ID, Kind: sigReview, Key: "review-" + todo.ID, Detail: "Needs supervisor review", To: "conv1", At: time.Now().UTC()}
	s.updateSupervisePending(func(pending map[string]superviseSignal) { pending[g.id()] = g })
	if !s.deliverDigest(ctx, cfg, "conv1", []superviseSignal{g}, "", time.Now(), time.Time{}) || f.lastSend(t)["supervision_instructions"] != pointer {
		t.Fatal("the supervision wake did not reach the direct main conversation with its pointer")
	}
	args, _ := json.Marshal(map[string]any{"todo_id": todo.ID, "verdict": reviewAccepted, "note": "Verified the merged PR and both screenshots."})
	if _, err := s.toolTaskReview(ctx, "conv1", args); err != nil {
		t.Fatalf("task_review under the direct profile: %v", err)
	}
	if receipt, err := s.toolSupervisionFinish(ctx, "conv1", json.RawMessage(`{"visibility":"silent","summary":"Accepted."}`)); err != nil || !strings.Contains(receipt, `"visibility":"silent"`) {
		t.Fatalf("supervision_finish under the direct profile: %q %v", receipt, err)
	}
	off := false
	for _, step := range []struct {
		policy string
		direct *bool
	}{{orchestrationAutonomous, &off}, {orchestrationGuided, nil}} {
		setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy, v.PromptDirect = step.policy, step.direct })
		if got := sendMainPolicy(t, s, f); got != (Settings{OrchestrationPolicy: step.policy, PromptDirect: step.direct}).supervisionPolicyFor(supervisionrole.RoleMain()) ||
			strings.Contains(got, prompts.SupervisionReferenceFile) {
			t.Fatalf("%s with prompt_direct %v did not restore the complete main policy", step.policy, step.direct)
		}
	}
}

// Only autonomous prepares the direct instructions, policy reference and main context (the node's digest moves, so the
// idle main conversation restarts with them); a stored prompt_direct = false keeps the standard ones, and under guided
// a stored true changes nothing. The model cannot raise the tier itself.
func TestDirectPromptProfilePrepareAndContext(t *testing.T) {
	f := claudeMDHub(Device{ID: "server", Name: "Server", Kind: "local"})
	s := newTestService(t, f)
	s.knowledge = newKnowledge(s, &knowledge.Options{Dir: "<hub>/data"})
	ctx, call := t.Context(), ToolCall{MachineID: "server", SessionID: "main-1"}
	f.setSessions("server", proto.Session{SessionID: "main-1", MachineID: "server", Assistant: true}, proto.Session{SessionID: "side-1", MachineID: "server", Assistant: true})
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main-1", "server" })
	prepared := func(policy string, direct *bool) (map[string]any, string) {
		setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy, v.PromptDirect = policy, direct })
		if _, err := s.prepare(ctx, "server"); err != nil {
			t.Fatal(err)
		}
		md, _ := f.prepared[len(f.prepared)-1]["claude_md"].(string)
		return f.prepared[len(f.prepared)-1], md
	}
	on, off := true, false
	_, guided := prepared(orchestrationGuided, nil)
	if p, md := prepared(orchestrationGuided, &on); md != guided || p["prompt_profile"] != nil || p["supervision_reference"] != nil {
		t.Fatal("guided with prompt_direct stored true did not prepare the standard profile")
	}
	if res := s.toolPersonaSettings(ctx, call, json.RawMessage(`{"action":"set","key":"assistant.orchestration_policy","value":"autonomous"}`)); !res.IsError || s.settings(ctx).directPromptOn() {
		t.Fatalf("the model raised the tier: %+v", res)
	}
	sideBefore := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "side-1"}).Text
	_, slim := prepared(orchestrationAutonomous, &off)
	p, md := prepared(orchestrationAutonomous, nil)
	ref := prompts.RenderSupervisionReference(s.settings(ctx).supervisionParts(supervisionrole.RoleMain()))
	if md == guided || md == slim || !strings.HasPrefix(md, "# Persona\n") || len(md) > 3*1024 || p["work_guide_md"] != md || p["views_guide_md"] != md ||
		p["prompt_profile"] != settings.PromptProfileDirect || p["supervision_reference"] != ref || strings.Contains(ref, prompts.SupervisionReferenceFile) {
		t.Fatalf("autonomous prepare = %d bytes, profile %v", len(md), p["prompt_profile"])
	}
	main := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-1"}).Text
	if !strings.Contains(main, "这是主对话") || strings.Contains(main, "模型档位") || !strings.Contains(main, "需要时用工具查") ||
		s.Context(ctx, ContextParams{MachineID: "server", SessionID: "side-1"}).Text != sideBefore {
		t.Fatalf("direct main context or side chat changed:\n%s", main)
	}
	if logged, _ := s.live.profiles.Load("main-1"); logged != "direct main" {
		t.Fatalf("logged prompt profile %v", logged)
	}
	if p, md := prepared(orchestrationAutonomous, &off); md != slim || p["prompt_profile"] != nil || p["supervision_reference"] != nil {
		t.Fatal("prompt_direct = false under autonomous did not prepare the standard profile")
	}
	if p, md := prepared(orchestrationGuided, nil); md != guided || p["prompt_profile"] != nil || p["supervision_reference"] != nil {
		t.Fatal("stepping down to guided did not restore the standard instructions")
	}
}

// persona_settings reads and stores assistant.prompt_direct; get names the effective value and where it comes from.
func TestPromptDirectSetting(t *testing.T) {
	f := claudeMDHub(Device{ID: "server", Name: "Server", Kind: "local"})
	s := newTestService(t, f)
	ctx, call := t.Context(), ToolCall{MachineID: "server", SessionID: "main-1"}
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MachineID, v.OrchestrationPolicy = "main-1", "server", orchestrationAutonomous
	})
	get := func() string {
		t.Helper()
		res := s.toolPersonaSettings(ctx, call, json.RawMessage(`{"action":"get","key":"assistant.prompt_direct"}`))
		if res.IsError {
			t.Fatalf("get: %+v", res)
		}
		return res.Content[0].Text
	}
	if got := get(); !strings.Contains(got, "true (effective: true, source: orchestration_policy=autonomous, stored: unset)") {
		t.Fatalf("get = %s", got)
	}
	if res := s.toolPersonaSettings(ctx, call, json.RawMessage(`{"action":"set","key":"assistant.prompt_direct","value":false}`)); res.IsError {
		t.Fatalf("set false: %+v", res)
	}
	if s.settings(ctx).directPromptOn() || !strings.Contains(get(), "false (effective: false, source: setting, stored: false)") {
		t.Fatalf("stored false did not turn the direct profile off: %s", get())
	}
	setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationGuided })
	if got := get(); !strings.Contains(got, "false (effective: false, source: orchestration_policy=guided, stored: false)") {
		t.Fatalf("guided get = %s", got)
	}
}

// sendMainPolicy sends an owner's message to conv1 through the real dispatch and returns the policy it carried.
func sendMainPolicy(t *testing.T, s *Service, f *fakeHub) string {
	t.Helper()
	if err := s.call(context.Background(), "server", DeviceAssistantSend, map[string]any{"session_id": "conv1", "text": "status check"}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := f.lastSend(t)["supervision_instructions"].(string)
	return got
}
