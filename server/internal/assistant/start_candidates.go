package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

// startCandidate is one preset a start-defaults rule may choose on a machine: whether it can start there now, and
// why not. Availability mirrors the start path exactly (a hidden launcher whose health check passes still counts,
// an absent health record leaves a preset offered), so a preview and a real start never disagree.
type startCandidate struct {
	Name      string
	Launcher  string
	Agent     string // configured metadata from the same inventory; empty means unknown, never guessed
	Available bool
	Reason    string // why it cannot start now; "" when Available
}

// startCandidateSource lists the presets a rule can pick from on a machine. The built-in source reads the active
// model profile with the machine's launcher list and health, the same data GET /api/v1/assistant/worker-presets
// serves. A dynamic candidates source implements this one interface and is set on the Service at construction:
// rule matching, priority/weight selection and the per-try retry reset in start_defaults.go stay unchanged.
type startCandidateSource interface {
	candidates(ctx context.Context, machine string, names []string) (map[string]startCandidate, error)
}

// requestedStartCandidateNames limits availability work to the rule's choices, without changing their declared order.
func requestedStartCandidateNames(choices []PresetChoice) []string {
	names := make([]string, 0, len(choices))
	seen := make(map[string]bool, len(choices))
	for _, choice := range choices {
		if choice.Name == "" || seen[choice.Name] {
			continue
		}
		seen[choice.Name] = true
		names = append(names, choice.Name)
	}
	return names
}

// candidateSource answers with the Service's source, or the model-profile one when none was injected.
func (s *Service) candidateSource() startCandidateSource {
	if s.startCandidates != nil {
		return s.startCandidates
	}
	return profileCandidateSource{s: s}
}

// profileCandidateSource is the built-in startCandidateSource: the active model profile's tiers, judged on the
// machine's own launcher list and health (launchersHere, hiddenUsable, launcherUnusable), never pickerTiers'
// filtered list, which would hide the reason a preset was passed over.
type profileCandidateSource struct{ s *Service }

// candidates are the presets names (or their aliases) on machine: a preset with several candidates is available when
// any is. Under an explicit ordered policy it offers the first available candidate in declared order; under the default
// pace policy it matches pickTierCandidate's default priority (agy > Claude family > other non-Codex > Codex fallback).
// With none available it says why its first is not.
func (p profileCandidateSource) candidates(ctx context.Context, machine string, names []string) (map[string]startCandidate, error) {
	prof, err := p.s.models().ActiveTiers(ctx)
	if err != nil {
		return nil, err
	}
	if prof == nil {
		return map[string]startCandidate{}, nil
	}
	// Read the ordinary inventory once. Explicitly requested hidden launchers still start (#4661); cache each
	// unhidden probe and its metadata, including a false result, so repeated tiers never repeat its launcher-list RPC.
	avail := p.s.models().AvailabilityOn(machine)
	out := make(map[string]startCandidate, len(names))
	for _, name := range names {
		own, ok := prof.LookupTier(name)
		if !ok {
			continue
		}
		tier := prof.Tiers[own]
		list := p.s.models().ReprojectCandidates(ctx, tier.List())
		if tier.Policy() == models.CandidatePolicyOrdered || len(list) <= 1 {
			var c startCandidate
			for i, cand := range list {
				available, reason, agent := avail.Check(ctx, cand.Launcher, cand.Model)
				if i == 0 || available {
					c = startCandidate{Name: name, Launcher: cand.Launcher, Agent: agent, Available: available, Reason: reason}
				}
				if available {
					break
				}
			}
			out[name] = c
			continue
		}
		var first startCandidate
		var availableList []startCandidate
		for i, cand := range list {
			available, reason, agent := avail.Check(ctx, cand.Launcher, cand.Model)
			row := startCandidate{Name: name, Launcher: cand.Launcher, Agent: agent, Available: available, Reason: reason}
			if i == 0 {
				first = row
			}
			if available {
				availableList = append(availableList, row)
			}
		}
		if len(availableList) == 0 {
			out[name] = first
			continue
		}
		ordered := models.SelectReplacementCandidates(availableList, func(c startCandidate) (string, string) {
			return c.Launcher, c.Agent
		}, models.IsRunbookOpsTier(own, tier.Description))
		out[name] = ordered[0]
	}
	return out, nil
}
