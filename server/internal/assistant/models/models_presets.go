package models

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The model providers Settings › Model providers adds a provider from (the user fills in only the key): the built-in ones
// (presets_builtin.json, docs/assistant/onboarding.md 4.3) and the plugins' (docs/extensions/extensions.md "Model providers", as the hub has them:
// plugins.presets). A launcher on a preset's gateway offers the gateway's models in "New Agent".

type LauncherPreset = assistantwire.LauncherPreset

// builtinPlugin is the plugin field of the built-in presets; their ids are builtin/<vendor>.
const builtinPlugin = "builtin"

//go:embed presets_builtin.json
var builtinPresetsJSON []byte

// builtinPreset is one entry of presets_builtin.json: a preset and where it can be opened without a VPN or a foreign
// card (cn, global or both), which orders the list for the request's language.
type builtinPreset struct {
	LauncherPreset
	Region string `json:"region"`
}

// BuiltinPresets are read on first use, not whenever personad starts (a hook too, #1308).
var BuiltinPresets = sync.OnceValue(func() []builtinPreset {
	var list []builtinPreset
	if err := json.Unmarshal(builtinPresetsJSON, &list); err != nil {
		panic("presets_builtin.json: " + err.Error())
	}
	return list
})

// PresetSlug is the vendor part of a preset id (builtin/deepseek → deepseek, <plugin>/<provider> → <provider>).
func PresetSlug(id string) string {
	if _, after, ok := strings.Cut(id, "/"); ok {
		return after
	}
	return id
}

// builtinLauncherPresets are the built-in presets for l: names and descriptions in l, the ones that can be opened from
// where l is spoken first (Chinese: the vendors in China, else Anthropic and the international endpoints), each group
// in the file's order.
func builtinLauncherPresets(l i18n.Lang) []LauncherPreset {
	first := func(region string) bool {
		if l == i18n.ZhHans {
			return region != "global"
		}
		return region != "cn"
	}
	var head, tail []LauncherPreset
	for _, b := range BuiltinPresets() {
		pr := b.LauncherPreset
		pr.Extension = builtinPlugin
		pr.Models = slices.Clone(pr.Models)
		key := strings.ReplaceAll(PresetSlug(pr.ID), "-", "_")
		pr.DisplayName = i18n.T(l, "assistant-models_presets.name_"+key)
		pr.Description = i18n.T(l, "assistant-models_presets.desc_"+key)
		if first(b.Region) {
			head = append(head, pr)
		} else {
			tail = append(tail, pr)
		}
	}
	return append(head, tail...)
}

// mergePresets is the built-in presets with the plugins' after them; a plugin's with a built-in one's id takes its
// place.
func mergePresets(builtin, plugins []LauncherPreset) []LauncherPreset {
	out := slices.Clone(builtin)
	for _, pr := range plugins {
		if i := slices.IndexFunc(out, func(b LauncherPreset) bool { return b.ID == pr.ID }); i >= 0 {
			out[i] = pr
			continue
		}
		out = append(out, pr)
	}
	return out
}

// launcherPresets are the built-in providers and the plugins' now, in the request's language.
func (c *Component) launcherPresets(ctx context.Context) []LauncherPreset {
	var res struct {
		Presets []LauncherPreset `json:"presets"`
	}
	if err := c.host.AppCall(ctx, assistantwire.AppPlugins, assistantwire.PluginsPresets, map[string]any{}, &res); err != nil {
		c.host.Logf("launchers: the plugins' providers: %v", err)
	}
	return mergePresets(builtinLauncherPresets(c.RequestCtxLang(ctx)), res.Presets)
}

// PresetByID is the preset id names, if there is one.
func (c *Component) PresetByID(ctx context.Context, id string) (LauncherPreset, bool) {
	for _, pr := range c.launcherPresets(ctx) {
		if pr.ID == id {
			return pr, true
		}
	}
	return LauncherPreset{}, false
}

// PresetModel is a preset's default model: its own, else the first it lists.
func PresetModel(pr LauncherPreset) string {
	if pr.Model == "" && len(pr.Models) > 0 {
		return pr.Models[0].ID
	}
	return pr.Model
}

// presetFill fills in what a launcher added from a preset leaves empty.
func (c *Component) presetFill(ctx context.Context, in *LauncherInput) error {
	if in.Preset == "" {
		return nil
	}
	pr, ok := c.PresetByID(ctx, in.Preset)
	if !ok {
		return errNoPreset
	}
	if in.Kind == "" {
		in.Kind = pr.Kind
	}
	if in.API == "" {
		in.API = pr.API
	}
	if in.BaseURL == "" {
		in.BaseURL = pr.BaseURL
	}
	if in.Auth == "" {
		in.Auth = pr.Auth
	}
	if in.Model == "" {
		in.Model = PresetModel(pr)
	}
	if in.SmallModel == "" && in.Kind != "api" {
		in.SmallModel = pr.SmallModel
	}
	return nil
}

