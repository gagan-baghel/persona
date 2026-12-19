package settings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

// ModuleSwitch is the saved choice of which modules to run.
type ModuleSwitch db.ModuleSwitch

const cacheMonitorAlias = "cache-monitor"

func BuiltinModuleAliases() []string {
	var ids []string
	for _, alias := range modapi.ExtensionAliases() {
		ids = append(ids, string(alias.ID))
	}
	return ids
}

func BuiltinBootstraps(weekly extension.BuiltinBootstrap) map[string]extension.BuiltinBootstrap {
	return map[string]extension.BuiltinBootstrap{
		"weekly-review":     weekly,
		cacheMonitorAlias:   db.BootstrapOptInBuiltin,
		"second-opinion":    db.BootstrapDefaultOnBuiltin,
		"web-publishing":    db.BootstrapDefaultOnBuiltin,
		"briefing":          db.BootstrapDefaultOnBuiltin,
		"knowledge-history": db.BootstrapDefaultOnBuiltin,
	}
}

// ModuleOptIns combines the opt-ins known by every build with those declared by its modules.
func ModuleOptIns(extra []string) []string {
	out := append([]string{cacheMonitorAlias}, modapi.OptInModules()...)
	for _, id := range extra {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Off evaluates the saved choices against the manifests in this build.
func (sw ModuleSwitch) Off(mods []modapi.Module) []string {
	var extra []string
	for _, m := range mods {
		if info := m.Info(); info.DefaultOff() {
			extra = append(extra, info.ID)
		}
	}
	return sw.OffFor(ModuleOptIns(extra))
}

// OffFor expands choices that imply other modules are off and includes opt-ins the owner did not enable.
func (sw ModuleSwitch) OffFor(optIn []string) []string {
	off := slices.Clone(sw.Disabled)
	for _, id := range optIn {
		if !slices.Contains(sw.Enabled, id) && !slices.Contains(off, id) {
			off = append(off, id)
		}
	}
	// Remove migration fences first. A disabled parent (knowledge-ui)
	// still switches off its child even when that child is now an alias.
	return modapi.WithImpliedOff(slices.DeleteFunc(off, func(id string) bool { return slices.Contains(BuiltinModuleAliases(), id) }))
}

func (sw ModuleSwitch) canonical() ModuleSwitch {
	return ModuleSwitch(CanonicalModuleSwitch(db.ModuleSwitch(sw)))
}

func (sw ModuleSwitch) equal(other ModuleSwitch) bool {
	return slices.Equal(sw.Disabled, other.Disabled) && slices.Equal(sw.Enabled, other.Enabled)
}

// ReadModuleSwitch reads saved choices for display and approvals. A missing row or JSON null means the defaults.
func ReadModuleSwitch(ctx context.Context, st platform.Store) (ModuleSwitch, error) {
	var sw ModuleSwitch
	if st != nil {
		if _, err := st.Setting(ctx, db.ModulesSettingKey, &sw); err != nil {
			return ModuleSwitch{}, err
		}
	}
	return sw.canonical(), nil
}

type moduleCatalog interface {
	Loaded(string) bool
	Skipped(string) string
	OptIn() []string
}

// ValidateModuleSwitchID accepts modules in this build and IDs known to other providers or clients.
func ValidateModuleSwitchID(catalog moduleCatalog, id string, optIn []string) error {
	if catalog.Loaded(id) || catalog.Skipped(id) != "" || slices.Contains(modapi.ClientModules(), id) || slices.Contains(optIn, id) || slices.Contains(BuiltinModuleAliases(), id) {
		return nil
	}
	var extensions []string
	for _, m := range modapi.ExtensionModules() {
		if string(m.ID) == id {
			return nil
		}
		extensions = append(extensions, string(m.ID))
	}
	return errors.New("unknown module " + strconv.Quote(id) + "; client-only modules: " + strings.Join(modapi.ClientModules(), ", ") +
		"; modules from extensions: " + strings.Join(extensions, ", "))
}

// ModuleReplacement carries the exact before and after values shown on the approval card.
type ModuleReplacement struct {
	stored        ModuleSwitch
	before        ModuleSwitch
	after         ModuleSwitch
	names         map[string]string
	aliases       []string
	installations extension.BuiltinSwitches
}

// PrepareModuleReplacement validates the requested full value and captures the state to approve.
func PrepareModuleReplacement(ctx context.Context, st platform.Store, catalog moduleCatalog, raw json.RawMessage) (ModuleReplacement, error) {
	var next ModuleSwitch
	if err := json.Unmarshal(raw, &next); err != nil {
		return ModuleReplacement{}, errors.New("modules must be null or an object with disabled and enabled string lists: " + err.Error())
	}
	optIn := ModuleOptIns(catalog.OptIn())
	seen := map[string]bool{}
	for _, id := range next.Disabled {
		if err := ValidateModuleSwitchID(catalog, id, optIn); err != nil {
			return ModuleReplacement{}, err
		}
		if seen[id] {
			return ModuleReplacement{}, errors.New("duplicate module " + strconv.Quote(id))
		}
		seen[id] = true
	}
	for _, id := range next.Enabled {
		if !slices.Contains(optIn, id) {
			return ModuleReplacement{}, errors.New("module " + strconv.Quote(id) + " is not opt-in; opt-in modules: " + strings.Join(optIn, ", "))
		}
		if seen[id] {
			return ModuleReplacement{}, errors.New("module " + strconv.Quote(id) + " is both disabled and enabled, or enabled twice")
		}
		seen[id] = true
	}
	before, err := ReadModuleSwitch(ctx, st)
	if err != nil {
		return ModuleReplacement{}, err
	}
	return ModuleReplacement{stored: before, before: before, after: next.canonical()}, nil
}

// Unchanged reports whether the requested replacement already matches the saved choices.
func (p ModuleReplacement) Unchanged() bool { return p.before.equal(p.after) }

// CardText describes the resulting changes to readers without a structured approval view.
func (p ModuleReplacement) CardText(l i18n.Lang) string {
	group := p.cardGroup(l)
	lines := []string{group.Title}
	for _, field := range group.Fields {
		lines = append(lines, field.Label+" · "+field.Before+" → "+*field.After)
	}
	return strings.Join(append(lines, group.Note), "\n")
}

func (p ModuleReplacement) CardDiff(l i18n.Lang) *CardDiff {
	return NewCardDiff(l, []CardDiffGroup{p.cardGroup(l)})
}

func (p ModuleReplacement) ApprovalImages() (json.RawMessage, json.RawMessage) {
	before, _ := json.Marshal(p.before)
	after, _ := json.Marshal(p.after)
	return before, after
}

func (p ModuleReplacement) cardGroup(l i18n.Lang) CardDiffGroup {
	ids := append(slices.Clone(p.before.Disabled), p.before.Enabled...)
	ids = append(ids, p.after.Disabled...)
	ids = append(ids, p.after.Enabled...)
	slices.Sort(ids)
	state := func(sw ModuleSwitch, id string) string {
		switch {
		case slices.Contains(sw.Disabled, id):
			return DiffLabel(l, "module_disabled")
		case slices.Contains(sw.Enabled, id):
			return DiffLabel(l, "module_enabled")
		default:
			return DiffLabel(l, "module_default")
		}
	}
	group := CardDiffGroup{Title: i18n.T(l, "assistant-settings_tool.title_modules"), Note: DiffLabel(l, "module_restart")}
	for _, id := range slices.Compact(ids) {
		from, to := state(p.before, id), state(p.after, id)
		if from != to {
			name := p.names[id]
			if name == "" {
				name = id
			}
			group.Fields = append(group.Fields, DiffField(name, from, to))
		}
	}
	return group
}

// SavedSwitch returns the approved choices for comparison with the runtime.
func (p ModuleReplacement) SavedSwitch() ModuleSwitch {
	return ModuleSwitch{Disabled: slices.Clone(p.after.Disabled), Enabled: slices.Clone(p.after.Enabled)}
}

// SavedText reports the saved choices and any pending restart.
func (p ModuleReplacement) SavedText(l i18n.Lang, pendingRestart bool) string {
	after, _ := json.Marshal(p.after)
	args := i18n.Args{"after": string(after)}
	if pendingRestart {
		return i18n.T(l, "assistant-settings_tool.modules_saved_restart", args)
	}
	return i18n.T(l, "assistant-settings_tool.modules_saved", args)
}

// ErrModuleSwitchUnavailable means the manager has no row-locking settings store.
var ErrModuleSwitchUnavailable = db.ErrModuleSwitchUnavailable

type moduleSwitchUpdater interface {
	UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
}

type ModuleAliases interface {
	ProjectModuleAliases(context.Context, *assistantwire.ModuleSwitchView) error
	SwitchModuleAlias(context.Context, assistantwire.ModuleSwitchUpdate, string) error
}

type moduleAliasBatch interface {
	SnapshotModuleAliases(context.Context, *assistantwire.ModuleSwitchView, *extension.BuiltinSwitches) error
	ReplaceModuleAliases(context.Context, extension.BuiltinSwitches, map[string]bool, string, extension.BuiltinSwitchCommit) error
}

type moduleBatchStore interface {
	ModuleSwitchCommit(context.Context, func(json.RawMessage) (json.RawMessage, error)) extension.BuiltinSwitchCommit
}

type moduleRowEdit func(json.RawMessage) (json.RawMessage, error)

// ModuleChanges serializes the commit and subsequent runtime publication for one manager.
type ModuleChanges struct {
	mu      sync.Mutex
	publish func(context.Context, ModuleSwitch) error
	aliases ModuleAliases
}

// NewModuleChanges accepts an idempotent publisher. Cold managers pass nil and read the choices at startup.
func NewModuleChanges(publish func(context.Context, ModuleSwitch) error) *ModuleChanges {
	return &ModuleChanges{publish: publish}
}

func (c *ModuleChanges) BindAliases(aliases ModuleAliases) {
	c.aliases = aliases
}

func (c *ModuleChanges) ProjectAliases(ctx context.Context, view *assistantwire.ModuleSwitchView) error {
	if c.aliases == nil {
		return nil
	}
	return c.aliases.ProjectModuleAliases(ctx, view)
}

func (sw ModuleSwitch) aliasView() assistantwire.ModuleSwitchView {
	return assistantwire.ModuleSwitchView{Disabled: sw.Disabled, Enabled: sw.Enabled, OptIn: ModuleOptIns(nil)}
}

// A full replacement needs a known choice for every alias, both when
// preparing the card and when checking it again before the transaction.
func (c *ModuleChanges) approvalSwitch(ctx context.Context, sw ModuleSwitch, approved *extension.BuiltinSwitches) (ModuleSwitch, []string, error) {
	view := sw.aliasView()
	var err error
	if batch, ok := c.aliases.(moduleAliasBatch); ok && approved != nil {
		err = batch.SnapshotModuleAliases(ctx, &view, approved)
	} else {
		err = c.ProjectAliases(ctx, &view)
	}
	if err != nil {
		return ModuleSwitch{}, nil, err
	}
	if len(view.Unavailable) != 0 {
		return ModuleSwitch{}, nil, extension.ErrIdentity
	}
	return ModuleSwitch{Disabled: view.Disabled, Enabled: view.Enabled}.canonical(), view.HotReload, nil
}

func (c *ModuleChanges) JSON(ctx context.Context, st platform.Store) (string, error) {
	saved, err := ReadModuleSwitch(ctx, st)
	if err != nil {
		return "", err
	}
	view := saved.aliasView()
	if err := c.ProjectAliases(ctx, &view); err != nil {
		return "", err
	}
	raw, err := json.Marshal(struct {
		ModuleSwitch
		Unavailable map[assistantwire.CapabilityModuleID]assistantwire.CapabilityReasonCode `json:"unavailable,omitempty"`
	}{ModuleSwitch{Disabled: view.Disabled, Enabled: view.Enabled}.canonical(), view.Unavailable})
	return string(raw), err
}

func (c *ModuleChanges) Prepare(ctx context.Context, st platform.Store, catalog moduleCatalog, raw json.RawMessage) (ModuleReplacement, error) {
	proposal, err := PrepareModuleReplacement(ctx, st, catalog, raw)
	if err == nil {
		proposal.before, proposal.aliases, err = c.approvalSwitch(ctx, proposal.stored, &proposal.installations)
		// The projection explicitly lists disabled opt-in aliases even when
		// the request simply omitted them. Show the same value on the card.
		for _, id := range proposal.aliases {
			if proposal.after.aliasOff(id) && !slices.Contains(proposal.after.Disabled, id) {
				proposal.after.Disabled = append(proposal.after.Disabled, id)
			}
		}
		slices.Sort(proposal.after.Disabled)
	}
	return proposal, err
}

// Patch applies one validated module choice to the latest row.
func (c *ModuleChanges) Patch(ctx context.Context, st platform.Store, in assistantwire.ModuleSwitchUpdate, optIn bool) (ModuleSwitch, error) {
	return c.PatchAs(ctx, st, in, optIn, "")
}

func (c *ModuleChanges) PatchAs(ctx context.Context, st platform.Store, in assistantwire.ModuleSwitchUpdate, optIn bool, actor string) (ModuleSwitch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slices.Contains(BuiltinModuleAliases(), in.Module) {
		if c.aliases == nil || c.aliases.SwitchModuleAlias(ctx, in, actor) != nil {
			return ModuleSwitch{}, ErrModuleSwitchUnavailable
		}
		return ReadModuleSwitch(ctx, st)
	}
	return c.update(ctx, st, func(sw ModuleSwitch) (ModuleSwitch, error) {
		match := func(id string) bool { return id == in.Module }
		sw.Enabled = slices.DeleteFunc(slices.Clone(sw.Enabled), match)
		sw.Disabled = slices.DeleteFunc(slices.Clone(sw.Disabled), match)
		if in.State == assistantwire.ModuleSwitchStateDisabled {
			sw.Disabled = append(sw.Disabled, in.Module)
		} else if optIn {
			sw.Enabled = append(sw.Enabled, in.Module)
		}
		return sw, nil
	})
}

// Replace commits one approval against the settings row and every projected installation.
func (c *ModuleChanges) Replace(ctx context.Context, st platform.Store, proposal ModuleReplacement) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	current, aliases, err := c.approvalSwitch(ctx, proposal.stored, nil)
	if err != nil {
		return err
	}
	if !current.equal(proposal.before) || !slices.Equal(aliases, proposal.aliases) {
		return approval.ErrStale
	}
	next := proposal.SavedSwitch()
	changes := make(map[string]bool)
	for _, id := range BuiltinModuleAliases() {
		off := next.aliasOff(id)
		if off != current.aliasOff(id) {
			if !slices.Contains(aliases, id) {
				return ErrModuleSwitchUnavailable
			}
			changes[id] = !off
		}
	}
	next.Disabled = slices.DeleteFunc(next.Disabled, func(id string) bool { return slices.Contains(aliases, id) })
	next.Enabled = slices.DeleteFunc(next.Enabled, func(id string) bool { return slices.Contains(aliases, id) })
	// Preserve retirement markers for managers that still run the old producers.
	for _, id := range aliases {
		if slices.Contains(proposal.stored.Disabled, id) {
			next.Disabled = append(next.Disabled, id)
		}
	}
	edit := func(sw ModuleSwitch) (ModuleSwitch, error) {
		if !sw.equal(proposal.stored) {
			return ModuleSwitch{}, approval.ErrStale
		}
		return next, nil
	}
	if len(aliases) == 0 {
		_, err = c.update(ctx, st, edit)
		return err
	}
	// Even an ordinary-only edit must check the aliases shown on the card.
	batch, ok := c.aliases.(moduleAliasBatch)
	store, supported := st.(moduleBatchStore)
	if !ok || !supported {
		return ErrModuleSwitchUnavailable
	}
	_, err = c.save(ctx, edit, func(locked moduleRowEdit) error {
		return batch.ReplaceModuleAliases(ctx, proposal.installations, changes, "persona_settings", store.ModuleSwitchCommit(ctx, locked))
	})
	if errors.Is(err, extension.ErrSettingsMoved) {
		return approval.ErrStale
	}
	return err
}

func (sw ModuleSwitch) aliasOff(id string) bool {
	return slices.Contains(sw.Disabled, id) || slices.Contains(ModuleOptIns(nil), id) && !slices.Contains(sw.Enabled, id)
}

func (c *ModuleChanges) update(ctx context.Context, st platform.Store, edit func(ModuleSwitch) (ModuleSwitch, error)) (ModuleSwitch, error) {
	updater, ok := st.(moduleSwitchUpdater)
	if !ok {
		return ModuleSwitch{}, ErrModuleSwitchUnavailable
	}
	return c.save(ctx, edit, func(locked moduleRowEdit) error {
		_, err := updater.UpdateSetting(ctx, db.ModulesSettingKey, locked)
		return err
	})
}

func (c *ModuleChanges) save(ctx context.Context, edit func(ModuleSwitch) (ModuleSwitch, error), commit func(moduleRowEdit) error) (ModuleSwitch, error) {
	var saved ModuleSwitch
	err := commit(func(raw json.RawMessage) (json.RawMessage, error) {
		var current ModuleSwitch
		if raw != nil {
			if err := json.Unmarshal(raw, &current); err != nil {
				return nil, err
			}
		}
		current = current.canonical()
		next, err := edit(current)
		if err != nil {
			return nil, err
		}
		saved = next.canonical()
		if current.equal(saved) {
			return nil, nil
		}
		return json.Marshal(saved)
	})
	if err != nil {
		return ModuleSwitch{}, err
	}
	// The transaction has released the row lock. Even an unchanged row can need publication after a failed attempt.
	if c.publish != nil {
		return saved, c.publish(ctx, saved)
	}
	return saved, nil
}
