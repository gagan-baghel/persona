package settings

import (
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (p *TierProposal) CardDiff(l i18n.Lang) *CardDiff {
	groups := make([]CardDiffGroup, 0, len(p.changes))
	for _, change := range p.changes {
		before, after := change.Before, change.After
		group := CardDiffGroup{Title: change.Name + " · " + change.Tier}
		var old, next []assistantwire.TierCandidate
		if before != nil {
			old = before.List()
		}
		if after != nil {
			next = after.List()
		}
		group.Candidates = candidateDiffs(l, old, next)
		group.Fields = tierFieldDiffs(l, before, after)
		groups = append(groups, group)
	}
	return NewCardDiff(l, groups)
}

func candidateDiffs(l i18n.Lang, before, after []assistantwire.TierCandidate) []CandidateDiff {
	oldMatches := make([]bool, len(before))
	newMatches := make([]int, len(after))
	for i, candidate := range after {
		if i < len(before) && before[i] == candidate {
			oldMatches[i] = true
			newMatches[i] = i + 1
		}
	}
	// Preserve exact same-slot matches first, then pair moves in original order, including duplicates.
	for i, candidate := range after {
		if newMatches[i] != 0 {
			continue
		}
		for j, old := range before {
			if !oldMatches[j] && old == candidate {
				oldMatches[j] = true
				newMatches[i] = j + 1
				break
			}
		}
	}

	models := map[string]string{}
	for _, candidates := range [][]assistantwire.TierCandidate{before, after} {
		for _, candidate := range candidates {
			name := modelShortName(candidate.Model)
			if existing, ok := models[name]; ok && existing != candidate.Model {
				models[name] = ""
			} else {
				models[name] = candidate.Model
			}
		}
	}
	rows := make([]CandidateDiff, 0, len(before)+len(after))
	for i := 0; i < max(len(before), len(after)); i++ {
		order := strconv.Itoa(i + 1)
		if i < len(before) && !oldMatches[i] {
			rows = append(rows, candidateDiff(l, before[i], models, "removed", order))
		}
		if i < len(after) {
			state := "added"
			switch found := newMatches[i]; {
			case found == i+1:
				state = "unchanged"
			case found != 0:
				state = "moved"
				order = strconv.Itoa(found) + " → " + order
			}
			rows = append(rows, candidateDiff(l, after[i], models, state, order))
		}
	}
	return rows
}

func modelShortName(id string) string {
	if i := strings.LastIndexByte(id, '/'); i >= 0 && i+1 < len(id) {
		return id[i+1:]
	}
	return id
}

func candidateDiff(l i18n.Lang, candidate assistantwire.TierCandidate, models map[string]string, state, order string) CandidateDiff {
	model := modelShortName(candidate.Model)
	if models[model] == "" {
		model = candidate.Model
	}
	var options []string
	for _, field := range []struct{ label, value string }{
		{"speed", candidate.Speed}, {"runtime", candidate.Runtime}, {"channel", candidate.Channel},
		{"planner", candidate.Orchestrator.Planner}, {"executor", candidate.Orchestrator.Executor},
	} {
		if field.value != "" {
			options = append(options, DiffLabel(l, field.label)+": "+field.value)
		}
	}
	return CandidateDiff{
		Change: state, ChangeLabel: DiffLabel(l, state), Order: order, Launcher: candidate.Launcher,
		Model: DiffDefault(l, model), ModelID: assistantwire.ApprovalModelID(candidate.Model), Effort: DiffEffort(l, candidate.Effort),
		Permission: DiffPermission(l, candidate.PermissionMode), Options: strings.Join(options, " · "),
	}
}

func tierFieldDiffs(l i18n.Lang, before, after *assistantwire.ModelTier) []CardDiffField {
	if before == nil {
		before = &assistantwire.ModelTier{}
	}
	if after == nil {
		after = &assistantwire.ModelTier{}
	}
	var fields []CardDiffField
	switch {
	case before.Description != after.Description:
		fields = append(fields, DiffField(DiffLabel(l, "description"), DiffDefault(l, before.Description), DiffDefault(l, after.Description)))
	case after.Description != "":
		fields = append(fields, CardDiffField{Label: DiffLabel(l, "description"), Before: after.Description})
	}
	for _, field := range []struct{ label, before, after string }{
		{"display_name", before.DisplayName, after.DisplayName},
		{"host", before.StartHost(), after.StartHost()},
		{"policy", before.Policy(), after.Policy()},
		{"delegation_mode", DiffDelegation(l, before.Delegation()), DiffDelegation(l, after.Delegation())},
		{"aliases", strings.Join(before.Aliases, ", "), strings.Join(after.Aliases, ", ")},
		{"prompt", before.Prompt, after.Prompt},
	} {
		if field.before != field.after {
			fields = append(fields, DiffField(DiffLabel(l, field.label), DiffDefault(l, field.before), DiffDefault(l, field.after)))
		}
	}
	if before.Readonly != after.Readonly {
		fields = append(fields, DiffField(DiffLabel(l, "readonly"), DiffBool(l, before.Readonly), DiffBool(l, after.Readonly)))
	}
	return fields
}

// DiffDelegation names a delegation mode on an approval card.
func DiffDelegation(l i18n.Lang, mode string) string {
	switch mode {
	case assistantwire.DelegationModeAlways:
		return DiffLabel(l, "delegation_always")
	default:
		return DiffLabel(l, "delegation_prefer")
	}
}

// DiffBool names a switch's state on an approval card.
func DiffBool(l i18n.Lang, on bool) string {
	if on {
		return DiffLabel(l, "readonly_on")
	}
	return DiffLabel(l, "readonly_off")
}
