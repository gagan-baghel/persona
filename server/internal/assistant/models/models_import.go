package models

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Importing shell aliases as managed providers (#2455, #5024, docs/assistant/model-config.md "Importing providers from
// shell aliases"): the node's launchers.zshrc reads a machine's `alias x="K=V … claude [args]"` lines from ~/.zshrc,
// ~/.bashrc and ~/.bash_aliases with their env (keys included, only over this RPC); the hub groups them by base URL +
// key into providers, or makes one provider of each alias (split). The preview never carries a key, headers or an env
// value; importing reads them again and keeps them in the hub, sealed.

// ZshrcAlias is one alias launchers.zshrc returns; File is the shell file's label ("" from an older node: ~/.zshrc).
type ZshrcAlias struct {
	Alias   string            `json:"alias"`
	Env     map[string]string `json:"env"`
	Args    []string          `json:"args,omitempty"`
	Command string            `json:"command"`
	File    string            `json:"file,omitempty"`
}

// ImportedProvider is one provider of the import preview: the launcher it would save, without the key, headers and env.
type ImportedProvider struct {
	proto.ManagedLauncher
	HasKey bool `json:"has_key"`
	// HasEnv: it brings variables of the alias as its sealed env (EnvNames); SkippedEnv are the ones left out.
	HasEnv     bool         `json:"has_env"`
	EnvNames   []string     `json:"env_names,omitempty"`
	SkippedEnv []SkippedEnv `json:"skipped_env,omitempty"`
	Aliases    []string     `json:"aliases"`
	// Existing: the stored provider it lands in: the same base URL and key; for a variant, also made from its alias.
	Existing string `json:"existing,omitempty"`
	// CreateAs: the name a provider it creates is saved under when that is not Name (the name is taken: the alias
	// itself is listed, importNames). Name stays what POST takes.
	CreateAs string         `json:"create_as,omitempty"`
	Sources  []ImportSource `json:"sources"` // one per alias, in Aliases' order
	// Differs: what the aliases of a group set differently, the model aside (importSettings' names); Variants: each
	// alias as its own provider, for a group of two or more.
	Differs  []string           `json:"differs,omitempty"`
	Variants []ImportedProvider `json:"variants,omitempty"`
}

// ImportGroup is a provider made of aliases, with its secrets (the manager's only), and each alias as a provider of
// its own (variants, for a group of two or more).
type ImportGroup struct {
	ImportedProvider
	KeySecret, HeadersSecret, EnvSecret string        `json:"-"`
	VariantGroups                       []ImportGroup `json:"-"`
}

// preview is g as the preview sends it.
func (g ImportGroup) preview() ImportedProvider {
	p := g.ImportedProvider
	p.Variants = nil
	for _, v := range g.VariantGroups {
		p.Variants = append(p.Variants, v.ImportedProvider)
	}
	return p
}

// knownProvider is a stored provider as the merge sees it: name, base URL, opened key and where it came from.
type knownProvider struct {
	Name, BaseURL, Key, source string `json:"-"`
}

const contextWindow1M = 1000000

// Strip1M drops a model's "[1m]" suffix: the 1M context it asks for becomes the model's context window.
func Strip1M(model string) (string, int) {
	if id, ok := strings.CutSuffix(strings.TrimSpace(model), "[1m]"); ok {
		return id, contextWindow1M
	}
	return strings.TrimSpace(model), 0
}

var importNameBad = lazyre.New(`[^A-Za-z0-9_-]+`)

// importName is an alias name made a valid launcher name.
func importName(alias string) string {
	n := importNameBad.ReplaceAllString(alias, "-")
	// Not a valid name, or one taken (an alias named claude would stand in for Claude Code itself).
	if !managedLauncherName.MatchString(n) || slices.Contains(ReservedLauncherNames, n) {
		n = "zshrc_" + strings.TrimLeft(n, "-")
	}
	return n
}

func envInt(env map[string]string, k string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(env[k]))
	return max(n, 0)
}

