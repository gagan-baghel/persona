package models

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// The In-meeting conversation's model (meeting.room, #7980, #20011, docs/assistant/model-config.md "Meeting minutes and
// the in-meeting conversation (#7980)"). A room requires full guest isolation (stripped built-in tools, isolated owner
// setup, strict MCP allowlist): built-in Claude Code CLI / Messages API satisfies this by default, and any verified
// runtime launcher on the assistant's computer that explicitly advertises caps.guest_isolation (proto.Launcher.GuestIsolation)
// opts into the same contract. Non-Claude launchers without verified GuestIsolation remain refused fail-closed.

var errMeetingRoomClaudeOnly = i18n.Err("assistant-models.err_meeting_room_claude_only")

// guestIsolatedLauncher reports whether launcher l explicitly advertises verified guest-room isolation support.
func guestIsolatedLauncher(l proto.Launcher) bool {
	return l.Assistant && l.GuestIsolation
}

// roomGuestProviderCompatible reports whether provider v is backed by a verified guest-isolated runtime on p's machine.
func roomGuestProviderCompatible(p ModelPurpose, v ModelProvider) bool {
	if !strings.HasPrefix(v.ID, "launcher.") || len(v.guestMachines) == 0 {
		return false
	}
	if p.MachineID == "" {
		return true
	}
	return slices.Contains(v.guestMachines, p.MachineID)
}

// RuntimeSource: a launcher a runtime adds to a machine's list (DSH, Paseo, agy…), not one of the machine's own shell
// or PATH launchers, a provider added in Persona or plain claude.
func RuntimeSource(raw string) bool {
	source := compat.Source(raw)
	return source != "" && source != "persona" && source != "builtin" && !MachineSource(source)
}

// claudeCodeProvider: provider v, as Model settings lists it, starts Claude Code's CLI. A provider added in Persona is
// told by its record: a direct API one by its protocol, a launcher by its agent.
func claudeCodeProvider(v ModelProvider, stored []StoredLauncher) bool {
	if !strings.HasPrefix(v.ID, "launcher.") {
		return false // a hub.json connection or a plugin: never started as a launcher
	}
	for _, l := range stored {
		if v.ID == "launcher."+l.Name {
			if l.Kind == "api" {
				return MessagesAPI(l.API)
			}
			return l.AgentType() == "claude"
		}
	}
	return v.Kind == "launcher" && (v.Agent == "" || v.Agent == "claude")
}

// providerNamed is provider id as Model settings lists it, or, when the list does not have it (a wrapper only a
// machine's own list names), a launcher of that name with the agent its name tells.
func providerNamed(id string, providers []ModelProvider) ModelProvider {
	if i := slices.IndexFunc(providers, func(v ModelProvider) bool { return v.ID == id }); i >= 0 {
		return providers[i]
	}
	name := strings.TrimPrefix(id, "launcher.")
	return ModelProvider{ID: id, Name: name, Kind: "launcher", Agent: viewAgent(LauncherView{Name: name})}
}

// ownLauncher is provider's name when it is one of a computer's own launchers (its shell's, its PATH's, a runtime's
// or a hub.json wrapper): not a provider added in Persona, which is the same on every computer, nor plain claude.
func ownLauncher(provider string, stored []StoredLauncher) (string, bool) {
	name, launcher := strings.CutPrefix(provider, "launcher.")
	if !launcher || name == "claude" || slices.ContainsFunc(stored, func(l StoredLauncher) bool { return l.Name == name }) {
		return "", false
	}
	return name, true
}

// onRoomMachine is provider v as the assistant's computer, where rooms start, runs it. here is that computer's
// launchers with hub.json's applied (sessionLaunchers, roomLaunchers). One of its own launchers runs the agent its entry
// there says, hub.json's agent_type included: Model settings' list keeps the first computer's entry for a name several
// have, which may run another agent. Runtime launchers are refused unless they explicitly advertise verified
// GuestIsolation (opt-in #20011). A launcher here does not name keeps the list's word, and one the list does not have
// either is not refused on a guess (providerNamed).
func onRoomMachine(v ModelProvider, stored []StoredLauncher, here []assistantwire.ConfiguredLauncher) (ModelProvider, bool, bool) {
	name, own := ownLauncher(v.ID, stored)
	if !own {
		// Persona-managed non-Claude launcher (e.g. managed agy): check whether the machine's list gives it GuestIsolation.
		if !claudeCodeProvider(v, stored) {
			if i := slices.IndexFunc(here, func(l assistantwire.ConfiguredLauncher) bool { return l.Name == strings.TrimPrefix(v.ID, "launcher.") }); i >= 0 && guestIsolatedLauncher(here[i].Launcher) {
				return v, true, true
			}
		}
		return v, true, false
	}
	i := slices.IndexFunc(here, func(l assistantwire.ConfiguredLauncher) bool { return l.Name == name })
	if i < 0 {
		return v, true, false
	}
	if RuntimeSource(here[i].Source) {
		if guestIsolatedLauncher(here[i].Launcher) {
			return v, true, true
		}
		return v, false, false
	}
	v.Agent = here[i].AgentType
	return v, true, guestIsolatedLauncher(here[i].Launcher)
}

