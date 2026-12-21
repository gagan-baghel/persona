// Package rolepipeline holds the collaboration-role stage rules: the closed stage kinds, their default contracts,
// the /model-roles projection the manager serves as the collaboration catalog, and the default bug-fix stages.
//
//persona:layer library
package rolepipeline

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ValidKind reports whether kind is one of the six stage capabilities.
func ValidKind(kind string) bool {
	switch kind {
	case assistantwire.RoleStageInvestigate, assistantwire.RoleStageDesign, assistantwire.RoleStageImplement,
		assistantwire.RoleStageVerify, assistantwire.RoleStageReview, assistantwire.RoleStageCustom:
		return true
	}
	return false
}

// ContractForKind is the contract a stage of this kind keeps unless its role or the request names another.
func ContractForKind(kind string) assistantwire.RolePipelineStageContract {
	switch kind {
	case assistantwire.RoleStageInvestigate, assistantwire.RoleStageDesign:
		return assistantwire.RolePipelineStageContract{Artifact: true}
	case assistantwire.RoleStageImplement:
		return assistantwire.RolePipelineStageContract{Commit: true}
	case assistantwire.RoleStageVerify:
		return assistantwire.RolePipelineStageContract{Verdict: true}
	case assistantwire.RoleStageReview:
		return assistantwire.RolePipelineStageContract{Commit: true, Verdict: true}
	default:
		return assistantwire.RolePipelineStageContract{Summary: true}
	}
}

// ContractIsZero reports whether c names no evidence at all.
func ContractIsZero(c assistantwire.RolePipelineStageContract) bool {
	return !c.Commit && !c.Artifact && !c.Verdict && !c.Summary
}

// Order lists the catalog the way the pipeline has always shown it: the long-standing generic handles first, then
// every other role by handle.
func Order(tiers map[string]assistantwire.ModelTier) []string {
	out, seen := make([]string, 0, len(tiers)), make(map[string]bool, len(tiers))
	for _, id := range []string{"codeinsight", "dev", "fast", "review"} {
		if _, ok := tiers[id]; ok {
			out, seen[id] = append(out, id), true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(tiers)) {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
}

// FromTier is one live /model-roles worker role as the pipeline reads it. Its explicit pipeline kind, read-only
// constraint and default contract win; otherwise the handle names the defaults: codeinsight investigates, review
// reviews, qa/verify verifies, architect/design designs, another read-only role investigates, and another writable
// role implements in a worktree. A read-only or review/verify role never advertises a worktree.
func FromTier(id string, tier assistantwire.ModelTier) assistantwire.CollaborationRole {
	kind, readonly := tier.PipelineKind, tier.Readonly
	if !kind.Valid() {
		switch id {
		case "codeinsight":
			kind = assistantwire.RolePipelineStageKindInvestigate
		case "review":
			kind = assistantwire.RolePipelineStageKindReview
		case "qa", "verify":
			kind = assistantwire.RolePipelineStageKindVerify
		case "architect", "design":
			kind = assistantwire.RolePipelineStageKindDesign
		default:
			kind = assistantwire.RolePipelineStageKindImplement
			if readonly {
				kind = assistantwire.RolePipelineStageKindInvestigate
			}
		}
		readonly = readonly || slices.Contains([]string{"codeinsight", "review", "qa", "verify", "architect", "design"}, id)
	}
	worktree := kind == assistantwire.RolePipelineStageKindImplement && !readonly
	if tier.PipelineWorktree != nil {
		worktree = bool(*tier.PipelineWorktree)
	}
	if readonly || kind == assistantwire.RolePipelineStageKindReview || kind == assistantwire.RolePipelineStageKindVerify {
		worktree = false
	}
	contract := ContractForKind(string(kind))
	if tier.PipelineContract != nil && !ContractIsZero(*tier.PipelineContract) {
		contract = *tier.PipelineContract
	}
	return assistantwire.CollaborationRole{
		Role: assistantwire.CollaborationRoleSlug("@" + id), Name: cmp.Or(strings.TrimSpace(tier.DisplayName), id),
		Purpose: tier.Description, Kind: kind, Capability: string(kind), DefaultKind: kind,
		Launcher: tier.Launcher, Runtime: tier.Runtime, Channel: tier.Channel, Model: tier.Model, Effort: tier.Effort,
		DelegationMode: tier.DelegationMode, ReadOnly: readonly, Worktree: worktree,
		DefaultContract: contract, PipelineKind: kind, PipelineWorktree: worktree, PipelineContract: contract,
		Custom: !slices.Contains([]string{"codeinsight", "dev", "fast", "review"}, id),
	}
}

// Catalog projects the live /model-roles tiers into the worker stage catalog, skipping the named system handles.
func Catalog(tiers map[string]assistantwire.ModelTier, skip ...string) []assistantwire.CollaborationRole {
	out := make([]assistantwire.CollaborationRole, 0, len(tiers))
	for _, id := range Order(tiers) {
		if !slices.Contains(skip, id) {
			out = append(out, FromTier(id, tiers[id]))
		}
	}
	return out
}

// Find is the role with handle role (case-insensitive), when the catalog has one.
func Find(roles []assistantwire.CollaborationRole, role string) (assistantwire.CollaborationRole, bool) {
	for _, r := range roles {
		if strings.EqualFold(string(r.Role), role) {
			return r, true
		}
	}
	return assistantwire.CollaborationRole{}, false
}

// DefaultStages is the three-stage bug-fix pipeline a plan asks for when it enables a pipeline without naming its
// stages: the best available read-only, writing and verdict roles, each with its real launch and contract.
func DefaultStages(roles []assistantwire.CollaborationRole) []assistantwire.RolePipelineStage {
	var read, write, check *assistantwire.CollaborationRole
	for i := range roles {
		r := &roles[i]
		switch {
		case read == nil && r.ReadOnly && !r.DefaultContract.Verdict:
			read = r
		case write == nil && !r.ReadOnly:
			write = r
		case check == nil && r.DefaultContract.Verdict:
			check = r
		}
	}
	out := make([]assistantwire.RolePipelineStage, 0, 3)
	add := func(r *assistantwire.CollaborationRole, kind assistantwire.RolePipelineStageKind, prompt string) {
		if r == nil {
			return
		}
		contract := r.DefaultContract
		if ContractIsZero(contract) {
			contract = ContractForKind(string(kind))
		}
		out = append(out, assistantwire.RolePipelineStage{ID: assistantwire.RolePipelineStageID(strings.TrimPrefix(string(r.Role), "@")), Kind: kind, Role: r.Role,
			Launcher: r.Launcher, Runtime: r.Runtime, Model: r.Model, ReadOnly: r.ReadOnly, Worktree: r.Worktree && !r.ReadOnly,
			Prompt: prompt, Contract: contract})
	}
	if read != nil {
		add(read, read.Kind, "Investigate the task read-only and hand on the findings as an artifact.")
	}
	if write != nil && (read == nil || write.Role != read.Role) {
		add(write, assistantwire.RoleStageImplement, "Implement the change, prove it with the tests, and commit it.")
	}
	if check != nil && (read == nil || check.Role != read.Role) && (write == nil || check.Role != write.Role) {
		add(check, check.Kind, "Check the exact produced work and pass it or send it back with findings.")
	}
	return out
}