// MergeZshrcAliases turns machine's claude aliases into providers, one per base URL + key, in the order first seen:
// the first alias names it and gives its settings, every alias's ANTHROPIC_MODEL joins its models. A group of two or
// more also has each alias as a provider of its own (variants) and says what they set differently (Differs). Aliases
// without a base URL (plain Claude Code) and ones not running claude are skipped. known marks the ones already stored.
func MergeZshrcAliases(machine string, aliases []ZshrcAlias, known []knownProvider) []ImportGroup {
	var out []ImportGroup
	for _, a := range aliases {
		if a.Command != "" && a.Command != "claude" {
			continue
		}
		base := proto.MessagesBaseURL(a.Env["ANTHROPIC_BASE_URL"]) // stored as a saved provider is (saveLauncher)
		if base == "" {
			continue
		}
		v := NewImportGroup(machine, a, base)
		i := slices.IndexFunc(out, func(g ImportGroup) bool { return g.BaseURL == base && g.KeySecret == v.KeySecret })
		if i < 0 {
			g := v
			g.Models, g.Aliases, g.Sources = slices.Clone(v.Models), slices.Clone(v.Aliases), slices.Clone(v.Sources)
			g.VariantGroups = []ImportGroup{v}
			out = append(out, g)
			continue
		}
		out[i].Aliases = append(out[i].Aliases, a.Alias)
		out[i].Sources = append(out[i].Sources, v.Sources...)
		for _, m := range v.Models {
			addImportedModel(&out[i].Models, m)
		}
		out[i].VariantGroups = append(out[i].VariantGroups, v)
	}
	for i := range out {
		if len(out[i].VariantGroups) < 2 {
			out[i].VariantGroups = nil
			continue
		}
		out[i].Differs = importDiffers(out[i].VariantGroups)
	}
	landExisting(out, known)
	return out
}

// NewImportGroup is alias a as a provider of its own: every setting of its env, its model as its models, the
// variables Persona has no field for as its env (importEnv).
func NewImportGroup(machine string, a ZshrcAlias, base string) ImportGroup {
	env := a.Env
	key, auth := importKey(env)
	tier := func(k string) string { id, _ := Strip1M(env[k]); return id }
	model, window := Strip1M(env["ANTHROPIC_MODEL"])
	proxy, noProxy := importProxy(env)
	force := strings.TrimSpace(env["CLAUDE_CODE_SUBAGENT_MODEL_FORCE"])
	g := ImportGroup{KeySecret: key, HeadersSecret: strings.TrimSpace(env["ANTHROPIC_CUSTOM_HEADERS"])}
	g.EnvSecret, g.EnvNames, g.SkippedEnv = importEnv(env)
	g.ManagedLauncher = proto.ManagedLauncher{
		Name: importName(a.Alias), BaseURL: base, Auth: auth, Model: model, Args: a.Args,
		OpusModel: tier("ANTHROPIC_DEFAULT_OPUS_MODEL"), SonnetModel: tier("ANTHROPIC_DEFAULT_SONNET_MODEL"),
		HaikuModel: tier("ANTHROPIC_DEFAULT_HAIKU_MODEL"), FableModel: tier("ANTHROPIC_DEFAULT_FABLE_MODEL"),
		SmallModel: tier("ANTHROPIC_SMALL_FAST_MODEL"), SubagentModel: tier("CLAUDE_CODE_SUBAGENT_MODEL"),
		SubagentForce:          force == "1" || strings.EqualFold(force, "true"),
		CustomModel:            strings.TrimSpace(env["ANTHROPIC_CUSTOM_MODEL_OPTION"]),
		CustomModelName:        strings.TrimSpace(env["ANTHROPIC_CUSTOM_MODEL_OPTION_NAME"]),
		CustomModelDescription: strings.TrimSpace(env["ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION"]),
		Effort:                 strings.TrimSpace(env["CLAUDE_CODE_EFFORT_LEVEL"]),
		CompactWindow:          envInt(env, "CLAUDE_CODE_AUTO_COMPACT_WINDOW"), MaxContext: envInt(env, "CLAUDE_CODE_MAX_CONTEXT_TOKENS"),
		TimeoutMS: envInt(env, "API_TIMEOUT_MS"), Proxy: proxy, NoProxy: noProxy,
		HasHeaders: g.HeadersSecret != "", Source: "zshrc:" + a.Alias + "@" + machine,
		// The alias makes its computer count as having a service of its own: skip would keep the provider off it.
		OwnService: proto.OwnServiceUse,
	}
	if model != "" {
		g.Models = []proto.ProviderModel{{ID: model, ContextWindow: window}}
	}
	g.HasKey, g.HasEnv, g.Aliases = key != "", g.EnvSecret != "", []string{a.Alias}
	g.Sources = []ImportSource{{Alias: a.Alias, File: cmp.Or(a.File, defaultRCFile)}}
	return g
}

