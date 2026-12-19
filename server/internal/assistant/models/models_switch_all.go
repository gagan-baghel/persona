package models

import (
	"cmp"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Switch all models (docs/assistant/model-config.md "Switch all models") changes the defaults only: the conversation
// and Agent defaults (and background processing when include_background asks), optionally the explicit overrides under
// them, the scheduled tasks' own model fields and the active profile's Agent presets. Background processing (kb and its
// explicit overrides) stays unchanged by default because high-frequency background calls can trigger rate limits or risk
// controls on sign-in subscription launchers. It plans with the same evaluator, compatibility check and compare-and-set
// write as the override reset (models_override_plan.go) and returns the same signed undo receipt, so
// POST /api/v1/model-config/overrides/restore undoes it. Conversations that run on a model of their own follow the
// defaults only when follow_defaults asks; that part is not undone.

var errSwitchAllRequest = i18n.Err("assistant-models.err_switch_all_request")

func (c *Component) serveSwitchAll(w http.ResponseWriter, r *http.Request) {
	if !c.overrideWriteAllowed(w, r) {
		return
	}
	var body struct {
		assistantwire.ModelSwitchAllRequest
		DryRun *bool `json:"dry_run"` // distinguish false from an omitted or null write decision
	}
	if err := jsonv2.UnmarshalRead(http.MaxBytesReader(w, r.Body, assistantwire.ModelSwitchAllBodyMax), &body, jsonv2.RejectUnknownMembers(true)); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	in := body.ModelSwitchAllRequest
	in.Provider, in.Model, in.Effort = strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if body.DryRun == nil || in.ExpectedRevision == "" || in.TiersMode != "" && !in.TiersMode.Valid() {
		apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
		return
	}
	if in.TiersOnly && !in.IncludeTiers && len(in.Sources) < 2 {
		apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
		return
	}
	if len(in.BalancedTiers) != 0 {
		if len(in.Sources) < 2 {
			apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
			return
		}
		for i, name := range in.BalancedTiers {
			name = strings.TrimSpace(name)
			if name == "" {
				apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
				return
			}
			in.BalancedTiers[i] = name
		}
		slices.Sort(in.BalancedTiers)
		in.BalancedTiers = slices.Compact(in.BalancedTiers)
	}
	if len(in.Sources) > 0 {
		if len(in.Sources) < 2 || len(in.Sources) > 3 {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models.err_switch_all_balanced_count"))
			return
		}
		seen := make(map[string]bool, len(in.Sources))
		for i := range in.Sources {
			in.Sources[i].Provider = strings.TrimSpace(in.Sources[i].Provider)
			in.Sources[i].Model = strings.TrimSpace(in.Sources[i].Model)
			in.Sources[i].Effort = strings.TrimSpace(in.Sources[i].Effort)
			if in.Sources[i].Provider == "" || in.Sources[i].Effort != "" && !ValidPickEffort(in.Sources[i].Effort) {
				apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
				return
			}
			if seen[in.Sources[i].Provider] {
				apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models.err_switch_all_balanced_duplicate"))
				return
			}
			seen[in.Sources[i].Provider] = true
		}
		if in.Provider != "" && in.Provider != in.Sources[0].Provider {
			apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
			return
		}
		in.Provider, in.Model, in.Effort = in.Sources[0].Provider, in.Sources[0].Model, in.Sources[0].Effort
	} else if in.Provider == "" || in.Effort != "" && !ValidPickEffort(in.Effort) {
		apierr.Write(w, http.StatusBadRequest, errSwitchAllRequest)
		return
	}
	in.DryRun = *body.DryRun
	out, follow, err := c.switchAll(r.Context(), in)
	if err != nil {
		c.writeOverrideError(w, r, err)
		return
	}
	if out.Applied {
		c.overrideChanged(r.Context())
	}
	// Conversation picks have their own book and locks (model_pick.go); they are cleared after the settings write,
	// outside the model lock, and each one that cannot follow is reported instead of failing the switch.
	if !in.DryRun && len(follow) != 0 {
		c.followDefaults(r.Context(), &out, follow)
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) switchAll(ctx context.Context, in assistantwire.ModelSwitchAllRequest) (assistantwire.ModelSwitchAllResult, []assistantwire.ModelConversationPick, error) {
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	out := assistantwire.ModelSwitchAllResult{
		DryRun: in.DryRun, Changes: []assistantwire.ModelSwitchChange{}, Skipped: []assistantwire.ModelSwitchSkipped{},
		Conversations: []assistantwire.ModelConversationPick{},
	}
	plan, err := c.newOverridePlan(ctx)
	if err != nil {
		return out, nil, err
	}
	catalog, err := c.projectInheritance(plan.live, plan.inputs, false)
	if err != nil {
		return out, nil, err
	}
	if catalog.OverridesRevision != in.ExpectedRevision {
		return out, nil, ErrModelConflict
	}
	var targets []switchTarget
	if len(in.Sources) > 0 {
		launchers := 0
		targets = make([]switchTarget, 0, len(in.Sources))
		for _, src := range in.Sources {
			p := overrideProvider(src.Provider, plan.inputs.providers)
			if p.ID == "" || p.Kind == "plugin" {
				return out, nil, &overrideIncompatible{"", assistantwire.ModelResetReasonConnectionUnconfigured, i18n.Err("assistant-models.err_switch_all_provider")}
			}
			if p.Kind == "launcher" {
				launchers++
			}
			targets = append(targets, switchTarget{req: src, provider: p})
		}
		if launchers < 2 {
			return out, nil, &overrideIncompatible{"", assistantwire.ModelResetReasonConnectionIncompatible, i18n.Err("assistant-models.err_switch_all_balanced_launchers")}
		}
	} else {
		provider := overrideProvider(in.Provider, plan.inputs.providers)
		if provider.ID == "" || provider.Kind == "plugin" {
			return out, nil, &overrideIncompatible{"", assistantwire.ModelResetReasonConnectionUnconfigured, i18n.Err("assistant-models.err_switch_all_provider")}
		}
		targets = []switchTarget{{
			req:      assistantwire.ModelSwitchSourceTarget{Provider: in.Provider, Model: in.Model, Effort: in.Effort},
			provider: provider,
		}}
	}
	sw := &switchAllPlan{plan: plan, catalog: catalog, in: in, provider: targets[0].provider, targets: targets, lang: c.RequestCtxLang(ctx), out: &out}
	out.Target = sw.summary(assistantwire.ModelBinding{Provider: targets[0].req.Provider, Model: targets[0].req.Model, Effort: targets[0].req.Effort})
	if sw.balanced() {
		out.Sources = make([]assistantwire.ModelSwitchBinding, len(targets))
		for i, t := range targets {
			out.Sources[i] = sw.summary(assistantwire.ModelBinding{Provider: t.req.Provider, Model: t.req.Model, Effort: t.req.Effort})
		}
	}
	if !in.TiersOnly {
		if err := sw.planPurposes(); err != nil {
			return out, nil, err
		}
	}
	if in.IncludeTiers || sw.balanced() {
		if err := sw.planTiers(); err != nil {
			return out, nil, err
		}
	}
	var pinned map[string]bool
	if !in.TiersOnly {
		pinned, err = sw.planPins(ctx)
		if err != nil {
			return out, nil, err
		}
	}
	out.Revision = catalog.OverridesRevision
	if len(plan.changes) != 0 {
		projected, err := c.projectInheritance(plan.next, plan.inputs, false)
		if err != nil {
			return out, nil, err
		}
		out.Revision = projected.OverridesRevision
	}
	var follow []assistantwire.ModelConversationPick
	if !in.TiersOnly && in.FollowDefaults {
		follow = sw.planFollow(pinned)
	}
	if in.DryRun || len(plan.changes) == 0 && sw.tiers == nil {
		return out, follow, nil
	}
	undo := plan.undoForRows(sw.rowIDs, time.Now())
	undo.Tiers = sw.tiers
	receipt, err := c.sealOverrideUndo(undo)
	if err != nil {
		return out, nil, err
	}
	if len(receipt)+len(`{"undo_receipt":""}`) > assistantwire.ModelOverrideRestoreBodyMax {
		return out, nil, i18n.Err("assistant-models.err_override_undo_unavailable")
	}
	if err := plan.write(); err != nil {
		return out, nil, err
	}
	out.Applied, out.UndoReceipt = true, receipt
	return out, follow, nil
}

type switchTarget struct {
	req      assistantwire.ModelSwitchSourceTarget
	provider ModelProvider
}

type switchAllPlan struct {
	plan     *overridePlan
	catalog  inheritanceCatalog
	in       assistantwire.ModelSwitchAllRequest
	provider ModelProvider
	targets  []switchTarget
	lang     i18n.Lang
	out      *assistantwire.ModelSwitchAllResult
	rowIDs   []assistantwire.ModelPurposeID // the purpose rows the receipt restores, in plan order
	tiers    *overrideUndoTiers
}

func (s *switchAllPlan) balanced() bool { return len(s.targets) >= 2 }

func (s *switchAllPlan) summary(b assistantwire.ModelBinding) assistantwire.ModelSwitchBinding {
	return assistantwire.ModelSwitchBinding{
		Provider: b.Provider, ProviderName: overrideProvider(b.Provider, s.plan.inputs.providers).Name, Model: b.Model, Effort: b.Effort,
	}
}

func (s *switchAllPlan) skip(kind assistantwire.ModelSwitchTargetKind, id, name string, code assistantwire.ModelSwitchSkipCode, reason string) {
	if reason == "" {
		reason = Mc(s.lang, "switch_skip_"+string(code))
	}
	s.out.Skipped = append(s.out.Skipped, assistantwire.ModelSwitchSkipped{Kind: kind, ID: assistantwire.ModelSwitchTargetID(id), Name: name, Code: code, Reason: reason})
}

// planPurposes plans the defaults first (keeping background processing unchanged unless include_background is set),
// then (when asked) the explicit overrides under them parent first, then the scheduled tasks' own model fields. A row
// whose change would leave an inheriting use unable to run is skipped, so the rest of the switch still applies.
func (s *switchAllPlan) planPurposes() error {
	byID := make(map[string]ModelPurpose, len(s.catalog.Purposes))
	for _, row := range s.catalog.Purposes {
		byID[row.ID] = row
	}
	for _, root := range assistantwire.ModelInheritanceRoots {
		row, ok := byID[string(root)]
		if !ok {
			continue
		}
		if root == assistantwire.ModelInheritanceRootKb && !s.in.IncludeBackground {
			s.skip(assistantwire.ModelSwitchTargetKindDefault, row.ID, row.Name, assistantwire.ModelSwitchSkipCodeBackgroundKept, "")
			continue
		}
		if err := s.switchRow(row, assistantwire.ModelSwitchTargetKindDefault); err != nil {
			return err
		}
	}
	var overrides, routines []ModelPurpose
	for _, row := range s.catalog.Purposes {
		if row.Inheritance == nil || row.Inheritance.Kind != assistantwire.ModelInheritanceKindChild || len(row.Inheritance.OverriddenFields) == 0 {
			continue
		}
		if IsTaskPurpose(row.ID) {
			routines = append(routines, row)
		} else if slices.ContainsFunc(row.Inheritance.OverriddenFields, func(f assistantwire.ModelOverrideField) bool {
			return f == assistantwire.ModelOverrideFieldProvider || f == assistantwire.ModelOverrideFieldModel
		}) {
			overrides = append(overrides, row)
		}
	}
	slices.SortStableFunc(overrides, func(a, b ModelPurpose) int { return cmp.Compare(inheritanceDepth(a), inheritanceDepth(b)) })
	if s.in.IncludeOverrides {
		for _, row := range overrides {
			if row.Inheritance != nil && row.Inheritance.RootID == assistantwire.ModelInheritanceRootKb && !s.in.IncludeBackground {
				s.skip(assistantwire.ModelSwitchTargetKindOverride, row.ID, row.Name, assistantwire.ModelSwitchSkipCodeBackgroundKept, "")
				continue
			}
			if err := s.switchRow(row, assistantwire.ModelSwitchTargetKindOverride); err != nil {
				return err
			}
		}
	}
	if s.in.ClearRoutineOverrides {
		for _, row := range routines {
			if err := s.resetRoutine(row); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *switchAllPlan) targetEffortFor(row ModelPurpose, target switchTarget) string {
	if target.req.Effort != "" {
		return target.req.Effort
	}
	if row.Kind != "launcher" && !(row.Kind == "api" && providerOffersAPIEffort(target.provider)) {
		return ""
	}
	levels, none := s.plan.next.c.switchEffortLevels(s.plan.next.ctx, target.provider, target.req.Model)
	if none {
		return ""
	}
	return losslessEffort(row.ID, row.Effective.Effort, levels)
}

func (s *switchAllPlan) switchRow(row ModelPurpose, kind assistantwire.ModelSwitchTargetKind) error {
	p, c := s.plan, s.plan.next.c
	id := row.ID
	// The catalog row has no editing details; the purpose detail has its fields and the providers it takes.
	full, err := c.ModelPurpose(p.live.ctx, id, p.inputs.providers)
	if err != nil {
		return err
	}
	full.Inheritance = row.Inheritance
	row = full
	if len(row.Fields) == 0 {
		s.skip(kind, id, row.Name, assistantwire.ModelSwitchSkipCodeReadOnly, "")
		return nil
	}
	var firstCode assistantwire.ModelSwitchSkipCode
	var firstReason string
	for _, cand := range s.targets {
		code, reason, matchedOrPlanned, err := s.trySwitchRow(row, kind, cand)
		if err != nil {
			return err
		}
		if matchedOrPlanned {
			if code != "" {
				s.skip(kind, id, row.Name, code, reason)
			}
			return nil
		}
		if firstCode == "" {
			firstCode, firstReason = code, reason
		}
	}
	s.skip(kind, id, row.Name, firstCode, firstReason)
	return nil
}

// Memory extensions use a memory segment in their public purpose ID. Check the
// runtime too, since a launcher can supply its default model implicitly.
func memoryPurpose(id string) bool {
	if !isExtensionPurpose(id) {
		return false
	}
	return slices.Contains(strings.FieldsFunc(strings.ToLower(id), func(r rune) bool {
		return r == '.' || r == '-' || r == '_'
	}), "memory")
}

func codexTarget(provider ModelProvider, model string) bool {
	name := strings.TrimPrefix(provider.ID, "launcher.")
	model = cmp.Or(model, provider.Model)
	model = strings.ToLower(cmp.Or(provider.ModelAliases[model], model))
	return isCodexReplacement(name, provider.Agent) || strings.HasPrefix(model, "gpt") || strings.Contains(model, "codex") || strings.Contains(model, "/gpt")
}

// trySwitchRow tries cand for row. matchedOrPlanned is true when row already matches cand (code is already_matches) or
// cand was planned as a change (code is ""); false when cand cannot run row so a balanced switch can try the next one.
func (s *switchAllPlan) trySwitchRow(row ModelPurpose, kind assistantwire.ModelSwitchTargetKind, cand switchTarget) (assistantwire.ModelSwitchSkipCode, string, bool, error) {
	p, c, ctx := s.plan, s.plan.next.c, s.plan.next.ctx
	id := row.ID
	if s.balanced() && (id == PurposeMain || memoryPurpose(id) && codexTarget(cand.provider, cand.req.Model)) {
		return assistantwire.ModelSwitchSkipCodeIncompatible, "", true, nil
	}
	if !slices.Contains(row.ProviderIDs, cand.provider.ID) {
		code := assistantwire.ModelSwitchSkipCodeIncompatible
		if row.Kind == "launcher" && cand.provider.Kind != "launcher" {
			code = assistantwire.ModelSwitchSkipCodeLauncherRequired
		}
		return code, "", false, nil
	}
	target := assistantwire.ModelBinding{Provider: cand.provider.ID, Model: cand.req.Model, Effort: s.targetEffortFor(row, cand)}
	if row.Kind == "launcher" {
		if err := CheckModelID(target.Model); err != nil {
			return assistantwire.ModelSwitchSkipCodeInvalidModel, i18n.Localize(err, s.lang), false, nil
		}
	}
	if switchMatches(row.Effective, target, cand.provider.Model) {
		return assistantwire.ModelSwitchSkipCodeAlreadyMatches, "", true, nil
	}
	saved, err := p.readRow(id)
	if err != nil {
		return "", "", false, err
	}
	saved.raw = withBindingObject(saved.raw)
	next, before, err := saved.replace(id, switchFields(target))
	if err != nil {
		return "", "", false, err
	}
	// The same checks a single edit makes (models_routes.go): the final screening binding and the connection.
	effective, err := c.ResolveModelEdit(ctx, row, next.record.Binding)
	if refusal := (*triageWriteError)(nil); errors.As(err, &refusal) {
		return assistantwire.ModelSwitchSkipCodeTriageInUse, i18n.Localize(refusal.cause, s.lang), false, nil
	} else if err != nil {
		return "", "", false, err
	}
	if err := c.ValidateModel(ctx, row, effective, p.inputs.providers); err != nil {
		return assistantwire.ModelSwitchSkipCodeIncompatible, i18n.Localize(err, s.lang), false, nil
	}
	proposed, err := p.next.evaluate(row, &next.record, nil)
	if err != nil {
		return "", "", false, err
	}
	checked := row
	checked.Override, checked.Effective = next.record.Binding, proposed.effective
	if ok, code := c.overrideCompatibility(ctx, &checked, proposed.from, cand.provider); !ok.Or(false) {
		return assistantwire.ModelSwitchSkipCodeIncompatible, Mc(s.lang, "reset_"+string(code)), false, nil
	}
	p.changes[id] = overrideChange{row: next, before: before}
	if code, reason, skipped, err := s.checkInheritors(row); err != nil || skipped {
		return code, reason, false, err
	}
	s.rowIDs = append(s.rowIDs, assistantwire.ModelPurposeID(id))
	s.out.Changes = append(s.out.Changes, assistantwire.ModelSwitchChange{
		Kind: kind, ID: assistantwire.ModelSwitchTargetID(id), Name: row.Name, Before: s.summary(row.Effective), After: s.summary(proposed.effective),
	})
	return "", "", true, nil
}

// checkInheritors takes row's planned change back when a use that inherits it could no longer run, or when the
// screening model it leads to would break the plugins that need it, and returns the skip code and reason.
func (s *switchAllPlan) checkInheritors(row ModelPurpose) (assistantwire.ModelSwitchSkipCode, string, bool, error) {
	p := s.plan
	// An unchanged child record can still receive a new model through its parent.
	if s.balanced() {
		for _, child := range s.catalog.Purposes {
			if child.ID != PurposeMain && !memoryPurpose(child.ID) {
				continue
			}
			next, err := p.next.evaluate(child, nil, nil)
			if err != nil {
				return "", "", false, err
			}
			b := next.effective
			if b != child.Effective && (child.ID == PurposeMain || codexTarget(overrideProvider(b.Provider, p.inputs.providers), b.Model)) {
				delete(p.changes, row.ID)
				return assistantwire.ModelSwitchSkipCodeIncompatible, Mc(s.lang, "switch_skip_inheritor", i18n.Args{"use": child.Name}), true, nil
			}
		}
	}
	err := p.checkRetained(s.catalog)
	if err == nil {
		err = p.next.checkFinalTriage(p.live, false)
	}
	var incompatible *overrideIncompatible
	var refusal *triageWriteError
	switch {
	case err == nil:
		return "", "", false, nil
	case errors.As(err, &incompatible):
		delete(p.changes, row.ID)
		name := string(incompatible.id)
		if inheritor, ok := p.purpose(name); ok {
			name = inheritor.Name
		}
		return assistantwire.ModelSwitchSkipCodeIncompatible, Mc(s.lang, "switch_skip_inheritor", i18n.Args{"use": name}), true, nil
	case errors.As(err, &refusal):
		delete(p.changes, row.ID)
		return assistantwire.ModelSwitchSkipCodeTriageInUse, i18n.Localize(refusal.cause, s.lang), true, nil
	}
	return "", "", false, err
}

// resetRoutine clears a scheduled task's own model fields so it follows the defaults, like the override reset does.
func (s *switchAllPlan) resetRoutine(row ModelPurpose) error {
	p, c, ctx := s.plan, s.plan.next.c, s.plan.next.ctx
	saved, err := p.readRow(row.ID)
	if err != nil {
		return err
	}
	next, before, err := saved.replace(row.ID, overrideFields{})
	if err != nil {
		return err
	}
	proposed, err := p.next.evaluate(row, &next.record, nil)
	if err != nil {
		return err
	}
	checked := row
	checked.Override, checked.Effective = next.record.Binding, proposed.effective
	reset := c.describeOverrideReset(ctx, checked, proposed.from, saved.record.Role, p.inputs.providers)
	if !reset.Compatible.Or(false) {
		s.skip(assistantwire.ModelSwitchTargetKindRoutine, row.ID, row.Name, assistantwire.ModelSwitchSkipCodeIncompatible, reset.Reason)
		return nil
	}
	p.changes[row.ID] = overrideChange{row: next, before: before}
	s.rowIDs = append(s.rowIDs, assistantwire.ModelPurposeID(row.ID))
	s.out.Changes = append(s.out.Changes, assistantwire.ModelSwitchChange{
		Kind: assistantwire.ModelSwitchTargetKindRoutine, ID: assistantwire.ModelSwitchTargetID(row.ID), Name: row.Name, Before: s.summary(row.Effective), After: s.summary(proposed.effective),
	})
	return nil
}

// switchFields is the reset contract's fields for target: provider, model and effort as given ("" removes the field,
// so the provider's own default applies), and no orchestrator settings, which belong to the provider switched away
// from.
func switchFields(target assistantwire.ModelBinding) overrideFields {
	fields := overrideFields{Binding: map[assistantwire.ModelOverrideField]json.RawMessage{}}
	set := func(field assistantwire.ModelOverrideField, v string) {
		if v != "" {
			raw, _ := json.Marshal(v)
			fields.Binding[field] = raw
		}
	}
	set(assistantwire.ModelOverrideFieldProvider, target.Provider)
	set(assistantwire.ModelOverrideFieldModel, target.Model)
	set(assistantwire.ModelOverrideFieldEffort, target.Effort)
	return fields
}

// withBindingObject gives a missing or binding-less record an empty binding object, so the reset contract's replace
// can write into it. A record that is absent becomes a new row (its database revision 0 means "must not exist").
func withBindingObject(raw json.RawMessage) json.RawMessage {
	var doc map[string]json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &doc) != nil {
		return raw
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	if b, ok := doc["binding"]; ok && len(b) != 0 && string(b) != "null" {
		return raw
	}
	doc["binding"] = json.RawMessage("{}")
	out, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return out
}

// switchMatches says whether a row already runs target. A target with no model means the source's own default
// (sourceDefault), not any model: a row pinned to another model of the source still changes. When the source's default
// cannot be told, only a row that also names no model matches.
func switchMatches(effective, target assistantwire.ModelBinding, sourceDefault string) bool {
	if effective.Provider != target.Provider || effective.Effort != target.Effort {
		return false
	}
	if effective.Model == target.Model {
		return true
	}
	want := cmp.Or(target.Model, sourceDefault)
	return want != "" && effective.Model == want
}
