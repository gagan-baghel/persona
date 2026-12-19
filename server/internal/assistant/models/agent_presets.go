package models

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Agent presets for Agents (#14672, docs/assistant/model-profiles.md "Agent presets (tiers)"): an Agent that starts
// another one (a2a_send's new Agent, dispatch_start) names a tier of the profile in use as the assistant does with
// agent_start, and reads beforehand which presets each computer can start (a2a_sessions with presets,
// dispatch_read's overview). Preset expansion itself lives solely in launch.Resolve (resolveLaunch).

// presetsWait bounds how long a list of several computers' presets waits for their launcher lists.
const presetsWait = 8 * time.Second

// Presets are the Agent presets PresetsOn read, by device id, for WritePresets.
type Presets map[string]computerPresets

// computerPresets is one computer's presets as PresetsOn read them, or why they could not be read.
type computerPresets struct {
	presets []WorkerPreset
	err     error
}

// PresetsOn reads at once, by device id, the Agent presets each of machines can start where its new Agents start
// (the models' MachinePresets in its default host, as New Agent lists them), within presetsWait. No computer is asked
// when the profile in use has no tiers.
func (c *Component) PresetsOn(ctx context.Context, machines []assistantwire.Device) Presets {
	out := map[string]computerPresets{}
	if p, err := c.ActiveTiers(ctx); err != nil || p == nil || len(p.Tiers) == 0 || len(machines) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, presetsWait)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, m := range machines {
		wg.Go(func() {
			presets, err := c.MachinePresets(ctx, m.ID, AgentStartHost(m, ""))
			mu.Lock()
			out[m.ID] = computerPresets{presets: presets, err: err}
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// WritePresets puts the presets read for machine under its line in dispatch_read's overview: one line each, with
// what it runs and when to use it.
func WritePresets(b *strings.Builder, read Presets, machine string) {
	r, ok := read[machine]
	switch {
	case !ok:
		return
	case r.err != nil:
		b.WriteString("  - its Agent presets could not be read this time\n")
		return
	}
	for _, p := range r.presets {
		fmt.Fprintf(b, "  - tier %s: %s", p.Name, p.Runs())
		if p.Description != "" {
			fmt.Fprintf(b, " (%s)", p.Description)
		}
		if p.Unavailable {
			b.WriteString("; unavailable now: its launcher's latest check failed")
		}
		b.WriteString("\n")
	}
}

// A2AComputer is one computer a2a_sessions lists with presets: where a2a_send can start an Agent, the Agent
// presets it can start there, and its projected runnable runtimes/channels/models from launch.ProjectCatalog.
type A2AComputer struct {
	Machine  string                               `json:"machine_id"`
	Name     string                               `json:"name,omitempty"`
	Online   bool                                 `json:"online"`
	Presets  []WorkerPreset                       `json:"presets,omitempty"`
	Runtimes []assistantwire.LaunchCatalogRuntime `json:"runtimes,omitempty"`
	// Unread: the computer is online but its launcher list could not be read this time.
	Unread bool `json:"presets_unread,omitempty"`
}

// A2AComputers are the computers an a2a_send launch can go to (machine: only that one), the caller's own included,
// each with its presets and projected runnable runtimes; none while launching is switched off (agents.a2a.launch).
// allowed is the root's a2aMachineAllowed.
func (s *Component) A2AComputers(ctx context.Context, cfg assistantwire.A2AConfig, machine string, allowed func(context.Context, assistantwire.A2AConfig, string) bool) []A2AComputer {
	out := []A2AComputer{}
	if !cfg.LaunchAllowed() {
		return out
	}
	var listed, online []assistantwire.Device
	for _, d := range s.host.DeviceList(ctx) {
		if machine != "" && d.ID != machine || !allowed(ctx, cfg, d.ID) {
			continue
		}
		listed = append(listed, d)
		if d.Online || d.Reachable {
			online = append(online, d)
		}
	}
	read := s.PresetsOn(ctx, online)
	runtimesByMachine := map[string][]assistantwire.LaunchCatalogRuntime{}
	if len(online) > 0 {
		for _, mc := range s.LaunchCatalog(ctx, machine) {
			runtimesByMachine[string(mc.Machine)] = mc.Runtimes
		}
	}
	for _, d := range listed {
		c := A2AComputer{Machine: d.ID, Name: d.Name, Online: d.Online || d.Reachable}
		if r, ok := read[d.ID]; ok {
			c.Presets, c.Unread = r.presets, r.err != nil
		}
		if c.Online {
			c.Runtimes = runtimesByMachine[d.ID]
		}
		out = append(out, c)
	}
	return out
}

// LaunchWhere is where the phone's card for a new a2a_send launch from an assistant conversation says it goes: the
// folder, and the resolved tier/spec summary plus any launch notices. The root passes its a2aLaunch's CWD, Tier
// (the Agent preset it named) and Resolved (nil: the folder alone), and the user's language.
func LaunchWhere(lang i18n.Lang, cwd, tier string, resolved *assistantwire.ResolvedLaunchWire) string {
	where := cwd
	if resolved == nil {
		return where
	}
	r := *resolved
	if tier != "" {
		runs := ModelTier{Launcher: cmp.Or(r.LegacyLauncher, r.Runtime), Model: r.EffectiveModel(), Effort: r.Effort, Speed: r.Speed}.Runs()
		where += i18n.T(lang, "assistant-tools.with_tier", i18n.Args{"tier": tier, "runs": runs})
	} else if m := r.EffectiveModel(); m != "" {
		where += i18n.T(lang, "assistant-tools.with_model", i18n.Args{"model": m})
	}
	if note := FormatLaunchNotices(r, lang); note != "" {
		where += " · " + note
	}
	return where
}