// importKey is an alias's key and how it is sent: ANTHROPIC_AUTH_TOKEN (without "Bearer ") as bearer, else
// ANTHROPIC_API_KEY.
func importKey(env map[string]string) (key, auth string) {
	if token := strings.TrimSpace(env["ANTHROPIC_AUTH_TOKEN"]); token != "" {
		return strings.TrimSpace(strings.TrimPrefix(token, "Bearer ")), "bearer"
	}
	return strings.TrimSpace(env["ANTHROPIC_API_KEY"]), "api_key"
}

// existingFor is the stored provider an import lands in: the same base URL and key, and for one alias's own
// provider (alias not ""), made from that alias on any computer (its source).
func existingFor(known []knownProvider, base, key, alias string) string {
	for _, k := range known {
		if k.BaseURL != base || k.Key != key {
			continue
		}
		if alias == "" || strings.HasPrefix(k.source, "zshrc:"+alias+"@") {
			return k.Name
		}
	}
	return ""
}

// landExisting sets where groups and their variants land (existingFor): a variant by its alias too.
func landExisting(groups []ImportGroup, known []knownProvider) {
	for i := range groups {
		g := &groups[i]
		g.Existing = existingFor(known, g.BaseURL, g.KeySecret, "")
		for j := range g.VariantGroups {
			v := &g.VariantGroups[j]
			v.Existing = existingFor(known, v.BaseURL, v.KeySecret, v.Aliases[0])
		}
	}
}

// importSettings are the settings the aliases of a group may set differently, the model aside, in the preview's
// order (Differs): a merged group keeps the first alias's.
var importSettings = []struct {
	name string
	same func(a, b ImportGroup) bool
}{
	{"tiers", func(a, b ImportGroup) bool {
		return a.OpusModel == b.OpusModel && a.SonnetModel == b.SonnetModel && a.HaikuModel == b.HaikuModel &&
			a.FableModel == b.FableModel && a.SmallModel == b.SmallModel && a.SubagentModel == b.SubagentModel &&
			a.SubagentForce == b.SubagentForce
	}},
	{"effort", func(a, b ImportGroup) bool { return a.Effort == b.Effort }},
	{"args", func(a, b ImportGroup) bool { return slices.Equal(a.Args, b.Args) }},
	{"limits", func(a, b ImportGroup) bool {
		return a.CompactWindow == b.CompactWindow && a.MaxContext == b.MaxContext && a.TimeoutMS == b.TimeoutMS
	}},
	{"proxy", func(a, b ImportGroup) bool { return a.Proxy == b.Proxy && a.NoProxy == b.NoProxy }},
	{"headers", func(a, b ImportGroup) bool { return a.HeadersSecret == b.HeadersSecret }},
	{"env", func(a, b ImportGroup) bool { return a.EnvSecret == b.EnvSecret }},
	{"auth", func(a, b ImportGroup) bool { return a.Auth == b.Auth }},
	{"custom_model", func(a, b ImportGroup) bool {
		return a.CustomModel == b.CustomModel && a.CustomModelName == b.CustomModelName &&
			a.CustomModelDescription == b.CustomModelDescription
	}},
}

// importDiffers is what the aliases (each as its own provider) set differently, the model aside.
func importDiffers(variants []ImportGroup) []string {
	var out []string
	for _, setting := range importSettings {
		if slices.ContainsFunc(variants[1:], func(v ImportGroup) bool { return !setting.same(variants[0], v) }) {
			out = append(out, setting.name)
		}
	}
	return out
}

// addImportedModel adds m to models, or raises a known one's context window; reports whether models changed.
func addImportedModel(models *[]proto.ProviderModel, m proto.ProviderModel) bool {
	for i := range *models {
		if (*models)[i].ID == m.ID {
			if m.ContextWindow <= (*models)[i].ContextWindow {
				return false
			}
			(*models)[i].ContextWindow = m.ContextWindow
			return true
		}
	}
	*models = append(*models, m)
	return true
}

// mergeImportedModels puts the imported models into an existing provider's: new ids added, the rest untouched
// except an unknown context window. Reports whether anything changed.
func mergeImportedModels(dst *[]proto.ProviderModel, from []proto.ProviderModel) bool {
	changed := false
	for _, m := range from {
		changed = addImportedModel(dst, m) || changed
	}
	return changed
}

