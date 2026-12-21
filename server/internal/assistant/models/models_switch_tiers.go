package models

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Switch all models and the active profile's Agent presets. A switch is meant to lose nothing:
//
//   - The thinking-level ladder: a target the request names no level for keeps its own level while the new model takes
//     it, else gets its rung of the ladder (core deep, dev medium-high, economy light), so core / dev / economy never
//     collapse into one level. Every level passes the tier check before it is written.
//   - Presets with several paced candidates (a balanced pool) are kept as they are unless tiers_mode is all; the undo
//     receipt brings a replaced pool back.

// The ladders, strongest preference first. A rung the model does not take is passed over.
var (
	deepEffortLadder  = []string{"xhigh", "high", "max", "ultra", "medium", "low", "minimal"}
	midEffortLadder   = []string{"high", "medium", "xhigh", "low", "max", "minimal"}
	lightEffortLadder = []string{"low", "medium", "minimal", "high"}
	// otherEffortLadder is for a target whose name says nothing about depth: the middle of the scale.
	otherEffortLadder = []string{"medium", "high", "low", "xhigh", "minimal", "max"}
)

// effortLadder is the rungs for a preset or purpose by what its name (or a usual older name) says about depth.
func effortLadder(name string) []string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "core", "strong", "deep", "heavy", "max":
		return deepEffortLadder
	case "dev", "standard", "default", "normal":
		return midEffortLadder
	case "economy", "eco", "fast", "cheap", "light", "lite", "quick", "mini":
		return lightEffortLadder
	}
	return otherEffortLadder
}

// losslessEffort is the level a switch gives name when the request names none: was while the model takes it, else
// the first rung of name's ladder the model takes, else "" (the provider's default).
func losslessEffort(name, was string, levels []string) string {
	return cmp.Or(losslessEfforts(name, was, levels)...)
}