// roomProvider is provider as the assistant's computer runs it (onRoomMachine), and whether it satisfies meeting.room's
// isolation requirement (built-in Claude Code CLI / Messages API, or an opt-in verified GuestIsolation runtime).
func roomProvider(provider string, providers []ModelProvider, stored []StoredLauncher, here []assistantwire.ConfiguredLauncher) (ModelProvider, bool) {
	v, ok, isolatedRuntime := onRoomMachine(providerNamed(provider, providers), stored, here)
	if !ok {
		return v, false
	}
	return v, isolatedRuntime || claudeCodeProvider(v, stored)
}

// roomGuestIsolationAllowed reports whether machine's launcher name advertises verified GuestIsolation.
func (c *Component) roomGuestIsolationAllowed(ctx context.Context, machine, name string) bool {
	if machine == "" || name == "" {
		return false
	}
	l, ok := c.TargetMachineLauncher(ctx, machine, name)
	return ok && guestIsolatedLauncher(l.Launcher)
}

// roomLaunchers is machine's launchers as onRoomMachine reads them, hub.json's applied (sessionLaunchers): asked of its
// node now when live (a save, as the picker asks; name is the launcher picked, listed even while hidden), else as last
// seen (zshrcLaunchers: what Model settings lists, without asking a node). A list that does not come now is the last
// one seen, and with none, hub.json's entries alone: a wrapper configured there is told by the agent it was given
// even while its node can't answer.
func (c *Component) roomLaunchers(ctx context.Context, machine, name string, live bool) []assistantwire.ConfiguredLauncher {
	if machine == "" {
		return nil
	}
	if live {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if list, err := c.PickerLaunchers(WithUnhidden(cctx, name), machine); err == nil {
			return list
		}
	}
	var seen []assistantwire.ConfiguredLauncher
	for _, m := range c.ZshrcLaunchers(ctx, false) {
		if m.MachineID != machine {
			continue
		}
		for _, l := range m.Launchers {
			l.Source = cmp.Or(compat.Source(l.Source), "zshrc") // as machineLaunchers reads the node's list
			seen = append(seen, assistantwire.ConfiguredLauncher{Launcher: l})
		}
	}
	return SessionLaunchers(seen, c.host.Hello(ctx).Models.Launchers[machine])
}

// roomClaudeCode: provider runs Claude Code's CLI on machine, the assistant's computer where rooms start, as its node
// lists its launchers now (roomLaunchers): another agent or a runtime's launcher there is refused, even when another
// computer runs Claude Code under the same name, and a Claude Code one is taken even when another computer's is not.
func (c *Component) roomClaudeCode(ctx context.Context, machine, provider string, providers []ModelProvider) bool {
	stored := c.StoredLaunchers(ctx)
	var here []assistantwire.ConfiguredLauncher
	if name, own := ownLauncher(provider, stored); own {
		here = c.roomLaunchers(ctx, machine, name, true)
	} else if name, ok := strings.CutPrefix(provider, "launcher."); ok && name != "" && name != "claude" {
		here = c.roomLaunchers(ctx, machine, name, true)
	}
	_, ok := roomProvider(provider, providers, stored, here)
	return ok
}

// roomNotClaudeStatus is meeting.room's status when what it would start on is not Claude Code on the assistant's
// computer (here, roomLaunchers as last seen): it follows a main chat on Codex or on a runtime, say, which the provider
// list may not name. Rooms cannot start until a Claude Code launcher is picked for it. "" when it is, and for any other
// purpose.
func roomNotClaudeStatus(l i18n.Lang, p ModelPurpose, providers []ModelProvider, stored []StoredLauncher, here []assistantwire.ConfiguredLauncher) string {
	if p.ID != kb.PurposeMeetingRoom || p.Effective.Provider == "" {
		return ""
	}
	v, ok := roomProvider(p.Effective.Provider, providers, stored, here)
	if ok {
		return ""
	}
	return Mc(l, "status_meeting_room_not_claude", i18n.Args{"launcher": cmp.Or(v.Name, v.ID)})
}