// ErrNoSuchMachine: the import names a machine the hub does not have.
var ErrNoSuchMachine = i18n.Err("assistant-models_import.err_no_machine")

// ZshrcAliases asks machine's node for the claude aliases of its shell files (a var so tests give their own).
var ZshrcAliases = func(ctx context.Context, s *Component, machine string) ([]ZshrcAlias, error) {
	if _, ok := s.host.Device(ctx, machine); !ok {
		return nil, ErrNoSuchMachine
	}
	var out struct {
		Aliases []ZshrcAlias `json:"aliases"`
	}
	err := s.host.Call(ctx, machine, assistantwire.DeviceLaunchersZshrc, struct{}{}, &out)
	return out.Aliases, err
}

// importGroups is machine's aliases (only the one named alias, when it is not "") merged against the stored
// providers, and those providers.
func (c *Component) importGroups(ctx context.Context, machine, alias string) ([]ImportGroup, []StoredLauncher, error) {
	aliases, err := ZshrcAliases(ctx, c, machine)
	if err != nil {
		return nil, nil, err
	}
	if alias != "" {
		aliases = slices.DeleteFunc(slices.Clone(aliases), func(a ZshrcAlias) bool { return a.Alias != alias })
	}
	stored, known, err := c.StoredKnown(ctx)
	if err != nil {
		return nil, nil, err
	}
	return MergeZshrcAliases(machine, aliases, known), stored, nil
}

// StoredKnown is the stored providers (read under the models lock) and each as an import matches against it.
func (c *Component) StoredKnown(ctx context.Context) ([]StoredLauncher, []knownProvider, error) {
	c.models.Mu.Lock()
	stored, err := c.ReadStoredLaunchers(ctx)
	c.models.Mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	known, err := c.knownProviders(stored)
	if err != nil {
		return nil, nil, err
	}
	return stored, known, nil
}

// knownProviders opens only the keys needed to match aliases against every stored provider.
// A key failure cannot be treated as an absent provider; unrelated sealed headers and environment stay opaque.
// A key that is a reference stays the reference (launcher_secrets.go): it matches no alias's key and is not resolved.
func (c *Component) knownProviders(stored []StoredLauncher) ([]knownProvider, error) {
	known := make([]knownProvider, 0, len(stored))
	for _, l := range stored {
		key, err := c.OpenKey(l.KeySealed)
		if err != nil {
			return nil, i18n.Err("assistant-models.err_key_decrypt")
		}
		// One stored before saving dropped a trailing /v1 is the same gateway.
		known = append(known, knownProvider{Name: l.Name, BaseURL: l.LaunchBaseURL(), Key: key, source: l.Source})
	}
	return known, nil
}

// importErr answers a failed launchers.zshrc: 404 for an unknown machine, 503 offline, 409 node_outdated.
func importErr(w http.ResponseWriter, err error) {
	var re *rpc.Error
	switch {
	case errors.Is(err, errManagedLaunchersRead):
		apierr.Write(w, http.StatusInternalServerError, err)
	case errors.Is(err, ErrNoSuchMachine):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, apierr.ErrOffline):
		apierr.WriteCode(w, http.StatusServiceUnavailable, "offline", i18n.Err("assistant-models_import.err_offline"))
	case errors.As(err, &re) && strings.HasPrefix(re.Message, "unknown method"):
		apierr.WriteCode(w, http.StatusConflict, proto.CodeNodeOutdated, i18n.Err("assistant-models_import.outdated"))
	default:
		apierr.Call(w, err)
	}
}

// ImportedLauncher is g as a new stored launcher, its secrets not yet sealed: every computer, on demand, and taken on
// a computer with a service of its own (the alias there makes it count as having one).
func ImportedLauncher(g ImportGroup, now time.Time) StoredLauncher {
	l := StoredLauncher{ManagedLauncher: g.ManagedLauncher, Created: now, Updated: now}
	l.HasHeaders, l.HasEnv = false, false // the preview's; a stored launcher's come from its sealed ones
	use := proto.OwnServiceUse
	_ = scopeInput{OwnService: &use}.applyScope(&l, true, false) // docs/integrations/launchers.md "Device scope and on-demand delivery"
	if l.Auth == "api_key" {
		l.Auth = "" // stored as the default
	}
	l.APIKey, l.Headers, l.Env = "", "", "" // only ever stored sealed
	return l
}

