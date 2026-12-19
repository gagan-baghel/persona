package launchadapt

import (
	"strings"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// DraftFromAgentStart translates an agent_start tool call into a launch.LaunchDraft.
func DraftFromAgentStart(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("agent_start", in)
}

// DraftFromTaskPlan translates one planned task (task_plan / leader_task_plan) into a launch.LaunchDraft.
func DraftFromTaskPlan(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("task_plan", in)
}

// DraftFromA2ASend translates an a2a_send new-agent launch (with cwd) into a launch.LaunchDraft.
func DraftFromA2ASend(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	if strings.TrimSpace(in.Capability) == "" && strings.TrimSpace(in.LegacyPermissionMode) == "" {
		in.LegacyPermissionMode = "plan"
	}
	return buildDraft("a2a_send", in)
}

// DraftFromDispatchStart translates a dispatch_start tool call into a launch.LaunchDraft.
func DraftFromDispatchStart(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("dispatch_start", in)
}

// DraftFromTaskSpawn translates a task_spawn child-agent request into a launch.LaunchDraft.
func DraftFromTaskSpawn(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("task_spawn", in)
}

// DraftFromHTTPSession translates a POST /api/v1/sessions start request into a launch.LaunchDraft.
func DraftFromHTTPSession(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("http_sessions", in)
}

// DraftFromHandoff translates a /todos/{id}/handoff continuation launch into a launch.LaunchDraft.
func DraftFromHandoff(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("todo_handoff", in)
}

// DraftFromBackendWorkspace translates a prepared backend-workspace task launch into a launch.LaunchDraft.
func DraftFromBackendWorkspace(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("backend_workspace", in)
}

// DraftFromLarkStart translates a Feishu /start card launch into a launch.LaunchDraft.
func DraftFromLarkStart(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("lark_start", in)
}

// DraftFromSessionReview translates an independent session review launch into a read-only launch.LaunchDraft.
func DraftFromSessionReview(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	in.ReadonlyWork = true
	if strings.TrimSpace(in.Capability) == "" {
		in.Capability = "readonly"
	}
	return buildDraft("session_review", in)
}

// DraftFromAutoReview translates a task auto-review launch into a read-only launch.LaunchDraft.
func DraftFromAutoReview(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	in.ReadonlyWork = true
	if strings.TrimSpace(in.Capability) == "" {
		in.Capability = "readonly"
	}
	return buildDraft("auto_review", in)
}

// DraftFromTimeoutContinue translates a timed-out task continuation launch into a launch.LaunchDraft.
func DraftFromTimeoutContinue(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("timeout_continue", in)
}

// DraftFromLauncherRepair translates a launcher repair agent launch into a launch.LaunchDraft.
func DraftFromLauncherRepair(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("launcher_repair", in)
}

// DraftFromTaskSuccessor translates a task successor agent launch into a launch.LaunchDraft.
func DraftFromTaskSuccessor(in assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail] {
	return buildDraft("task_successor", in)
}

func buildDraft(entry string, in assistantwire.LaunchDraftInput) (out outcome.Of[launch.LaunchDraft, launch.Fail]) {
	b := launch.NewLaunchDraftBuilder()
	if ep, ef := outcome.Unpack(launch.ParseEntryPoint(entry)); ef == nil {
		b = b.WithEntry(ep)
	}

	if machine := strings.TrimSpace(in.Machine); machine != "" {
		id, mf := outcome.Unpack(agentref.ParseMachineID(machine))
		if mf != nil {
			return out.Err(launch.FailInvalidMachine())
		}
		b = b.WithPlacement(launch.NewPlacementMachine(id))
	} else if pool := strings.TrimSpace(in.Pool); pool != "" {
		p, pf := outcome.Unpack(launch.ParsePoolName(pool))
		if pf != nil {
			return out.Err(pf)
		}
		b = b.WithPlacement(launch.NewPlacementPool(p))
	}

	var wd opt.Option[launch.WorkdirPath]
	if raw := strings.TrimSpace(in.Workdir); raw != "" {
		w, wf := outcome.Unpack(launch.ParseWorkdirPath(raw))
		if wf != nil {
			return out.Err(wf)
		}
		wd = opt.Some(w)
	}
	var br opt.Option[launch.BranchName]
	if raw := strings.TrimSpace(in.Branch); raw != "" {
		v, bf := outcome.Unpack(launch.ParseBranchName(raw))
		if bf != nil {
			return out.Err(bf)
		}
		br = opt.Some(v)
	}
	var host opt.Option[launch.Host]
	if raw := strings.TrimSpace(in.Host); raw != "" {
		h, hf := outcome.Unpack(launch.ParseHost(raw))
		if hf != nil {
			return out.Err(hf)
		}
		host = opt.Some(h)
	}
	b = b.WithWorkdir(launch.NewWorkdirSpec(wd, br, host))

	if raw := strings.TrimSpace(in.Preset); raw != "" {
		p, pf := outcome.Unpack(launch.ParsePresetName(raw))
		if pf != nil {
			return out.Err(pf)
		}
		b = b.WithPreset(p)
	}

	eb := launch.NewExecutionDraftBuilder()
	if raw := strings.TrimSpace(in.Runtime); raw != "" {
		r, rf := outcome.Unpack(launch.ParseRuntimeName(raw))
		if rf != nil {
			return out.Err(rf)
		}
		eb = eb.WithRuntime(r)
	}
	if raw := strings.TrimSpace(in.Channel); raw != "" {
		c, cf := outcome.Unpack(launch.ParseChannelName(raw))
		if cf != nil {
			return out.Err(cf)
		}
		eb = eb.WithChannel(c)
	}
	if raw := strings.TrimSpace(in.Launcher); raw != "" {
		l, lf := outcome.Unpack(launch.ParseLauncherAlias(raw))
		if lf != nil {
			return out.Err(lf)
		}
		eb = eb.WithLauncher(l)
	}
	if raw := strings.TrimSpace(in.Model); raw != "" {
		m, mf := outcome.Unpack(launch.ParseModelQuery(raw))
		if mf != nil {
			return out.Err(mf)
		}
		eb = eb.WithModel(m)
	}
	if raw := strings.TrimSpace(in.Effort); raw != "" {
		e, ef := outcome.Unpack(launch.ParseEffort(raw))
		if ef != nil {
			return out.Err(ef)
		}
		eb = eb.WithEffort(e)
	}
	if raw := strings.TrimSpace(in.Speed); raw != "" {
		sp, sf := outcome.Unpack(parseSpeedString(raw))
		if sf != nil {
			return out.Err(sf)
		}
		eb = eb.WithSpeed(sp)
	}
	execDraft, ef := outcome.Unpack(eb.Build())
	if ef != nil {
		return out.Err(ef)
	}
	b = b.WithExecution(execDraft)

	var capLevel opt.Option[launch.Capability]
	rawCap := strings.TrimSpace(in.Capability)
	explicitCapability := rawCap != ""
	if rawCap == "" {
		rawCap = strings.TrimSpace(in.LegacyPermissionMode)
	}
	if rawCap != "" {
		var c launch.Capability
		var cf launch.Fail
		if explicitCapability && strings.EqualFold(rawCap, "plan") {
			// The explicit plan capability is the workspace-plus-plan posture; a legacy permission_mode=plan with no
			// capability keeps ParseCapability's historical readonly meaning.
			c, cf = outcome.Unpack(launch.ParseCapability("workspace"))
		} else {
			c, cf = outcome.Unpack(parseCapabilityString(rawCap))
		}
		if cf != nil {
			return out.Err(cf)
		}
		capLevel = opt.Some(c)
	}
	var outbound opt.Option[launch.Outbound]
	if raw := strings.TrimSpace(in.Outbound); raw != "" {
		switch strings.ToLower(raw) {
		case "allowed":
			outbound = opt.Some(launch.OutboundAllowed())
		case "denied":
			outbound = opt.Some(launch.OutboundDenied())
		}
	}
	var planThen opt.Option[launch.Capability]
	if raw := strings.TrimSpace(in.PlanThen); raw != "" {
		c, cf := outcome.Unpack(parseCapabilityString(raw))
		if cf != nil {
			return out.Err(cf)
		}
		planThen = opt.Some(c)
	}
	b = b.WithCapability(launch.NewCapabilityDraft(capLevel, outbound, planThen))

	var todo opt.Option[launch.TodoRef]
	if raw := strings.TrimSpace(in.Todo); raw != "" {
		if t, tf := outcome.Unpack(launch.ParseTodoRef(raw)); tf == nil {
			todo = opt.Some(t)
		}
	}
	workRO := launch.WorkReadonlyNo()
	if in.ReadonlyWork {
		workRO = launch.WorkReadonlyYes()
	}
	b = b.WithWork(launch.NewWorkSpec(todo, workRO))

	return b.Build()
}

func buildDefaultsLayer(in assistantwire.LaunchDefaultsInput) (launch.DefaultsLayer, bool) {
	b := launch.NewDefaultsLayerBuilder()
	var place launch.PlacementSpec
	if id, mf := outcome.Unpack(agentref.ParseMachineID(strings.TrimSpace(in.Machine))); mf == nil {
		place = launch.NewPlacementMachine(id)
	} else if pool, pf := outcome.Unpack(launch.ParsePoolName(strings.TrimSpace(in.Pool))); pf == nil {
		place = launch.NewPlacementPool(pool)
	}
	var wd opt.Option[launch.WorkdirPath]
	if w, wf := outcome.Unpack(launch.ParseWorkdirPath(strings.TrimSpace(in.Workdir))); wf == nil {
		wd = opt.Some(w)
	}
	b = b.WithPlacement(place, wd).WithExecution(
		optRuntime(in.Runtime),
		optChannel(in.Channel),
		optModelQuery(in.Model),
		optEffortParse(in.Effort),
	)
	if la, af := outcome.Unpack(launch.ParseLauncherAlias(strings.TrimSpace(in.Launcher))); af == nil {
		b = b.WithLauncher(la)
	}
	b = b.WithOptions(optSpeed(in.Speed), optCapability(in.Capability), optHost(in.Host))
	layer, lf := outcome.Unpack(b.Build())
	return layer, lf == nil
}

func parseSpeedString(raw string) outcome.Of[launch.Speed, launch.Fail] {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "normal":
		return launch.ParseSpeed("standard")
	default:
		return launch.ParseSpeed(raw)
	}
}

