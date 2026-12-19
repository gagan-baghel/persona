package models

import (
	"cmp"
	"context"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// ---- a new Agent whose start goes to an engine that runs only its own launchers (#8140) ----
//
// Paseo runs every session with a provider of its own: on a computer whose start host is Paseo, a launcher of the login
// shell's, a provider kept in Persona and plain claude never run. The owner's rule (docs/integrations/paseo.md "A
// launcher Paseo does not have"): a preset or task that names a launcher Paseo does not have gets one of Paseo's
// providers of the same kind of agent, chosen here and said on the task (its why, agent_start's answer and card, New
// Agent's note); with none of that kind it is refused with the reason, never run as another kind of agent or on another
// account unsaid. The engine's node and bridge hold every start to the same rule, and say what they ran instead
// (proto.StartInstead), which the task then names too (startInsteadNote).

// AgentStartHost is the engine host a new Agent's start on m opens in when that is a runtime (Paseo, Cindy): the one
// the start names, else m's default. "" for a terminal host, whose launchers are the machine's own as before.
func AgentStartHost(m assistantwire.Device, asked string) string {
	if h := cmp.Or(asked, m.Engine); proto.RuntimeEngine(h) {
		return h
	}
	return ""
}

// StartInsteadNote is what a start's answer says the engine ran in place of what was asked (proto.StartInstead: the
// node's word, as the bridge gave it) in the user's language, for a task's why and agent_start's answer; "" when it
// ran as asked.
func (c *Component) StartInsteadNote(ctx context.Context, m assistantwire.Device, in *proto.StartInstead, ran proto.Session) string {
	if in == nil {
		return ""
	}
	host := cmp.Or(AgentStartHost(m, ran.Host), m.Engine)
	return apierr.StartInstead(c.host.Lang(ctx), cmp.Or(proto.EngineNames[host], host), textfmt.FirstNonEmpty(m.Name, m.ID), in, ran)
}

// RanLauncher is the launcher a start ran: the session's when the engine says it ran another in place of the one asked
// for (proto.StartInstead), else asked. Its health and use are recorded under it.
func RanLauncher(asked string, in *proto.StartInstead, ran proto.Session) string {
	if in != nil && in.Launcher != "" && ran.Launcher != "" {
		return ran.Launcher
	}
	return asked
}

// launcherKindOn is the kind of agent launcher name starts for a start on machine (claude, codex, traex…): a provider
// kept in Persona's agent, hub.json's word for it there, the machine's last list's, else what its name says (codex,
// traex and omp by name, else Claude Code).
func (c *Component) launcherKindOn(ctx context.Context, machine, name string) string {
	if m, ok := c.ManagedNamed(ctx, name); ok {
		return m.AgentType()
	}
	if l, ok := c.ConfiguredLauncher(ctx, machine, name); ok && l.AgentType != "" {
		return l.AgentType
	}
	if a := c.LastSeenAgent(ctx, machine, name).Agent; a != "" {
		return a
	}
	switch name {
	case "codex", "traex", "omp", "agy":
		return name
	}
	return "claude"
}

// sameKindLauncher is the provider of engine host that stands in for a launcher of agent kind kind it does not have,
// as the engine's bridge picks it (integrations/paseo sameKindProvider): among its own launchers (Source host), in its
// order (its default first), its built-in of that kind (named kind) first, else the first of that kind. "" when it has
// none: nothing of another kind stands in.
func sameKindLauncher(list []proto.Launcher, host, kind string) string {
	if kind == "" {
		return ""
	}
	first := ""
	for _, l := range list {
		if compat.Source(l.Source) != host || entryKind(l, host) != kind {
			continue
		}
		if l.Name == kind {
			return l.Name
		}
		if first == "" {
			first = l.Name
		}
	}
	return first
}

// entryKind is the kind of agent an engine's launcher starts, as its list says it: Claude Code ("" or claude), Codex,
// or another the apps know; the engine's catch-all (its own id: Paseo's agents the apps do not know) names no kind.
func entryKind(l proto.Launcher, host string) string {
	switch l.Agent {
	case "", "claude":
		return "claude"
	case host:
		return ""
	}
	return l.Agent
}

// KindName is how a refusal names a kind of agent: the harness's name, or the kind itself for one Persona has no name
// for (traex).
func KindName(kind string) string {
	switch kind {
	case "claude", "codex", "agy", "omp":
		return harnessName(kind)
	}
	return kind
}