// sealImported makes g a stored launcher: the key, headers and env sealed.
func (c *Component) sealImported(g ImportGroup, now time.Time) (StoredLauncher, error) {
	l := ImportedLauncher(g, now)
	for _, secret := range []struct {
		value string
		to    *string
	}{{g.KeySecret, &l.KeySealed}, {g.HeadersSecret, &l.HeadersSealed}, {g.EnvSecret, &l.EnvSealed}} {
		if secret.value == "" {
			continue
		}
		sealed, err := c.SealKey(secret.value)
		if err != nil {
			return l, err
		}
		*secret.to = sealed
	}
	return l, nil
}

// ImportTaken are the names a provider an import creates cannot take: every launcher Persona lists (the rc-file ones
// of every computer, the stored providers).
func (c *Component) ImportTaken(ctx context.Context, rc []ZshrcLaunchers, stored []StoredLauncher) map[string]bool {
	taken := map[string]bool{}
	for _, v := range c.LauncherViewsFrom(ctx, rc, stored) {
		taken[v.Name] = true
	}
	return taken
}

// claimImportName is the name a new provider called name is saved under: the first of name, name-2, name-3… not
// taken, which is taken from then on.
func claimImportName(taken map[string]bool, name string) string {
	out := name
	for n := 2; taken[out]; n++ {
		out = fmt.Sprintf("%s-%d", name, n)
	}
	taken[out] = true
	return out
}

// ImportNames names what an import of groups would create (CreateAs, when it is not Name), the one rule of the preview
// and the import: groups in the preview's order, against taken (importTaken); a group and its variants each against
// what earlier groups may take (the user picks merged or split later), and every name a group may take is taken for
// the groups after it. What lands in an existing provider is named nothing.
func ImportNames(groups []ImportGroup, taken map[string]bool) {
	name := func(taken map[string]bool, g *ImportGroup) {
		g.CreateAs = ""
		if g.Existing == "" {
			if n := claimImportName(taken, g.Name); n != g.Name {
				g.CreateAs = n
			}
		}
	}
	for i := range groups {
		g := &groups[i]
		merged, split := maps.Clone(taken), maps.Clone(taken)
		name(merged, g)
		for j := range g.VariantGroups {
			name(split, &g.VariantGroups[j])
		}
		maps.Copy(taken, merged)
		maps.Copy(taken, split)
	}
}

// importTarget is the provider g lands in: the stored one it merges into, else the one it makes.
func importTarget(g ImportGroup, stored []StoredLauncher) StoredLauncher {
	if i := slices.IndexFunc(stored, func(l StoredLauncher) bool { return l.Name == g.Existing }); g.Existing != "" && i >= 0 {
		return stored[i]
	}
	return ImportedLauncher(g, time.Time{})
}

// withImportSources fills the hide check of g's aliases and its variants' (aliasHide), against what they land in.
func (c *Component) withImportSources(ctx context.Context, f importHideFacts, g *ImportGroup) error {
	target := importTarget(*g, f.stored)
	for i, src := range g.Sources {
		checked, err := c.AliasHide(ctx, f, src.Alias, target, g.KeySecret)
		if err != nil {
			return err
		}
		checked.File = src.File
		g.Sources[i] = checked
	}
	for i := range g.VariantGroups {
		if err := c.withImportSources(ctx, f, &g.VariantGroups[i]); err != nil {
			return err
		}
	}
	return nil
}

// withoutHide answers every alias of g and its variants hide none: the preview could not tell.
func withoutHide(g *ImportGroup) {
	for i := range g.Sources {
		g.Sources[i] = ImportSource{Alias: g.Sources[i].Alias, File: g.Sources[i].File, Hide: hideNone}
	}
	for i := range g.VariantGroups {
		withoutHide(&g.VariantGroups[i])
	}
}

// ImportPreviewSources fills the preview's hide checks. Only when Persona lists one of the aliases are the facts read
// at all; when they cannot be read, or a check fails, the preview still answers, every alias none (logged): the
// preview never fails over hiding, the import refuses to hide what it cannot check.
func (c *Component) ImportPreviewSources(ctx context.Context, machine string, rc []ZshrcLaunchers, stored []StoredLauncher, groups []ImportGroup) {
	listed := importHideFacts{rc: rc, stored: stored}
	if slices.ContainsFunc(groups, func(g ImportGroup) bool { return slices.ContainsFunc(g.Aliases, listed.listed) }) {
		f, err := c.ImportHideFacts(ctx, machine, rc, stored)
		for i := 0; err == nil && i < len(groups); i++ {
			err = c.withImportSources(ctx, f, &groups[i])
		}
		if err == nil {
			return
		}
		c.host.Logf("launchers import: %s: hide check: %v", machine, err)
	}
	for i := range groups {
		withoutHide(&groups[i])
	}
}

