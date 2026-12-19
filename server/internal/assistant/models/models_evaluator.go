package models

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// modelEvaluator walks the same purpose graph for live records and prospective writes. An overlay entry replaces
// the record's model choices even when the binding is empty. An absent entry leaves the record in effect.
type modelEvaluator struct {
	c       *Component
	ctx     context.Context
	overlay map[string]assistantwire.ModelBinding
	// An override command reads its records together with their database revisions.
	readRecord func(string) (ModelRecord, error)

	// Launcher edits also migrate records for purposes absent from today's catalog. The enumerated records are
	// complete, and fallback inputs must be readable before the edit can commit.
	persisted *persistedModelInputs
	// Provider identity can be read without opening credentials or deriving a model on that provider.
	providerOnly bool
}

type persistedModelInputs struct {
	records    map[string]ModelRecord
	hidden     []string
	hiddenRead bool
}

type modelEvaluation struct {
	record         ModelRecord
	base           assistantwire.ModelBinding
	from           string
	effective      assistantwire.ModelBinding
	permissionBase assistantwire.ModelBinding
}

func (c *Component) modelEvaluator(ctx context.Context) modelEvaluator {
	return modelEvaluator{c: c, ctx: ctx}
}

func (e modelEvaluator) prospective(bindings map[string]assistantwire.ModelBinding, stored []StoredLauncher) modelEvaluator {
	e.ctx = WithManagedSnapshot(e.ctx, stored)
	e.overlay = bindings
	return e
}

func (e modelEvaluator) definition(id string) (ModelPurpose, error) {
	if e.persisted != nil {
		if p, ok := persistedModelPurpose(id); ok {
			return p, nil
		}
		return ModelPurpose{}, fmt.Errorf("model purpose %s has no persisted inheritance rule", id)
	}
	if e.providerOnly {
		// Built-in provider identity does not need the live machine and presentation fields.
		if p, ok := builtinModelPurpose(id); ok {
			return p, nil
		}
	}
	return e.c.ModelPurposeDef(e.ctx, id)
}

func (e modelEvaluator) record(id string) (r ModelRecord, err error) {
	if e.persisted != nil {
		r = e.persisted.records[id]
	} else if e.readRecord != nil {
		r, err = e.readRecord(id)
	} else {
		r, err = e.c.ModelRecord(e.ctx, id)
	}
	if b, ok := e.overlay[id]; ok {
		// Profiles change model choices and keep the conversation's launch configuration directory.
		b.ConfigDir = r.Binding.ConfigDir
		r.Binding = b
	}
	return r, err
}

func (e modelEvaluator) resolve(id string, path []string) (assistantwire.ModelBinding, error) {
	p, err := e.definition(id)
	if err != nil {
		return assistantwire.ModelBinding{}, err
	}
	result, err := e.evaluate(p, nil, path)
	return result.effective, err
}

func (e modelEvaluator) evaluate(p ModelPurpose, record *ModelRecord, path []string) (modelEvaluation, error) {
	if slices.Contains(path, p.ID) {
		return modelEvaluation{}, fmt.Errorf("model purpose %s has an inheritance cycle", p.ID)
	}
	path = append(path, p.ID)
	if owner := ModelRecordID(p); owner != p.ID {
		ownerPurpose, err := e.definition(owner)
		if err != nil {
			return modelEvaluation{}, err
		}
		return e.evaluate(ownerPurpose, nil, path)
	}
	if e.providerOnly {
		// A pinned provider establishes identity without reading a fallback it cannot use.
		r, err := e.record(p.ID)
		if err != nil || r.Binding.Provider != "" {
			return modelEvaluation{record: r, effective: r.Binding}, err
		}
		record = &r
	}
	base, from, err := e.baseline(p, path)
	result := modelEvaluation{base: base, from: from, effective: base, permissionBase: base}
	if err != nil {
		return result, err
	}
	if record == nil {
		result.record, err = e.record(p.ID)
		if err != nil {
			return result, i18n.Err("assistant-models.err_read_config", i18n.Args{"error": err.Error()})
		}
	} else {
		result.record = *record
	}
	result.effective = EffectiveModel(p, base, result.record.Binding)
	if e.providerOnly {
		return result, nil
	}
	if parent := PermissionParent(p); parent != "" && parent != p.modelParent {
		perm, _, err := e.parentBinding(p, parent, path)
		if err != nil && !ExternalProvider(perm.Provider) {
			return result, err
		}
		result.permissionBase = perm
		result.effective.PermissionMode = MergeModel(perm, result.record.Binding).PermissionMode
	}
	return result, checkExternalPurpose(result.effective)
}

// baseline follows the model edge before applying a purpose's policy. It leaves the purpose's own record unread.
func (e modelEvaluator) baseline(p ModelPurpose, path []string) (assistantwire.ModelBinding, string, error) {
	if p.modelParent == "" {
		return e.rootBaseline(p)
	}
	b, from, err := e.parentBinding(p, p.modelParent, path)
	if err == nil && !e.providerOnly {
		b = e.applyParentModelPolicy(p.ID, b)
	}
	return b, from, err
}

func (e modelEvaluator) parentBinding(p ModelPurpose, parent string, path []string) (assistantwire.ModelBinding, string, error) {
	if IsTaskPurpose(p.ID) && parent == "assistant" {
		b, err := e.taskBaseline(p.MachineID, path)
		return b, parent, err
	}
	b, err := e.resolve(parent, path)
	if err == nil && p.LaunchForm() == "headless" && e.c.desktopAppProvider(e.ctx, b.Provider) {
		// A desktop app's launcher cannot run a headless conversation.
		return assistantwire.ModelBinding{Provider: LauncherProvider("claude"), ConfigDir: b.ConfigDir}, modelDesktopFallback, nil
	}
	return b, parent, err
}