// losslessEfforts is every level losslessEffort would try, in order, among those the model takes.
func losslessEfforts(name, was string, levels []string) []string {
	var out []string
	add := func(e string) {
		if e != "" && slices.Contains(levels, e) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	add(strings.TrimSpace(was))
	for _, e := range effortLadder(name) {
		add(e)
	}
	return out
}

// switchEffortLevels is the thinking levels provider's model (its default model for "") takes, weakest first, and
// whether the model takes none at all: the levels its agent or API takes, narrowed to what the model catalog says.
func (c *Component) switchEffortLevels(ctx context.Context, provider ModelProvider, model string) ([]string, bool) {
	vocab := ProviderEffortVocab(provider.Kind, provider.Agent)
	if provider.Kind == "api" {
		vocab = proto.EffortLevels
	}
	model = strings.TrimSpace(cmp.Or(model, provider.Model))
	if proto.IsOrchestratorModelID(model) {
		return nil, true
	}
	trimmed := strings.TrimSpace(proto.TrimModelWindow(model))
	for _, m := range provider.Models {
		if !strings.EqualFold(m.ID, model) && !strings.EqualFold(strings.TrimSpace(proto.TrimModelWindow(m.ID)), trimmed) {
			continue
		}
		if m.NoEffort {
			return nil, true
		}
		known := m.AllEfforts
		if len(known) == 0 {
			known = m.Efforts
		}
		if len(known) > 0 {
			return proto.ProjectEfforts(known, vocab), false
		}
		break
	}
	if known := provider.ModelEfforts[model]; len(known) > 0 {
		return proto.ProjectEfforts(known, vocab), false
	}
	return vocab, false
}

// balancedPool reports whether t spreads Agents over several candidates by quota headroom.
func balancedPool(t ModelTier) bool {
	return len(t.Candidates) > 1 && t.CandidatePolicy != assistantwire.CandidatePolicyOrdered || t.Balanced
}

func (s *switchAllPlan) planTiers() error {
	if s.balanced() {
		return s.planBalancedTiers()
	}
	p, c, ctx := s.plan, s.plan.next.c, s.plan.next.ctx
	const kind = assistantwire.ModelSwitchTargetKindPreset
	state, err := c.ReadModelProfileState(ctx)
	if err != nil {
		return err
	}
	revision, _, err := p.store.SettingWithRevision(ctx, ModelProfilesKey, new(ModelProfiles))
	if err != nil {
		return err
	}
	profiles, _, err := c.ReadModelProfiles(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(profiles.Profiles, func(v ModelProfile) bool { return v.ID == state.Active })
	if state.Active == "" || i < 0 {
		s.skip(kind, "", "", assistantwire.ModelSwitchSkipCodeNoActiveProfile, "")
		return nil
	}
	profile := profiles.Profiles[i]
	s.out.ActiveProfileID, s.out.ActiveProfileName = assistantwire.ModelSwitchProfileID(profile.ID), profile.Name
	launcher, ok := strings.CutPrefix(s.provider.ID, "launcher.")
	if !ok || s.provider.Kind != "launcher" {
		for _, name := range slices.Sorted(maps.Keys(profile.Tiers)) {
			s.skip(kind, name, cmp.Or(profile.Tiers[name].DisplayName, name), assistantwire.ModelSwitchSkipCodeLauncherRequired, "")
		}
		return nil
	}
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return err
	}
	agentFor := func(machine, name string) string {
		return c.LauncherAgent(ctx, cmp.Or(machine, c.host.Settings(ctx).machineID), name)
	}
	levels, none := c.switchEffortLevels(ctx, s.provider, s.in.Model)
	tiers := maps.Clone(profile.Tiers)
	before := map[string]ModelTier{}
	for _, name := range slices.Sorted(maps.Keys(profile.Tiers)) {
		t := profile.Tiers[name]
		label := cmp.Or(t.DisplayName, name)
		if balancedPool(t) && s.in.TiersMode != assistantwire.ModelSwitchTiersModeAll {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeBalancedKept, "")
			continue
		}
		efforts := []string{s.in.Effort}
		if s.in.Effort == "" {
			efforts = []string{""}
			if !none {
				efforts = append(losslessEfforts(name, t.Effort, levels), "")
			}
		}
		var next ModelTier
		var reason error
		for _, effort := range efforts {
			cand := TierCandidate{Launcher: launcher, Model: s.in.Model, Effort: effort, Speed: t.Speed, PermissionMode: t.PermissionMode}
			if checkTierCandidate(name, cand, stored, agentFor) != nil {
				cand.PermissionMode = "" // a mode the new launcher does not take falls back to its default
			}
			if reason = checkTierCandidate(name, cand, stored, agentFor); reason != nil {
				continue
			}
			next = t
			next.Candidates, next.CandidatePolicy, next.Balanced = nil, "", false
			next.SetFirst(cand)
			next.Normalize()
			break
		}
		if reason != nil {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeIncompatible, i18n.Localize(reason, s.lang))
			continue
		}
		if err := CheckTierModel(name, next, &t); err != nil {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeInvalidModel, i18n.Localize(err, s.lang))
			continue
		}
		if !balancedPool(t) && t.Launcher == next.Launcher && t.Model == next.Model && t.Effort == next.Effort {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeAlreadyMatches, "")
			continue
		}
		before[name], tiers[name] = t, next
		s.out.Changes = append(s.out.Changes, assistantwire.ModelSwitchChange{
			Kind: kind, ID: assistantwire.ModelSwitchTargetID(name), Name: label,
			Before: s.summary(assistantwire.ModelBinding{Provider: LauncherProvider(t.Launcher), Model: t.Model, Effort: t.Effort}),
			After:  s.summary(assistantwire.ModelBinding{Provider: LauncherProvider(next.Launcher), Model: next.Model, Effort: next.Effort}),
		})
	}
	if len(before) == 0 {
		return nil
	}
	profile.Tiers, profile.UpdatedAt = tiers, time.Now().UTC()
	profiles.Profiles = slices.Clone(profiles.Profiles)
	profiles.Profiles[i] = profile
	profiles.Revision++ // a profile edit made from the catalog read before this switch now conflicts
	p.profiles = &overrideProfilesWrite{revision: revision, value: profiles}
	s.tiers = &overrideUndoTiers{Profile: profile.ID, AfterRevision: revision + 1, Before: before}
	return nil
}