// ImportPicks are the groups in.Providers names, in that order and each once, a group in.Split names as its variants
// (one provider per alias); a name that is no group, or a split one that is not picked, is an error.
func ImportPicks(groups []ImportGroup, in ImportBody) ([]ImportGroup, error) {
	for _, name := range in.Split {
		if !slices.Contains(in.Providers, name) {
			return nil, i18n.Err("assistant-models_import.err_nothing_named", i18n.Args{"name": name})
		}
	}
	var out []ImportGroup
	for k, name := range in.Providers {
		i := slices.IndexFunc(groups, func(g ImportGroup) bool { return g.Name == name })
		if i < 0 {
			return nil, i18n.Err("assistant-models_import.err_nothing_named", i18n.Args{"name": name})
		}
		if slices.Contains(in.Providers[:k], name) {
			continue // named twice: imported once
		}
		if slices.Contains(in.Split, name) && len(groups[i].VariantGroups) > 0 {
			out = append(out, groups[i].VariantGroups...)
		} else {
			out = append(out, groups[i])
		}
	}
	return out, nil
}

// ImportRemoteAliases asks, before the import takes the lock, the other computers its hide check will ask: the same
// check (aliasHide) on what it would import as things are now, its answers kept. Under the lock the check reads only
// these. Nothing when it is not hiding, or what the check reads cannot be read (the import then refuses anyway).
func (c *Component) ImportRemoteAliases(ctx context.Context, groups []ImportGroup, in ImportBody, rc []ZshrcLaunchers, stored []StoredLauncher) map[string]remoteAliases {
	picks, err := ImportPicks(groups, in)
	if !in.HideAliases || err != nil {
		return nil
	}
	ctx = WithSettingsMemo(ctx) // read-only
	f, err := c.ImportHideFacts(ctx, in.Machine, rc, stored)
	if err != nil {
		return nil
	}
	for _, g := range picks {
		target := importTarget(g, stored)
		for _, alias := range g.Aliases {
			if _, err := c.AliasHide(ctx, f, alias, target, g.KeySecret); err != nil {
				return f.remote
			}
		}
	}
	return f.remote
}

// errImportNotHidden: the providers were saved but launchers.hidden was not (a store that writes one setting at a time).
var errImportNotHidden = i18n.Err("assistant-models_import.err_not_hidden")

// ImportBody is POST /api/v1/launchers/import's body: the groups to import (by name), the ones of them to import
// as one provider per alias, and whether to hide the aliases where that is safe. A body without split or
// hide_aliases (an older app) merges every group and hides nothing. Alias reads only that alias of the machine.
type ImportBody struct {
	Machine     string   `json:"machine"`
	Alias       string   `json:"alias"`
	Providers   []string `json:"providers"`
	Split       []string `json:"split"`
	HideAliases bool     `json:"hide_aliases"`
}

// LauncherImportResult is what an import did: the providers created and updated, the aliases hidden, and the ones that
// stay with why (hide in_use or elsewhere).
type LauncherImportResult struct {
	Created []string       `json:"created"`
	Updated []string       `json:"updated"`
	Hidden  []string       `json:"hidden"`
	Kept    []ImportSource `json:"kept"`
}