func parseCapabilityString(raw string) outcome.Of[launch.Capability, launch.Fail] {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "dontask":
		return launch.ParseCapability("full")
	default:
		return launch.ParseCapability(raw)
	}
}

func optRuntime(raw string) opt.Option[launch.RuntimeName] {
	if r, f := outcome.Unpack(launch.ParseRuntimeName(strings.TrimSpace(raw))); f == nil {
		return opt.Some(r)
	}
	return opt.None[launch.RuntimeName]()
}

func optChannel(raw string) opt.Option[launch.ChannelName] {
	if c, f := outcome.Unpack(launch.ParseChannelName(strings.TrimSpace(raw))); f == nil {
		return opt.Some(c)
	}
	return opt.None[launch.ChannelName]()
}

func optModelQuery(raw string) opt.Option[launch.ModelQuery] {
	if m, f := outcome.Unpack(launch.ParseModelQuery(strings.TrimSpace(raw))); f == nil {
		return opt.Some(m)
	}
	return opt.None[launch.ModelQuery]()
}

func optEffortParse(raw string) opt.Option[launch.Effort] {
	if e, f := outcome.Unpack(launch.ParseEffort(strings.TrimSpace(raw))); f == nil {
		return opt.Some(e)
	}
	return opt.None[launch.Effort]()
}

func optSpeed(raw string) opt.Option[launch.Speed] {
	if s, f := outcome.Unpack(parseSpeedString(raw)); f == nil {
		return opt.Some(s)
	}
	return opt.None[launch.Speed]()
}

func optCapability(raw string) opt.Option[launch.Capability] {
	if c, f := outcome.Unpack(parseCapabilityString(raw)); f == nil {
		return opt.Some(c)
	}
	return opt.None[launch.Capability]()
}

func optHost(raw string) opt.Option[launch.Host] {
	if h, f := outcome.Unpack(launch.ParseHost(strings.TrimSpace(raw))); f == nil {
		return opt.Some(h)
	}
	return opt.None[launch.Host]()
}

func optLabelParse(raw string) opt.Option[launch.LabelText] {
	if l, f := outcome.Unpack(launch.ParseLabelText(strings.TrimSpace(raw))); f == nil {
		return opt.Some(l)
	}
	return opt.None[launch.LabelText]()
}
