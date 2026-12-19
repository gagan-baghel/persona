package models

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/dispatchcap"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ApplyStartIntent feeds the existing model resolver the same inputs as a
// legacy start. No prompt, images, operation identity or node flags are echoed.
func ApplyStartIntent(p assistantwire.AgentStartParams) {
	in := p.Plan
	p.ApplySelection(in.AgentStartSelection)
	p.Params["cwd"] = in.Cwd
	p.SetOption("runtime", in.Runtime)
	p.SetOption("channel", in.Channel)
	p.SetOption("tier", in.Tier)
	p.SetOption("capability", in.Capability)
	p.SetOption("resume_session_id", string(in.ResumeSessionID))
	p.SetOption("service_tier", in.ServiceTier)
	p.SetOption("goal", in.Goal)
	p.Params["require_launcher"] = in.RequireLauncher
	p.Params["launcher_default_effort"] = in.LauncherDefaultEffort
	p.Params["work_session"] = in.WorkSession
	p.Params["ultracode"] = in.Ultracode
	if len(in.ModelAliases) != 0 {
		p.Params["model_aliases"] = in.ModelAliases
	}
	if in.Orchestrator != nil {
		p.Params["orchestrator"] = in.Orchestrator
	}
}

// ResolveHTTPStart uses the same launch catalog and caller policy for both hub versions.
func (c *Component) ResolveHTTPStart(ctx context.Context, p assistantwire.AgentStartParams, lang i18n.Lang) (assistantwire.ResolvedLaunchWire, StartPick, StartAgent, error) {
	str := func(k string) string { v, _ := p.Params[k].(string); return strings.TrimSpace(v) }
	own := PickOf(p.Params)
	var agent StartAgent
	req := LaunchResolveReq{
		Draft: assistantwire.LaunchDraftInput{
			Machine: p.MachineID, Workdir: str("cwd"), Host: str("host"), Preset: own.Tier,
			Runtime: str("runtime"), Channel: str("channel"), Launcher: own.Launcher,
			Model: own.Model, Effort: own.Effort, Speed: own.Speed,
			Capability: str("capability"), LegacyPermissionMode: own.Permission, Todo: str("todo_id"),
		},
		DraftFn:               launchadapt.DraftFromHTTPSession,
		Caller:                assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
		Lang:                  lang,
		OutAgent:              &agent,
		AllowUnlistedMachine:  true,
		RequireLauncher:       p.Params["require_launcher"] == true,
		LauncherDefaultEffort: p.Params["launcher_default_effort"] == true,
	}
	resolved, err := c.ResolveAgentLaunch(ctx, req, own)
	return resolved, own, agent, err
}

// StartPlan takes the final selection after model resolution and desktop routing.
// Infer a missing type from the chosen launcher, never a replaced launcher.
func StartPlan(p assistantwire.AgentStartParams, note string) assistantwire.AgentStartPlan {
	in := p.Plan
	str := func(key string) string { v, _ := p.Params[key].(string); return v }
	launcher, agent := str("launcher"), str("agent_type")
	if agent == "" {
		agent = in.ConfiguredAgents[launcher]
	}
	plan := assistantwire.AgentStartPlan{
		MachineID: wireids.MachineID(p.MachineID), LauncherNote: note,
		AgentStartSelection: assistantwire.AgentStartSelection{
			Launcher: launcher, AgentType: assistantwire.AgentRuntime(agent), Model: str("model"), Effort: str("effort"),
			PermissionMode: str("permission_mode"), Host: str("host"), Speed: str("speed"),
			TabName: str("tab_name"), Async: assistantwire.CanStartAsync(in.Async, string(in.ResumeSessionID), launcher, agent),
		},
		PlanThen: str("plan_then"), EnforceReadonly: p.Params["enforce_readonly"] == true,
		ModelFingerprint: str("model_fingerprint"), ProcFingerprint: str("proc_fingerprint"),
		ExplicitModel: str("explicit_model"),
	}
	if exec, ok := p.Params["exec"].(proto.ExecTurn); ok {
		plan.Exec = &exec
	}
	// The explicit plan capability starts with approval and continues at
	// workspace authority. Use the resolved mode without a settings lookup.
	if dispatchcap.IsPlanCapability(in.Capability) && in.ResumeSessionID == "" && in.PermissionMode == "" {
		if plan.PermissionMode != proto.ModePlan {
			plan.PlanThen = dispatchcap.WorkspacePlanThen(plan.PermissionMode)
		}
		plan.PermissionMode = proto.ModePlan
	}
	if in.WorkSession {
		if strings.TrimSpace(in.Model) == "" {
			plan.Model, plan.ExplicitModel, plan.ModelFingerprint, plan.ProcFingerprint = "", "", "", ""
			if plan.Exec != nil {
				plan.Exec.Spec.Model = ""
			}
		}
		if in.Effort == "" {
			plan.Effort = ""
			if plan.Exec != nil {
				plan.Exec.Spec.Effort = ""
			}
		}
	}
	return plan
}