// presetDisplayName is the display name a provider gets when the hub named it from preset (launcherNameFor gave it
// n, 1 for the bare slug): the preset's localized name, with the same number after it when n > 1 ("Zhipu GLM 2"), so
// two providers from one preset tell apart in Model configuration. A provider the user named keeps showing that name.
func (c *Component) presetDisplayName(ctx context.Context, preset string, n int) string {
	pr, ok := c.PresetByID(ctx, preset)
	if !ok {
		return ""
	}
	return numberedName(cmp.Or(pr.DisplayName, pr.Name), n)
}

// numberedName is a display name the hub gives a provider it named with n (1 for the bare slug): with the same number
// after it when n > 1 ("Zhipu GLM 2"), name cut so the whole fits maxDisplayName (a long gateway host).
func numberedName(name string, n int) string {
	suffix := ""
	if n > 1 {
		suffix = " " + strconv.Itoa(n)
	}
	if r := []rune(name); len(r)+len(suffix) > maxDisplayName {
		name = strings.TrimRight(string(r[:maxDisplayName-len(suffix)]), ".- ")
	}
	return name + suffix
}

// launcherNameFor is the name a provider added from preset gets when none is given: the vendor's slug, -2, -3… after
// it while taken. n is 1 for the bare slug, else the number after it.
func launcherNameFor(preset string, taken func(string) bool) (name string, n int) {
	return freeLauncherName(cmp.Or(launcherSlug(PresetSlug(preset)), "provider"), taken)
}

// customLauncherName is the name a provider added without a preset gets when none is given (#5029): the slug of its
// display name, else of its gateway's host (gw.example.com → gw-example-com), else provider; -2, -3… after it while
// taken. n is as launcherNameFor's.
func customLauncherName(displayName, host string, taken func(string) bool) (name string, n int) {
	return freeLauncherName(cmp.Or(launcherSlug(displayName), launcherSlug(host), "provider"), taken)
}

// launcherSlug is s made to fit the launcher name rule (managedLauncherName): lower case, each run of other characters
// one -, none at either end, at most 40 bytes, p- before a leading digit. "" when nothing of s is left ("智谱").
func launcherSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	if slug != "" && slug[0] >= '0' && slug[0] <= '9' {
		slug = "p-" + slug
	}
	return slug
}

// freeLauncherName is base while no launcher has it (taken) and no route keeps it (reservedLauncherNames), else the
// first free one of base-2, base-3…; n is 1 for base itself, else the number after it.
func freeLauncherName(base string, taken func(string) bool) (name string, n int) {
	used := func(n string) bool { return taken(n) || slices.Contains(ReservedLauncherNames, n) }
	if !used(base) {
		return base, 1
	}
	for i := 2; ; i++ {
		if n := base + "-" + strconv.Itoa(i); !used(n) {
			return n, i
		}
	}
}

// PresetFor is the launcher-kind preset a launcher reaches its gateway through: the one it was added from, else the one
// whose address is the launcher's gateway (a provider added by hand, or a ~/.zshrc launcher, on a plugin's gateway;
// built-in presets match only by id).
func PresetFor(presets []LauncherPreset, preset, baseURL string) (LauncherPreset, bool) {
	return gatewayPreset(presets, "launcher", preset, baseURL)
}

func gatewayPreset(presets []LauncherPreset, kind, preset, baseURL string) (LauncherPreset, bool) {
	var byURL *LauncherPreset
	want := normalGateway(baseURL)
	for i, pr := range presets {
		if pr.Kind != kind || kind == "api" && !MessagesAPI(pr.API) {
			continue
		}
		if preset != "" && pr.ID == preset {
			return pr, true
		}
		// Built-in presets are vendors' public endpoints: a launcher only gets their models when it was added from one,
		// not because it happens to point at api.anthropic.com.
		if byURL == nil && want != "" && pr.Extension != builtinPlugin && normalGateway(pr.BaseURL) == want {
			byURL = &presets[i]
		}
	}
	if byURL != nil {
		return *byURL, true
	}
	return LauncherPreset{}, false
}

// normalGateway compares launcher gateway addresses: no scheme case, host case, trailing slash or trailing /v1
// differences (a launcher saved from ".../v1" is stored without it, proto.MessagesBaseURL).
func normalGateway(u string) string {
	return strings.ToLower(proto.MessagesBaseURL(u))
}

