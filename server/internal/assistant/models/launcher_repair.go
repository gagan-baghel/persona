package models

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Repairing launchers (docs/server/launcher-health.md "Automatic repair"): one round at a time per machine, since its launchers
// usually broke together. A CLI too old is the node's to update (launchers.repair); the rest go to an agent told to
// use manager.json's repair skill, on a quiet todo so nothing is pushed. What a round does not fix is blocked.

const LauncherRepairUpgrade = "upgrade_cli"

// RepairMachine starts repairs for current failures among the launchers covered by the periodic check.
func (c *Component) RepairMachine(ctx context.Context, d assistantwire.Device, cfg HealthConfig, eligible []string) {
	external := c.externalLauncherSet(d.ID)
	b := &c.health
	b.Mu.Lock()
	c.HealthLoadLocked(ctx)
	if b.Repairs[d.ID] != nil {
		b.Mu.Unlock()
		return
	}
	var due []LauncherHealth
	seen := map[string]bool{}
	addDue := func(h LauncherHealth) {
		if h.Launcher == "" || seen[h.Launcher] || !slices.Contains(eligible, h.Launcher) || !h.RepairNow() ||
			proto.IsExternalLauncher(h.Launcher) || external[h.Launcher] {
			return
		}
		seen[h.Launcher] = true
		due = append(due, h)
	}
	for _, r := range b.Recs {
		if r.Machine != d.ID {
			continue
		}
		if len(r.Endpoints) > 0 {
			for _, ep := range r.Endpoints {
				if ep.Launcher == "" && len(r.Endpoints) > 1 {
					continue
				}
				addDue(r.withEndpoint(ep, ""))
			}
			continue
		}
		addDue(*r)
	}
	b.Mu.Unlock()
	var todo []LauncherHealth
	for _, r := range due {
		if r.Repairs >= healthMaxRepairs {
			c.SetHealthState(ctx, d.ID, r.Launcher, HealthBlocked, fmt.Sprintf("still failing after %d repairs: %s", r.Repairs, r.Error), nil)
			continue
		}
		todo = append(todo, r)
	}
	if len(todo) == 0 {
		return
	}

	// 1. A CLI too old: the node updates it (once for the machine), then those launchers are checked again.
	upgradeNote := ""
	var outdated []string
	for _, r := range todo {
		if r.Kind == ErrKindCLIOutdated && (r.Agent == "" || r.Agent == "claude") && r.Repairs == 0 {
			outdated = append(outdated, r.Launcher)
		}
	}
	if len(outdated) > 0 {
		var res proto.LauncherRepair
		rctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		err := c.host.Call(rctx, d.ID, assistantwire.DeviceLaunchersRepair, map[string]any{"name": outdated[0], "action": LauncherRepairUpgrade}, &res)
		cancel()
		fixed := launcherFixed{Action: LauncherRepairUpgrade, At: time.Now().UTC(), OK: err == nil && res.OK, Output: textfmt.StripTerminalEscapes(res.Output)}
		if err != nil {
			fixed.Output = textfmt.Clip(textfmt.OneLine(textfmt.StripTerminalEscapes(err.Error())), 400) // an older node has no launchers.repair
		}
		c.host.Logf("launcher health: %s: updated the CLI: ok=%v %s", d.ID, fixed.OK, textfmt.Clip(fixed.Output, 160))
		for _, name := range outdated {
			c.SetHealthState(ctx, d.ID, name, "", "", &fixed)
		}
		if fixed.OK {
			for _, name := range outdated {
				if res, ok := c.ProbeLauncherHealth(ctx, d.ID, name); ok {
					rec := c.RecordHealth(ctx, d.ID, name, res)
					if cur, ok := c.LauncherHealth(ctx, d.ID, name); ok {
						rec = cur
					}
					if rec.State == HealthOK {
						c.repairWorked(ctx, d.ID, name, fixed)
					}
				}
			}
		} else {
			upgradeNote = "updating the CLI failed: " + fixed.Output + "; "
		}
	}
	var left []LauncherHealth
	for _, r := range todo {
		if now, ok := c.LauncherHealth(ctx, d.ID, r.Launcher); ok && now.RepairNow() { // not a usage limit met since
			left = append(left, now)
		}
	}
	if len(left) == 0 {
		return
	}

	// 2. The repair agent, when manager.json names its skill.
	if strings.TrimSpace(cfg.Repair.Skill) == "" {
		for _, r := range left {
			c.SetHealthState(ctx, d.ID, r.Launcher, HealthBlocked, upgradeNote+"no repair agent is configured (manager.json agents.launcher_health.repair.skill)", nil)
		}
		return
	}
	if err := c.StartRepairAgent(ctx, d, left, cfg); err != nil {
		c.host.Logf("launcher health: %s: repair agent: %v", d.ID, err)
		for _, r := range left {
			c.SetHealthState(ctx, d.ID, r.Launcher, HealthBlocked, upgradeNote+"the repair agent did not start: "+err.Error(), nil)
		}
	}
}