// planRestoreTiers puts back the presets a Switch all models changed, or removes the profile a balanced switch
// auto-created, if neither the model profile catalog nor its active state was written since.
func (p *overridePlan) planRestoreTiers(undo overrideUndoTiers, out *assistantwire.ModelOverrideRestoreResult) error {
	c, ctx := p.live.c, p.live.ctx
	revision, _, err := p.store.SettingWithRevision(ctx, ModelProfilesKey, new(ModelProfiles))
	if err != nil {
		return err
	}
	if revision != undo.AfterRevision {
		return ErrModelConflict
	}
	profiles, _, err := c.ReadModelProfiles(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(profiles.Profiles, func(v ModelProfile) bool { return v.ID == undo.Profile })
	if i < 0 {
		return ErrModelConflict
	}
	if undo.CreatedProfile {
		var state ModelProfileState
		stateRev, _, err := p.store.SettingWithRevision(ctx, ModelProfileStateKey, &state)
		if err != nil {
			return err
		}
		if stateRev != undo.StateAfterRevision || state.Active != undo.Profile {
			return ErrModelConflict
		}
		profiles.Profiles = slices.Delete(slices.Clone(profiles.Profiles), i, i+1)
		profiles.Revision++
		state.Active = undo.PreviousActive
		state.At = time.Now().UTC()
		p.profiles = &overrideProfilesWrite{revision: revision, value: profiles}
		p.profileState = &overrideProfileStateWrite{revision: stateRev, value: state}
		return nil
	}
	profile := profiles.Profiles[i]
	profile.Tiers = maps.Clone(profile.Tiers)
	if profile.Tiers == nil {
		profile.Tiers = map[string]ModelTier{}
	}
	for _, name := range slices.Sorted(maps.Keys(undo.Before)) {
		profile.Tiers[name] = undo.Before[name]
		out.RestoredPresets = append(out.RestoredPresets, name)
	}
	profile.UpdatedAt = time.Now().UTC()
	profiles.Profiles = slices.Clone(profiles.Profiles)
	profiles.Profiles[i] = profile
	profiles.Revision++
	p.profiles = &overrideProfilesWrite{revision: revision, value: profiles}
	return nil
}

// uniqueBalancedProfileID picks "balanced", "balanced-2", ... unused in existing.
func uniqueBalancedProfileID(existing []ModelProfile) string {
	used := make(map[string]bool, len(existing))
	for _, p := range existing {
		used[p.ID] = true
	}
	if !used["balanced"] {
		return "balanced"
	}
	for n := 2; n < 1000; n++ {
		if id := "balanced-" + strconv.Itoa(n); !used[id] {
			return id
		}
	}
	return "balanced-x"
}

func existingCandidateEffort(t ModelTier, launcher string) string {
	for _, c := range t.List() {
		if c.Launcher == launcher && c.Effort != "" {
			return c.Effort
		}
	}
	return t.Effort
}

func matchesBalancedTier(t ModelTier, want []TierCandidate) bool {
	if !t.Balanced || t.Policy() != assistantwire.CandidatePolicyPace {
		return false
	}
	got := t.List()
	if len(got) != len(want) {
		return false
	}
	for i, w := range want {
		if got[i].Launcher != w.Launcher || got[i].Model != w.Model || got[i].Effort != w.Effort {
			return false
		}
	}
	return true
}

func (s *switchAllPlan) catalogBinding(id string) assistantwire.ModelBinding {
	for _, row := range s.catalog.Purposes {
		if row.ID == id {
			return row.Effective
		}
	}
	return assistantwire.ModelBinding{}
}

// planBalancedTiers writes a cross-family, remaining-quota-paced balanced pool on every Agent preset of the active
// profile, or auto-creates and activates a "balanced" profile (seeded with core, dev and economy) when none is active.
func (s *switchAllPlan) planBalancedTiers() error {
	p, c, ctx := s.plan, s.plan.next.c, s.plan.next.ctx
	const kind = assistantwire.ModelSwitchTargetKindPreset
	var state ModelProfileState
	stateRev, _, err := p.store.SettingWithRevision(ctx, ModelProfileStateKey, &state)
	if err != nil {
		return err
	}
	profilesRev, _, err := p.store.SettingWithRevision(ctx, ModelProfilesKey, new(ModelProfiles))
	if err != nil {
		return err
	}
	profiles, _, err := c.ReadModelProfiles(ctx)
	if err != nil {
		return err
	}
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return err
	}
	agentFor := func(machine, name string) string {
		return c.LauncherAgent(ctx, cmp.Or(machine, c.host.Settings(ctx).machineID), name)
	}
	idx := slices.IndexFunc(profiles.Profiles, func(v ModelProfile) bool { return v.ID == state.Active })
	willCreate := state.Active == "" || idx < 0
	var (
		profile    ModelProfile
		tierNames  []string
		tierBefore map[string]assistantwire.ModelBinding
		createName string
		createDesc string
		createID   string
	)
	if willCreate {
		if len(profiles.Profiles) >= maxModelProfiles {
			return &overrideIncompatible{"", assistantwire.ModelResetReasonConnectionIncompatible, i18n.Err("assistant-model_profiles.err_profiles", i18n.Args{"max": maxModelProfiles})}
		}
		createID = uniqueBalancedProfileID(profiles.Profiles)
		createName = Mc(s.lang, "switch_balanced_profile_name")
		createDesc = Mc(s.lang, "switch_balanced_profile_desc")
		tierNames = []string{"core", "dev", "economy"}
		assistantCur := s.catalogBinding("assistant")
		agentCur := s.catalogBinding("agent.new")
		tierBefore = map[string]assistantwire.ModelBinding{"core": assistantCur, "dev": agentCur, "economy": agentCur}
		profile = ModelProfile{ID: createID, Name: createName, Description: createDesc, Tiers: map[string]ModelTier{}}
	} else {
		profile = profiles.Profiles[idx]
		s.out.ActiveProfileID, s.out.ActiveProfileName = assistantwire.ModelSwitchProfileID(profile.ID), profile.Name
		tierNames = slices.Sorted(maps.Keys(profile.Tiers))
	}
	tiers := maps.Clone(profile.Tiers)
	if tiers == nil {
		tiers = map[string]ModelTier{}
	}
	before := map[string]ModelTier{}
	changedCount := 0
	for _, name := range tierNames {
		t := profile.Tiers[name]
		label := cmp.Or(t.DisplayName, name)
		if len(s.in.BalancedTiers) > 0 && !slices.Contains(s.in.BalancedTiers, name) {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeReadOnly, Mc(s.lang, "switch_skip_not_selected"))
			continue
		}
		var cands []TierCandidate
		var candSummaries []assistantwire.ModelSwitchBinding
		var lastCode assistantwire.ModelSwitchSkipCode
		var lastReason string
		for _, target := range s.targets {
			launcher, ok := strings.CutPrefix(target.provider.ID, "launcher.")
			if !ok || target.provider.Kind != "launcher" {
				lastCode = assistantwire.ModelSwitchSkipCodeLauncherRequired
				lastReason = ""
				continue
			}
			levels, none := c.switchEffortLevels(ctx, target.provider, target.req.Model)
			efforts := []string{target.req.Effort}
			if target.req.Effort == "" {
				efforts = []string{""}
				if !none {
					efforts = append(losslessEfforts(name, existingCandidateEffort(t, launcher), levels), "")
				}
			}
			var chosen TierCandidate
			var reason error
			for _, effort := range efforts {
				cand := TierCandidate{Launcher: launcher, Model: target.req.Model, Effort: effort, Speed: t.Speed, PermissionMode: t.PermissionMode}
				if checkTierCandidate(name, cand, stored, agentFor) != nil {
					cand.PermissionMode = ""
				}
				if reason = checkTierCandidate(name, cand, stored, agentFor); reason != nil {
					continue
				}
				chosen = cand
				break
			}
			if reason != nil {
				lastCode, lastReason = assistantwire.ModelSwitchSkipCodeIncompatible, i18n.Localize(reason, s.lang)
				continue
			}
			probe := t
			probe.Candidates, probe.CandidatePolicy, probe.Balanced = nil, "", false
			probe.SetFirst(chosen)
			probe.Normalize()
			if err := CheckTierModel(name, probe, &t); err != nil {
				lastCode, lastReason = assistantwire.ModelSwitchSkipCodeInvalidModel, i18n.Localize(err, s.lang)
				continue
			}
			cands = append(cands, chosen)
			candSummaries = append(candSummaries, s.summary(assistantwire.ModelBinding{
				Provider: LauncherProvider(chosen.Launcher), Model: chosen.Model, Effort: chosen.Effort,
			}))
		}
		if len(cands) < 2 {
			s.skip(kind, name, label, cmp.Or(lastCode, assistantwire.ModelSwitchSkipCodeLauncherRequired), lastReason)
			continue
		}
		if !willCreate && matchesBalancedTier(t, cands) {
			s.skip(kind, name, label, assistantwire.ModelSwitchSkipCodeAlreadyMatches, "")
			continue
		}
		next := t
		next.Candidates = cands
		next.SetFirst(cands[0])
		next.CandidatePolicy = assistantwire.CandidatePolicyPace
		next.Balanced = true
		if willCreate {
			next.Aliases = seededTierAliases(name)
		}
		next.Normalize()
		if !willCreate {
			before[name] = t
		}
		tiers[name] = next
		changedCount++
		var prevBinding assistantwire.ModelBinding
		if willCreate {
			prevBinding = tierBefore[name]
		} else {
			prevBinding = assistantwire.ModelBinding{Provider: LauncherProvider(t.Launcher), Model: t.Model, Effort: t.Effort}
		}
		s.out.Changes = append(s.out.Changes, assistantwire.ModelSwitchChange{
			Kind: kind, ID: assistantwire.ModelSwitchTargetID(name), Name: label,
			Before:          s.summary(prevBinding),
			After:           candSummaries[0],
			AfterCandidates: candSummaries,
			Balanced:        true,
		})
	}
	if changedCount == 0 {
		return nil
	}
	now := time.Now().UTC()
	if willCreate {
		s.out.WillCreateProfile = true
		s.out.ActiveProfileID, s.out.ActiveProfileName = assistantwire.ModelSwitchProfileID(createID), createName
		if s.in.DryRun {
			return nil
		}
		purps, launchers, _, err := c.CaptureModels(ctx)
		if err != nil {
			return err
		}
		if purps == nil {
			purps = map[string]assistantwire.ModelBinding{}
		}
		for _, id := range ModelCategoryIDs {
			if change, ok := p.changes[id]; ok {
				b := change.row.record.Binding
				b.ConfigDir = ""
				purps[id] = b
			}
		}
		profile.Purposes, profile.Launchers, profile.Tiers, profile.UpdatedAt = purps, launchers, tiers, now
		profiles.Profiles = append(slices.Clone(profiles.Profiles), profile)
		profiles.Revision++
		prevActive := state.Active
		state.Active, state.At, state.By = createID, now, ProfileActor{Kind: "user"}
		p.profiles = &overrideProfilesWrite{revision: profilesRev, value: profiles}
		p.profileState = &overrideProfileStateWrite{revision: stateRev, value: state}
		s.tiers = &overrideUndoTiers{
			Profile: createID, AfterRevision: profilesRev + 1,
			CreatedProfile: true, StateAfterRevision: stateRev + 1, PreviousActive: prevActive,
		}
		s.out.CreatedProfile = true
		return nil
	}
	profile.Tiers, profile.UpdatedAt = tiers, now
	profiles.Profiles = slices.Clone(profiles.Profiles)
	profiles.Profiles[idx] = profile
	profiles.Revision++
	p.profiles = &overrideProfilesWrite{revision: profilesRev, value: profiles}
	s.tiers = &overrideUndoTiers{Profile: profile.ID, AfterRevision: profilesRev + 1, Before: before}
	return nil
}