// ImportLaunchers saves the picked groups: new ones created, ones already stored get the new models only; a split
// group the same way for each of its aliases. With hide, under the same lock, each imported alias whose hide check
// against the providers as saved is ok joins launchers.hidden.
// rc (s.zshrcLaunchers) and remote (other computers' aliases, importRemoteAliases) are read before the lock: under
// it no node is asked, and a computer not asked before counts as elsewhere.
func (c *Component) ImportLaunchers(ctx context.Context, groups []ImportGroup, in ImportBody, rc []ZshrcLaunchers, remote map[string]remoteAliases) (LauncherImportResult, error) {
	res := LauncherImportResult{Created: []string{}, Updated: []string{}, Hidden: []string{}, Kept: []ImportSource{}}
	if _, err := ImportPicks(groups, in); err != nil {
		return res, err
	}
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	list, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return res, err
	}
	known, err := c.knownProviders(list)
	if err != nil {
		return res, err
	}
	// The preview may precede another mutation: where each lands and the names it takes are worked out again against
	// today's checked snapshot, by the preview's rules.
	landExisting(groups, known)
	ImportNames(groups, c.ImportTaken(ctx, rc, list))
	now := time.Now().UTC()
	type landing struct{ alias, provider, key string }
	var landed []landing
	picks, _ := ImportPicks(groups, in) // the names were checked above; the groups now as landExisting and importNames left them
	for _, g := range picks {
		target := g.Existing
		if target != "" {
			j := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == g.Existing })
			if j >= 0 && mergeImportedModels(&list[j].Models, g.Models) {
				list[j].Updated = now
			}
			if !slices.Contains(res.Updated, target) {
				res.Updated = append(res.Updated, target)
			}
		} else {
			g.Name = cmp.Or(g.CreateAs, g.Name)
			l, err := c.sealImported(g, now)
			if err != nil {
				return res, err
			}
			list = append(list, l)
			res.Created = append(res.Created, l.Name)
			target = l.Name
		}
		for _, a := range g.Aliases {
			landed = append(landed, landing{a, target, g.KeySecret})
		}
	}
	if in.HideAliases {
		// Checked against the list as it is saved, before it is: a failed check leaves everything as it was. Nothing is
		// written until the checks are done, so they share one read of each setting.
		hctx := WithSettingsMemo(ctx)
		f, err := c.ImportHideFacts(hctx, in.Machine, rc, list)
		if err != nil {
			return res, err
		}
		f.Ask, f.remote = false, maps.Clone(remote) // no node is asked under the lock
		if f.remote == nil {
			f.remote = map[string]remoteAliases{}
		}
		for _, a := range landed {
			j := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == a.provider })
			if j < 0 {
				continue
			}
			src, err := c.AliasHide(hctx, f, a.alias, list[j], a.key)
			if err != nil {
				return res, err
			}
			switch src.Hide {
			case hideOK:
				res.Hidden = append(res.Hidden, a.alias)
			case hideInUse, hideElsewhere:
				res.Kept = append(res.Kept, src)
			}
		}
	}
	if len(res.Hidden) == 0 {
		return res, c.storeManagedLaunchers(ctx, list)
	}
	// launchers.hidden only: the shell files stay as they are, and Hidden restores an alias. Read again here, not
	// from the checks' memo: under the lock, so no other hide or restore is lost.
	hidden, err := c.readHiddenLaunchers(ctx)
	if err != nil {
		return res, err
	}
	for _, a := range res.Hidden {
		if !slices.Contains(hidden, a) {
			hidden = append(hidden, a)
		}
	}
	err = c.storeManagedAnd(ctx, list, map[string]any{LaunchersHiddenKey: hidden}) // one transaction
	if errors.Is(err, errNoSettingsBatch) {
		if err := c.storeManagedLaunchers(ctx, list); err != nil {
			return res, err
		}
		if err := c.PutSetting(ctx, LaunchersHiddenKey, hidden); err != nil {
			c.host.Logf("launchers import: providers saved, aliases not hidden: %v", err)
			return res, errImportNotHidden
		}
		return res, nil
	}
	return res, err
}

func (c *Component) LauncherImportRoutes() {
	c.host.Handle("POST /api/v1/launchers/import/parse", c.parsePasteRoute)
	c.host.Handle("GET /api/v1/launchers/import", func(w http.ResponseWriter, r *http.Request) {
		machine := r.URL.Query().Get("machine")
		if machine == "" {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models_import.err_machine_required"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		groups, stored, err := c.importGroups(ctx, machine, r.URL.Query().Get("alias"))
		if err != nil {
			importErr(w, err)
			return
		}
		ctx = WithSettingsMemo(ctx) // read-only from here: every alias's check resolves the same purposes
		rc := c.ZshrcLaunchers(ctx, false)
		ImportNames(groups, c.ImportTaken(ctx, rc, stored))
		c.ImportPreviewSources(ctx, machine, rc, stored, groups)
		providers := make([]ImportedProvider, 0, len(groups))
		for _, g := range groups {
			providers = append(providers, g.preview()) // the key, headers and env stay in g
		}
		apierr.WriteJSON(w, map[string]any{"machine": machine, "providers": providers})
	})
	c.host.Handle("POST /api/v1/launchers/import", func(w http.ResponseWriter, r *http.Request) {
		var in ImportBody
		if err := decodeBody(w, r, &in, 64<<10); err != nil {
			writeBodyErr(w, err, err)
			return
		}
		if in.Machine == "" || len(in.Providers) == 0 {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-models_import.err_machine_providers_required"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		groups, stored, err := c.importGroups(ctx, in.Machine, in.Alias)
		if err != nil {
			importErr(w, err)
			return
		}
		// What the nodes say is asked first, without the configuration lock.
		rc := c.ZshrcLaunchers(ctx, false)
		remote := c.ImportRemoteAliases(ctx, groups, in, rc, stored)
		res, err := c.ImportLaunchers(ctx, groups, in, rc, remote)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errManagedLaunchersRead) || errors.Is(err, errImportNotHidden) {
				status = http.StatusInternalServerError
			}
			apierr.Write(w, status, err)
			return
		}
		apierr.WriteJSON(w, res)
	})
}

func NonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// PickerDefault is GET /api/v1/machines/{mid}/launchers's default: ?purpose=assistant for ordinary chats,
// task for computer-scoped scheduled-task inheritance, or "New Agent"'s agent.new when absent.
func (c *Component) PickerDefault(ctx context.Context, r *http.Request, picker []assistantwire.ConfiguredLauncher) map[string]any {
	purpose := r.URL.Query().Get("purpose")
	if purpose == "assistant" || purpose == PurposeMain {
		return c.assistantPickerDefaultFor(ctx, picker, purpose)
	}
	if purpose == "" {
		purpose = "agent.new"
	}
	if purpose == "task" && r.PathValue("mid") != "" {
		if b, err := c.modelEvaluator(ctx).taskBaseline(r.PathValue("mid"), nil); err == nil {
			return launcherPickerBinding(b)
		}
	}
	return c.LauncherDefault(ctx, purpose)
}

// LauncherDefault is what a launcher picker shows as "Default: …": purpose's effective provider (the launcher's name),
// model and effort. Nil when purpose is not a launcher use.
func (c *Component) LauncherDefault(ctx context.Context, purpose string) map[string]any {
	p, err := c.ModelPurpose(ctx, purpose, c.ModelProviders(ctx))
	if err != nil || p.Kind != "launcher" {
		return nil
	}
	return launcherPickerBinding(p.Effective)
}

// assistantPickerDefault fills the effective default from the choices already read for the picker and the last
// snapshot. Building the full Settings provider catalog here could wait for another shell scan on a cold manager.
func (c *Component) assistantPickerDefault(ctx context.Context, picker []assistantwire.ConfiguredLauncher) map[string]any {
	return c.assistantPickerDefaultFor(ctx, picker, "assistant")
}

func (c *Component) assistantPickerDefaultFor(ctx context.Context, picker []assistantwire.ConfiguredLauncher, purpose string) map[string]any {
	b, err := c.ResolveModel(ctx, purpose)
	if err != nil {
		return nil
	}
	name, launcher := strings.CutPrefix(b.Provider, "launcher.")
	if !launcher || name == "" {
		return nil // the main chat can start only a launcher, even if an older record holds a direct API ID
	}
	followsLauncher := b.Model == ""
	if followsLauncher {
		if m, ok := c.ManagedNamed(ctx, name); ok {
			b.Model = m.Model
		} else if i := slices.IndexFunc(picker, func(l assistantwire.ConfiguredLauncher) bool {
			return l.Name == name && name != "claude" && listedRCLauncher(l.Launcher)
		}); i >= 0 {
			b.Model = picker[i].Model
		} else {
			lastSeen, _ := c.ZshrcLaunchersLastSeen(ctx)
			views := c.launcherViewsOf(ctx, lastSeen)
			if i := slices.IndexFunc(views, func(v LauncherView) bool { return v.Name == name }); i >= 0 {
				b.Model = views[i].Model
			}
		}
	}
	out := launcherPickerBinding(b)
	if followsLauncher && b.Model != "" {
		// the model is the launcher's own default, not one the purpose names: what a session started on it answers as
		// (its transcript's model) is what this default runs, which clients show over this name
		out["model_source"] = "launcher"
	}
	return out
}

func launcherPickerBinding(b assistantwire.ModelBinding) map[string]any {
	out := map[string]any{"provider": strings.TrimPrefix(b.Provider, "launcher."), "model": b.Model, "effort": b.Effort}
	if b.PermissionMode != "" {
		out["permission_mode"] = b.PermissionMode
	}
	return out
}
