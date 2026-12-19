package models

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A conversation keeps the agent it started on: Claude Code can't resume a Codex thread, nor Codex a Claude transcript
// (node/assistant_agent.go assistantResumeLauncher). A launcher of the other kind picked for a message in an existing
// conversation is refused here, saying so, instead of the node quietly running the message on the conversation's own
// launcher while the app shows the pick (#4662). The Main chat setting, which nobody picked for this message, still
// gives way on the node.

// LauncherOtherKind refuses a pick of another agent kind; the app gets 409 launcher_other_kind with the kinds.
type LauncherOtherKind struct {
	conversationAgent, launcher, launcherAgent string
}

func (e *LauncherOtherKind) Message() error {
	return i18n.Err("assistant-start.launcher_other_kind", i18n.Args{
		"launcher": e.launcher, "launcher_agent": harnessName(e.launcherAgent), "conversation_agent": harnessName(e.conversationAgent),
	})
}

func (e *LauncherOtherKind) Error() string { return e.Message().Error() }

// RpcError is the refusal as the hub passes it on (apierr.Call: 409, data flattened into the body).
func (e *LauncherOtherKind) RpcError(l i18n.Lang) *rpc.Error {
	data, _ := json.Marshal(map[string]string{
		"conversation_agent": e.conversationAgent, "launcher": e.launcher, "launcher_agent": e.launcherAgent, "delivered": "none",
	})
	return &rpc.Error{Code: assistantwire.CodeLauncherOtherKind, Message: i18n.Localize(e.Message(), l), Data: data}
}

// AssistantKind is the conversation kind an agent name stands for, or "" when unknown,
// as the node tells a conversation's kind.
func AssistantKind(agent string) string {
	switch agent {
	case "claude", "codex", "agy", "pi", "opencode", "omp", "dsh", "grok", "gemini", "qwen", "kimi", "droid", "cursor", "traex":
		return agent
	}
	return ""
}

// OtherKindPick refuses launcher, picked for a message to conversation sid on machine, when it runs the other agent
// kind. Anything unknown (a conversation the machine doesn't list or a launcher list that didn't come) lets
// the message go as before: nothing is refused on a guess.
func (s *Component) OtherKindPick(ctx context.Context, machine, sid, launcher string) error {
	c, known := s.host.Session(ctx, machine, sid)
	conv := AssistantKind(c.Agent)
	if !known {
		return nil
	}
	if conv == "" {
		if c.SourceKind == proto.SourceRuntime {
			return s.host.LogicalAdapterPick(ctx, machine, c, launcher)
		}
		return nil
	}
	machine = s.host.LogicalExecutionMachine(ctx, machine, sid)
	var picked string
	if proto.IsExternalLauncher(launcher) {
		agent, err := s.externalLauncherAgent(ctx, machine, launcher)
		if err != nil {
			return err
		}
		picked = AssistantKind(agent)
	} else {
		picked = AssistantKind(s.LauncherAgent(ctx, machine, launcher))
	}
	if picked == "" {
		// A runtime must attest its connection even when its display kind is
		// unknown. Native aliases still retain the no-guessing behavior.
		return s.host.LogicalAdapterPick(ctx, machine, c, launcher)
	}
	if picked == conv {
		return s.host.LogicalAdapterPick(ctx, machine, c, launcher)
	}
	return &LauncherOtherKind{conversationAgent: conv, launcher: launcher, launcherAgent: picked}
}

// LauncherAgent is the agent launcher name runs on machine: plain claude, a managed launcher's type, or the machine's
// picker entry; "" when it can't tell.
func (c *Component) LauncherAgent(ctx context.Context, machine, name string) string {
	if memo := TaskViewMemoFrom(ctx); memo != nil {
		return memo.agents.read(taskViewLauncherKey{machine, name}, func() string {
			return c.readLauncherAgent(ctx, machine, name)
		})
	}
	return c.readLauncherAgent(ctx, machine, name)
}

func (c *Component) readLauncherAgent(ctx context.Context, machine, name string) string {
	if proto.IsExternalLauncher(name) {
		agent, _ := c.externalLauncherAgent(ctx, machine, name)
		return agent
	}
	if AssistantKind(name) != "" {
		return name
	}
	if m, managed := c.ManagedNamed(ctx, name); managed {
		return m.AgentType()
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	picker, err := c.PickerLaunchers(cctx, machine)
	if err != nil {
		return ""
	}
	for _, l := range picker {
		if l.Name == name {
			return cmp.Or(l.AgentType, l.Agent)
		}
	}
	return ""
}

// LauncherRuntimeSource reports the runtime source of launcher name on machine when it is a
// runtime-sourced connection (RuntimeSource), or "" for native, managed, external, or unknown launchers.
func (c *Component) LauncherRuntimeSource(ctx context.Context, machine, name string) string {
	if name == "" || proto.IsExternalLauncher(name) {
		return ""
	}
	if _, managed := c.ManagedNamed(ctx, name); managed {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	picker, err := c.PickerLaunchers(cctx, machine)
	if err != nil {
		return ""
	}
	for _, l := range picker {
		if l.Name == name {
			if RuntimeSource(l.Source) {
				return l.Source
			}
			return ""
		}
	}
	return ""
}