// withPresetModels adds a preset's models to a launcher's /model list (its own entries first, then the gateway's that
// are not among them): a gateway with a hundred models otherwise shows only the launcher's one in "New Agent".
func withPresetModels(res proto.LauncherModels, pr LauncherPreset) proto.LauncherModels {
	seen := map[string]bool{}
	for _, m := range res.Models {
		seen[m.ID] = true
		if m.Resolved != "" {
			seen[m.Resolved] = true
		}
	}
	for _, m := range pr.Models {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		res.Models = append(res.Models, proto.AgentModel{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Description: cmp.Or(pr.DisplayName, pr.Name)})
	}
	return res
}

func savedProviderModels(l StoredLauncher) map[string]proto.ProviderModel {
	if len(l.Models) == 0 {
		return nil
	}
	saved := make(map[string]proto.ProviderModel, len(l.Models))
	for _, m := range l.Models {
		if _, exists := saved[m.ID]; m.ID != "" && !exists {
			saved[m.ID] = m
		}
	}
	return saved
}

// withProviderModels appends the managed provider's extra models and fills missing effort metadata on Claude rows.
// Claude's Default row sends no model, so its resolved ID does not count as an explicit choice.
func withProviderModels(res proto.LauncherModels, l StoredLauncher) proto.LauncherModels {
	if len(l.Models) == 0 {
		return res
	}
	claude := res.Agent == "" || res.Agent == "claude"
	var saved map[string]proto.ProviderModel
	if claude {
		saved = savedProviderModels(l)
		res.Models = slices.Clone(res.Models)
	}
	seen := map[string]bool{}
	for i, m := range res.Models {
		seen[m.ID] = true
		if m.Resolved != "" && (!claude || !m.Default) {
			seen[m.Resolved] = true
		}
		if claude && !m.Default && !m.Custom {
			fillProviderModelEffort(&res.Models[i], savedModelForEffort(saved, m))
		}
	}
	for _, m := range l.Models {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		row := proto.AgentModel{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Description: cmp.Or(l.DisplayName, l.Name)}
		if !m.NoEffort {
			row.Efforts, row.DefaultEffort = m.Efforts, m.DefaultEffort
		}
		res.Models = append(res.Models, row)
	}
	return res
}

// Match exact declarations before looking up the base model's efforts. The suffix affects the context window, so
// the base ID is used only for effort metadata; it still gets its own row when saved separately.
func savedModelForEffort(saved map[string]proto.ProviderModel, row proto.AgentModel) proto.ProviderModel {
	for _, id := range []string{row.ID, row.Resolved, strings.TrimSuffix(row.ID, "[1m]"), strings.TrimSuffix(row.Resolved, "[1m]")} {
		if m, ok := saved[id]; ok {
			return m
		}
	}
	return proto.ProviderModel{}
}

func fillProviderModelEffort(row *proto.AgentModel, saved proto.ProviderModel) {
	if saved.NoEffort {
		return
	}
	if len(row.Efforts) == 0 {
		row.Efforts = saved.Efforts
	}
	if row.DefaultEffort == "" && (len(row.Efforts) == 0 || slices.Contains(row.Efforts, saved.DefaultEffort)) {
		row.DefaultEffort = saved.DefaultEffort
	}
}

// presetModels adds a managed launcher's configured models. Claude Code also gets the models of the preset behind
// the launcher (managed: its preset or gateway; ~/.zshrc: the gateway the node read from it).
func (c *Component) presetModels(ctx context.Context, machine, name string, res proto.LauncherModels, l StoredLauncher, managed bool) proto.LauncherModels {
	if proto.IsExternalLauncher(name) {
		return res
	}
	if managed {
		if l.Kind == "api" {
			if MessagesAPI(l.API) && (res.Agent == "" || res.Agent == "claude") {
				return withProviderModels(res, l)
			}
			return res
		}
		res = withProviderModels(res, l)
		if l.GatewayCatalog != nil {
			return res // the live catalog supersedes the preset's static seed list
		}
	}
	if res.Agent != "" && res.Agent != "claude" {
		return res
	}
	presets := c.launcherPresets(ctx)
	if managed {
		if pr, ok := PresetFor(presets, l.Preset, l.BaseURL); ok {
			return withPresetModels(res, pr)
		}
		return res
	}
	if len(presets) == 0 {
		return res
	}
	if l, ok := c.knownZshrcLauncher(ctx, machine, name); ok && l.Agent == "" {
		if pr, ok := PresetFor(presets, "", l.BaseURL); ok {
			return withPresetModels(res, pr)
		}
	}
	return res
}

