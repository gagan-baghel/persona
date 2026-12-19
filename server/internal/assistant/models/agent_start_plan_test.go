package models

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentStartPlanUsesFinalLauncher(t *testing.T) {
	var p assistantwire.AgentStartParams
	if err := json.Unmarshal([]byte(`{"machine_id":"box","params":{},"plan":{"launcher":"old","async":true,
		"configured_agents":{"old":"claude","replacement":"codex"},"require_launcher":true,
		"launcher_default_effort":true,"channel":"route","runtime":"codex","capability":"plan"}}`), &p); err != nil {
		t.Fatal(err)
	}
	ApplyStartIntent(p)
	if p.Params["require_launcher"] != true || p.Params["launcher_default_effort"] != true || p.Params["channel"] != "route" || p.Params["runtime"] != "codex" {
		t.Fatalf("resolver input: %v", p.Params)
	}
	p.Params["launcher"], p.Params["model"] = "replacement", "chosen"
	p.Params["permission_mode"] = proto.ModeBypass
	plan := StartPlan(p, "changed")
	if plan.MachineID != "box" || plan.Launcher != "replacement" || plan.AgentType != "codex" || plan.Model != "chosen" ||
		plan.Async || plan.LauncherNote != "changed" || plan.PermissionMode != proto.ModePlan || plan.PlanThen != "default" {
		t.Fatalf("plan: %+v", plan)
	}
}

func TestAgentStartPlanWorkDefaults(t *testing.T) {
	var p assistantwire.AgentStartParams
	if err := json.Unmarshal([]byte(`{"machine_id":"box","plan":{"work_session":true,"launcher":"cli"},
		"params":{"model":"configured","effort":"high","model_fingerprint":"model","proc_fingerprint":"proc","explicit_model":"configured","launcher":"cli"}}`), &p); err != nil {
		t.Fatal(err)
	}
	p.Params["exec"] = proto.ExecTurn{Spec: proto.ExecutionSpec{Runtime: "codex", Model: "configured", Effort: "high"}}
	plan := StartPlan(p, "")
	if plan.Model != "" || plan.Effort != "" || plan.ModelFingerprint != "" || plan.ProcFingerprint != "" || plan.ExplicitModel != "" ||
		plan.Exec == nil || plan.Exec.Spec != (proto.ExecutionSpec{Runtime: "codex"}) {
		t.Fatalf("launcher defaults shadowed: %+v", plan)
	}
}