// StartRepairAgent starts the agent that repairs broken's launchers left, and marks them repairing.
func (c *Component) StartRepairAgent(ctx context.Context, broken assistantwire.Device, left []LauncherHealth, cfg HealthConfig) error {
	where := cfg.Repair.Machine
	if where == "" {
		where = c.host.Settings(ctx).machineID
	}
	am, ok := c.host.MachineByName(ctx, where)
	if !ok || !am.Reachable {
		return fmt.Errorf("the machine to repair from (%s) is not reachable", where)
	}
	launcher := c.StartLauncher(ctx, cfg.Repair.Launcher)
	external := c.externalLauncherSet(am.ID)
	if proto.IsExternalLauncher(launcher) || external[launcher] {
		return i18n.Err("external-adapter.purpose_unsupported")
	}
	if _, bad := c.LauncherUnusable(ctx, am.ID, launcher); bad {
		launcher = ""
		for _, r := range c.HealthRecords(ctx, HealthOK, am.ID) {
			if !proto.IsExternalLauncher(r.Launcher) && !external[r.Launcher] && (r.Agent == "" || r.Agent == "claude") {
				launcher = r.Launcher
				break
			}
		}
		if launcher == "" {
			return fmt.Errorf("no launcher works on %s to run it", am.ID)
		}
	}
	cwd := cfg.Repair.Cwd
	switch {
	case cwd == "" || cwd == "~":
		cwd = am.Home
	case strings.HasPrefix(cwd, "~/") && am.Home != "":
		cwd = path.Join(am.Home, cwd[2:])
	}
	if cwd == "" {
		return fmt.Errorf("%s has not reported its home directory yet", am.ID)
	}
	in := prompts.LauncherRepair{Skill: cfg.Repair.Skill, Machine: broken.ID, SSHHost: broken.SSHHost}
	if broken.Name != broken.ID {
		in.Name = broken.Name
	}
	names := make([]string, 0, len(left))
	for _, r := range left {
		agent := r.Agent
		if agent == "" {
			agent = "claude"
		}
		in.Launchers = append(in.Launchers, prompts.LauncherRepairItem{Name: r.Launcher, Agent: agent, Kind: r.Kind, Error: r.Error})
		names = append(names, r.Launcher)
	}
	prompt := prompts.RenderLauncherRepair(in)
	params := map[string]any{"cwd": cwd, "prompt": prompt, "tab_name": "launcher-repair", "permission_mode": cfg.Repair.Permission}
	sctx, cancel := context.WithTimeout(ctx, c.host.TaskStartTimeout())
	defer cancel()
	resolved, _, err := c.ResolveLaunch(c.host.WithRequestDevices(sctx, am), LaunchResolveReq{
		Draft: assistantwire.LaunchDraftInput{
			Machine: am.ID, Workdir: cwd, Launcher: launcher, LegacyPermissionMode: cfg.Repair.Permission,
		},
		DraftFn: launchadapt.DraftFromLauncherRepair, Target: &am, KeepLegacyDefaults: true,
		Caller: assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
	})
	if err != nil {
		return err
	}
	started, err := c.host.StartResolvedFrom(sctx, resolved, params, "launcher_repair")
	if err != nil {
		c.RecordStartFailure(ctx, am.ID, launcher, err)
		return err
	}
	c.RecordStartSuccess(ctx, am.ID, launcher)
	sid := started.SessionID
	// A quiet todo with no conversation: the hub pushes nothing about its agent, and nothing tells a conversation.
	title := fmt.Sprintf("修复 %s 上的启动器", broken.Name)
	todoID, err := c.host.NewLinkedTodo(ctx, title, prompt, am.ID, sid, cwd, started.Agent)
	if err != nil {
		c.host.Logf("launcher health: %s: repair todo: %v", broken.ID, err)
	}
	fixed := launcherFixed{Action: "agent", At: time.Now().UTC(), Machine: am.ID, SessionID: sid, TodoID: todoID}
	for _, name := range names {
		c.SetHealthState(ctx, broken.ID, name, HealthRepairing, "", &fixed)
	}
	b := &c.health
	b.Mu.Lock()
	b.Repairs[broken.ID] = &machineRepair{Machine: broken.ID, Launchers: names, AgentMachine: am.ID, SessionID: sid, TodoID: todoID, StartedAt: fixed.At}
	c.healthSaveLocked(ctx)
	b.Mu.Unlock()
	c.host.Logf("launcher health: %s: repair agent %s on %s for %s", broken.ID, textfmt.Short(sid), am.ID, strings.Join(names, ", "))
	return nil
}