func (e modelEvaluator) taskBaseline(machine string, path []string) (assistantwire.ModelBinding, error) {
	b, err := e.resolve("assistant", path)
	if err != nil || e.persisted != nil {
		return b, err // persisted tasks can outlive their execution machines
	}
	return e.c.host.TaskModelOn(e.ctx, machine, b)
}

func (e modelEvaluator) rootBaseline(p ModelPurpose) (assistantwire.ModelBinding, string, error) {
	s, ctx := e.c, e.ctx
	l := s.RequestCtxLang(ctx)
	if p.ID == PurposeReviewPlan {
		return assistantwire.ModelBinding{}, "", nil
	}
	if p.Kind == "api" {
		provider := "legacy.ai"
		switch p.ID {
		case "inbox.triage":
			provider = "legacy.triage"
		case "kb":
			provider = "legacy.kb"
		}
		config := s.legacyModelConfig(ctx, provider)
		if config.BaseURL == "" {
			name, err := e.fallbackAPIProvider()
			if err != nil {
				return assistantwire.ModelBinding{}, "", err
			}
			if name != "" {
				return assistantwire.ModelBinding{Provider: LauncherProvider(name), Effort: config.ReasoningEffort}, Mc(l, modelAutoSource), nil
			}
		}
		return assistantwire.ModelBinding{Provider: provider, Model: config.Model, Effort: config.ReasoningEffort}, Mc(l, "source_hub_config"), nil
	}
	if p.ID == "assistant" {
		if e.persisted != nil {
			launcher, ok := s.host.SavedEffectiveLauncher(ctx)
			if !ok {
				return assistantwire.ModelBinding{}, "", errors.New("the assistant's settings could not be read")
			}
			return assistantwire.ModelBinding{Provider: LauncherProvider(launcher)}, Mc(l, "source_assistant_default"), nil
		}
		if e.providerOnly {
			// Preview and a no-op rollback must leave the live settings cache untouched.
			return assistantwire.ModelBinding{Provider: LauncherProvider(s.host.AssistantDefaultLauncher(ctx))}, Mc(l, "source_assistant_default"), nil
		}
		return assistantwire.ModelBinding{Provider: "launcher." + s.host.Settings(ctx).launcher}, Mc(l, "source_assistant_default"), nil
	}
	if p.ID == PurposeReviewCode {
		if r := s.host.Hello(ctx).Agents.Review; r.On() {
			return assistantwire.ModelBinding{
				Provider: LauncherProvider(strings.TrimSpace(r.Launcher)),
				Model:    strings.TrimSpace(r.Model),
				Effort:   strings.TrimSpace(r.Effort),
			}, Mc(l, "source_hub_config"), nil
		}
		return assistantwire.ModelBinding{}, "", nil
	}
	if p.Kind == "launcher" {
		return assistantwire.ModelBinding{Provider: "launcher.claude"}, Mc(l, "source_default"), nil
	}
	return assistantwire.ModelBinding{Provider: p.ID}, Mc(l, "source_extension_default"), nil
}

func (e modelEvaluator) fallbackAPIProvider() (string, error) {
	if e.persisted == nil {
		return e.c.FallbackAPIProvider(e.ctx), nil
	}
	if !e.persisted.hiddenRead {
		hidden, err := e.c.readHiddenLaunchers(e.ctx)
		if err != nil {
			return "", err
		}
		e.persisted.hidden, e.persisted.hiddenRead = hidden, true
	}
	return FallbackAPIProviderFrom(e.c.StoredLaunchers(e.ctx), e.persisted.hidden), nil
}

const translationHaikuModel = "claude-haiku-5-5"
const delegateModel = "claude-opus-5-5"

func (e modelEvaluator) applyParentModelPolicy(id string, b assistantwire.ModelBinding) assistantwire.ModelBinding {
	if id == kb.PurposeMeetingRoom {
		// Live in-meeting room Q&A is latency-sensitive: default inherited effort to "low" instead of
		// copying high/max reasoning effort from the main chat, unless the inherited model takes no
		// effort or excludes "low". Applied here so Model settings and ApplyModel agree.
		launcher := strings.TrimPrefix(b.Provider, "launcher.")
		model := strings.TrimSpace(b.Model)
		rejects := proto.IsOrchestratorModelID(model) || e.c.modelRejectsLowEffort(e.ctx, "", launcher, model)
		if !rejects && model != "" {
			if cat, ok := CatalogModel(model); ok && (cat.NoEffort || len(cat.Efforts) == 0 || !containsEffortFold(cat.Efforts, "low")) {
				rejects = true
			}
		}
		if rejects {
			b.Effort = ""
		} else {
			b.Effort = "low"
		}
		return b
	}
	if id != "agent.delegate" && id != PurposeTranslate {
		return b
	}
	config, err := e.c.ApiConfig(e.ctx, b)
	if err != nil || !MessagesAPI(config.API) || !strings.HasPrefix(config.Model, "claude-") {
		return b
	}
	if id == "agent.delegate" {
		// Assess an Agent's question with a stronger model than sorting uses.
		b.Model, b.Effort = delegateModel, ""
		return b
	}
	b.Model, b.Effort = translationHaikuModel, "off"
	if name, ok := strings.CutPrefix(b.Provider, "launcher."); ok {
		launcher, _ := e.c.ManagedNamed(e.ctx, name)
		b.Model = cmp.Or(launcher.HaikuModel, b.Model)
	}
	return b
}

func (e modelEvaluator) inheritedProvider(id string) (string, error) {
	e.providerOnly = true
	p, err := e.definition(id)
	if err != nil {
		return "", err
	}
	base, _, err := e.baseline(p, []string{id})
	return base.Provider, err
}