// InheritedSpawnModel finds the launch argument represented by a parent session's model receipt.
func (c *Component) InheritedSpawnModel(ctx context.Context, machine string, parent proto.Session) string {
	if parent.RequestedModel != nil {
		return *parent.RequestedModel
	}
	if !proto.ValidModelID(parent.Model) {
		return parent.Model
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if parent.Host != "" {
		ctx = context.WithValue(ctx, LauncherModelHostKey{}, parent.Host)
	}
	catalog, err := c.LauncherModelRows(ctx, machine, parent.Launcher, false)
	if err != nil {
		return parent.Model
	}
	// Use the launcher's original rows: the picker folds rows that run the same model. An exact ID always
	// wins, and separate routes or context windows with the same reported resolution are ambiguous.
	match := ""
	for _, row := range catalog.Models {
		if row.ID == parent.Model || row.ResolvedOffered && row.Resolved == parent.Model || slices.Contains(row.Aliases, parent.Model) {
			return parent.Model
		}
		if row.Resolved != parent.Model || !proto.ValidModelID(row.ID) || row.ID == "default" || slices.Contains(UnfoldedAliases, strings.TrimSuffix(strings.ToLower(row.ID), "[1m]")) {
			continue
		}
		if match != "" && match != row.ID {
			return parent.Model
		}
		match = row.ID
	}
	if match == "" || c.declaredSpawnModel(ctx, machine, parent) {
		return parent.Model
	}
	return match
}

// A legacy session's reply may also be a usable ID in its own right. Consult these declarations only
// after the node returned one possible reverse mapping. The picker's merged rows hide this distinction.
func (c *Component) declaredSpawnModel(ctx context.Context, machine string, parent proto.Session) bool {
	name, model := parent.Launcher, parent.Model
	if proto.IsExternalLauncher(name) || parent.SourceKind == proto.SourceRuntime || proto.RuntimeEngine(parent.Host) {
		return false // a runtime's rows belong to its provider, even when a shell launcher shares its name
	}
	if parent.Host == "" {
		if d, ok := c.host.Device(ctx, machine); ok && proto.RuntimeEngine(d.Engine) {
			return false // the node used its default host for this catalog
		}
	}
	if c.isCustomModel(ctx, machine, name, model) {
		return true // this exact pick already ran on this machine and launcher
	}
	kind, preset, gateway := "launcher", "", ""
	ctx = WithSettingsMemo(ctx)
	if l, ok := c.ManagedNamed(ctx, name); ok && (l.Kind != "api" || MessagesAPI(l.API)) && c.LauncherScopeErr(ctx, machine, name) == nil {
		if l.GatewayCatalog != nil {
			return providerOffers(l, model)
		}
		if providerOffers(l, model) {
			return true
		}
		if l.Kind == "api" {
			kind = "api"
		} else if l.AgentType() != "claude" {
			return false
		}
		preset, gateway = l.Preset, l.BaseURL
	} else {
		// A shell's gateway address is part of its last launcher listing. Never refresh the fleet to infer a model.
		seen, _ := c.ZshrcLaunchersLastSeen(ctx)
		l, ok := launcherInSnapshot(seen, machine, name)
		if !ok || l.Source != "" && !MachineSource(l.Source) {
			return false
		}
		if l.Model == model {
			return true
		}
		if l.Agent != "" && l.Agent != "claude" {
			return false
		}
		gateway = l.BaseURL
	}
	if preset == "" && gateway == "" {
		return false
	}
	pr, ok := gatewayPreset(c.launcherPresets(ctx), kind, preset, gateway)
	if !ok {
		return false
	}
	if pr.Model == model || pr.SmallModel == model {
		return true
	}
	for _, m := range pr.Models {
		if m.ID == model {
			return true
		}
	}
	return false
}

// knownZshrcLauncher is machine's ~/.zshrc launcher name as the hub last saw it, so the picker does not wait on a
// second node call; only a launcher never seen is asked for now.
func (c *Component) knownZshrcLauncher(ctx context.Context, machine, name string) (proto.Launcher, bool) {
	if l, ok := launcherInSnapshot(c.ZshrcLaunchers(ctx, false), machine, name); ok {
		return l, true
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := c.MachineLaunchers(cctx, machine)
	if err != nil {
		return proto.Launcher{}, false
	}
	return launcherNamed(list, name)
}

func launcherInSnapshot(seen []ZshrcLaunchers, machine, name string) (proto.Launcher, bool) {
	for _, m := range seen {
		if m.MachineID == machine {
			return launcherNamed(m.Launchers, name)
		}
	}
	return proto.Launcher{}, false
}

func launcherNamed(list []proto.Launcher, name string) (proto.Launcher, bool) {
	for _, l := range list {
		if l.Name == name {
			return l, true
		}
	}
	return proto.Launcher{}, false
}