// FollowRepairs checks again the launchers of each repair agent that stopped (or ran out of time): those that work
// now are fixed, the rest blocked.
func (s *Component) FollowRepairs(ctx context.Context, cfg HealthConfig) {
	b := &s.health
	b.Mu.Lock()
	s.HealthLoadLocked(ctx)
	list := make([]machineRepair, 0, len(b.Repairs))
	for _, r := range b.Repairs {
		list = append(list, *r)
	}
	b.Mu.Unlock()
	for _, rep := range list {
		age := time.Since(rep.StartedAt)
		if age < repairSettle {
			continue
		}
		c, found := s.host.Session(ctx, rep.AgentMachine, rep.SessionID)
		stopped := !found || (c.State != proto.StateWorking && c.State != proto.StateNeedsYou && c.Status != proto.StatusWorking)
		if !stopped && age < repairDeadline {
			continue
		}
		said := ""
		if found && strings.TrimSpace(c.LastText) != "" {
			said = "; the repair agent said: " + textfmt.Clip(textfmt.OneLine(textfmt.StripTerminalEscapes(c.LastText)), 300)
		}
		d, ok := s.host.Device(ctx, rep.Machine)
		if !ok || !d.Reachable {
			if age < 2*repairDeadline {
				continue // check when it is back
			}
			for _, name := range rep.Launchers {
				s.SetHealthState(ctx, rep.Machine, name, HealthBlocked, "the machine was not reachable to check after the repair"+said, nil)
			}
		} else {
			for _, name := range rep.Launchers {
				res, ok := s.ProbeLauncherHealth(ctx, rep.Machine, name)
				if !ok {
					s.SetHealthState(ctx, rep.Machine, name, HealthBlocked, "could not check it after the repair"+said, nil)
					continue
				}
				rec := s.RecordHealth(ctx, rep.Machine, name, res)
				if cur, ok := s.LauncherHealth(ctx, rep.Machine, name); ok {
					rec = cur
				}
				if rec.State == HealthOK {
					s.repairWorked(ctx, rep.Machine, name, launcherFixed{Action: "agent", At: rep.StartedAt, Machine: rep.AgentMachine,
						SessionID: rep.SessionID, TodoID: rep.TodoID, Output: strings.TrimPrefix(said, "; the repair agent said: ")})
					continue
				}
				s.SetHealthState(ctx, rep.Machine, name, HealthBlocked, "still failing after the repair agent: "+rec.Error+said, nil)
			}
		}
		b.Mu.Lock()
		delete(b.Repairs, rep.Machine)
		s.healthSaveLocked(ctx)
		b.Mu.Unlock()
	}
}
