package models

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// One row per model in a launcher's /model list (#10365, #21237, docs/assistant/model-config.md "One row per model"). Claude
// Code lists each tier alias as a row of its own, and a gateway provider whose tiers all name one model (Persona fills
// the tiers it leaves empty with its model) showed "Opus 5.5" four times, then a fifth time for the same model behind
// another route of the gateway. A gateway that lists a model both undated and as its one dated snapshot listed it
// twice too (datedTwins), and the tier aliases Claude Code names by tier only ("Opus") did not say which model they run
// (tierNames). The manager folds and names the list once, for every picker on every client; the node's list, which its
// fallback order reads, stays as Claude Code gives it.

// standardContextWindow: the window Claude Code counts for a model whose name has no "[1m]" (node/launcherenv.go).
const standardContextWindow = 200000

// UnfoldedAliases run another model than the one they resolve to some of the time (opusplan: Opus in plan mode, Sonnet
// otherwise), so they stay rows of their own.
var UnfoldedAliases = []string{"opusplan"}

// foldModels is a launcher's /model list (in its order) with the rows that run the same model with the same context
// window on it folded into one row, at its first member's place. The Default row stays as it is: it sends no model and
// follows the launcher's configuration. The folded row's ID is the concrete model when concrete (a Persona-managed
// provider whose gateway is not Anthropic's API: a pick then sends a model ID the gateway serves, not a tier alias),
// else its first member's; its name the first member's own (not an ID), its efforts and speeds the first member's that
// has any. Every other spelling of its members (IDs and what they resolve to) is in Aliases, and still picks it
// (listsModel, launcherModelSet). declared: the context windows the provider gives its models (none for a launcher
// Persona does not manage). Rows are never folded across routes ("kiro/x" and "x" are different IDs) or windows.
func foldModels(models []proto.AgentModel, concrete bool, declared []proto.ProviderModel) []proto.AgentModel {
	members := map[string][]int{}
	var order []string
	twins := datedTwins(models)
	for i, m := range models {
		k, ok := modelFoldKey(m, declared, twins)
		if !ok {
			continue
		}
		if _, seen := members[k]; !seen {
			order = append(order, k)
		}
		members[k] = append(members[k], i)
	}
	folded := map[int]proto.AgentModel{} // a group's row, at its first member's index
	gone := map[int]bool{}
	for _, k := range order {
		if at := members[k]; len(at) > 1 {
			folded[at[0]] = foldedRow(models, at, concrete, twins)
			for _, i := range at[1:] {
				gone[i] = true
			}
		}
	}
	if len(gone) == 0 {
		return models
	}
	out := make([]proto.AgentModel, 0, len(models)-len(gone))
	for i, m := range models {
		if row, ok := folded[i]; ok {
			out = append(out, row)
		} else if !gone[i] {
			out = append(out, m)
		}
	}
	return out
}

// datedTwins is the dated snapshots in a list ("claude-haiku-4-5-20251001") whose undated id ("claude-haiku-4-5") the
// list has too, each to that id: a gateway that lists both lists one model twice, the undated id standing for its
// snapshot. Only where the list has one snapshot of that id: of two or more, the undated id runs only one of them, and
// none is mapped. What a row runs counts (what an alias resolves to, else its ID), without "[1m]"; a route ("kiro/")
// stays part of the id, so nothing pairs across routes.
func datedTwins(models []proto.AgentModel) map[string]string {
	undated := map[string]bool{}
	snapshots := map[string][]string{}
	for _, m := range models {
		id, _ := strings.CutSuffix(cmp.Or(m.Resolved, m.ID), "[1m]")
		date := modelDateSuffix.FindString(id)
		if date == "" {
			undated[id] = true
			continue
		}
		name := strings.TrimSuffix(id, date)
		if !slices.Contains(snapshots[name], id) {
			snapshots[name] = append(snapshots[name], id)
		}
	}
	twins := map[string]string{}
	for name, ids := range snapshots {
		if undated[name] && len(ids) == 1 {
			twins[ids[0]] = name
		}
	}
	return twins
}

// modelFoldKey is what a row runs on its launcher: the model (what an alias resolves to, without "[1m]"; for a dated
// snapshot the undated id it is listed under too, datedTwins) and the context window it runs with (the provider's
// declared one for the row's own spelling, else 1M for a "[1m]" name, else 0: Claude Code's own). false for a row that never folds: the Default
// row, a typed ID, one with no ID, an unfoldedAliases one.
func modelFoldKey(m proto.AgentModel, declared []proto.ProviderModel, twins map[string]string) (string, bool) {
	alias, _ := strings.CutSuffix(strings.ToLower(m.ID), "[1m]")
	if m.ID == "" || m.Default || m.Custom || slices.Contains(UnfoldedAliases, alias) {
		return "", false
	}
	id := m.Resolved
	if id == "" {
		id = m.ID
	}
	base, marked := strings.CutSuffix(id, "[1m]")
	w := 0
	for _, pm := range declared {
		if pm.ID == id || pm.ID == base {
			w = pm.ContextWindow
			break
		}
	}
	// a provider's model over 200K runs as "<id>[1m]" with its own window (node sdkModel), so both spellings count it;
	// a "[1m]" name counts 1M whatever is declared below that
	if marked && w <= standardContextWindow {
		w = contextWindow1M
	}
	// the window is the row's own spelling's (the node looks a snapshot's up by its own ID, providerModel), and only then
	// does a dated snapshot stand for its undated ID: a snapshot the provider declares no window for runs with Claude
	// Code's own, so it does not join the undated ID's 1M row
	if undated, ok := twins[base]; ok {
		base = undated
	}
	return base + "\x00" + strconv.Itoa(w), true
}

// foldedRow is the one row for models[at...] (foldModels). A dated snapshot gives way to its undated id when that is a
// member too (datedTwins): the undated id names the model, the snapshot stays one of the row's aliases.
func foldedRow(models []proto.AgentModel, at []int, concrete bool, twins map[string]string) proto.AgentModel {
	row := models[at[0]]
	row.Aliases = nil
	id := row.ID
	if concrete {
		// a member that runs as itself (a gateway's or the provider's own entry), else what the aliases resolve to
		id = ""
		for _, i := range at {
			if m := models[i]; m.Resolved == "" {
				if _, alias := apiTierAliasKey(m.ID); !alias {
					id = m.ID
					break
				}
			}
		}
		id = cmp.Or(id, row.Resolved, row.ID)
	}
	if snapshot, marked := strings.CutSuffix(id, "[1m]"); twins[snapshot] != "" {
		undated := twins[snapshot]
		if marked {
			undated += "[1m]"
		}
		for _, i := range at {
			if models[i].ID == undated {
				id = undated
				break
			}
		}
	}
	row.ID = id
	if row.Resolved == id {
		row.Resolved = ""
	}
	row.Name = id
	for _, i := range at {
		if m := models[i]; m.Name != "" && m.Name != m.ID {
			row.Name = m.Name
			break
		}
	}
	for _, i := range at {
		if m := models[i]; len(row.Efforts) == 0 && len(m.Efforts) > 0 {
			row.Efforts, row.DefaultEffort = m.Efforts, m.DefaultEffort
		}
		if m := models[i]; len(row.ServiceTiers) == 0 && len(m.ServiceTiers) > 0 {
			row.ServiceTiers = m.ServiceTiers
		}
	}
	seen := map[string]bool{row.ID: true, row.Resolved: true}
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			row.Aliases = append(row.Aliases, v)
		}
	}
	for _, i := range at {
		add(models[i].ID)
		for _, a := range models[i].Aliases {
			add(a)
		}
	}
	for _, i := range at {
		add(models[i].Resolved)
	}
	return row
}

// routeNames tells apart the rows of one list that still read the same after foldModels: one whose ID goes through a
// route of the gateway ("kiro/claude-opus-5-5", the text before its "/") says that route after its name ("Opus 5.5
// (kiro)"); the one without a route keeps the plain name. The Default row is left as it is.
func routeNames(models []proto.AgentModel, lang i18n.Lang) {
	names := map[string]map[string]bool{}
	for _, m := range models {
		if m.Default {
			continue
		}
		if names[m.Name] == nil {
			names[m.Name] = map[string]bool{}
		}
		names[m.Name][m.ID] = true
	}
	for i, m := range models {
		if m.Default || len(names[m.Name]) < 2 {
			continue
		}
		if route, _, ok := strings.Cut(m.ID, "/"); ok && route != "" {
			models[i].Name = Mc(lang, "model_route_name", i18n.Args{"name": m.Name, "route": route})
		}
	}
}

// tierOnlyName is the name Claude Code gives a tier alias, which says only its tier: "Opus", "Opus (1M context)".
var tierOnlyName = lazyre.New(`^([A-Za-z]+)(\s*\(1M context\))?$`)

// claudeModelVersion is a Claude model id by family and version once its date is dropped ("claude-opus-5-5"), for
// claudeModelName's name of a model the built-in catalog does not name.
var claudeModelVersion = lazyre.New(`^claude-([a-z]+)-(\d{1,2})(?:-(\d{1,2}))?$`)

// claudeModelName is the name of Claude model id (a vendor prefix, "[1m]" and a date suffix aside): the built-in
// catalog's own entry's, else one read from the id ("claude-fable-5-2": "Fable 5.2"); "" for another kind of model.
func claudeModelName(id string) string {
	key := catalogGenerationKey(id)
	if !strings.HasPrefix(key, "claude-") {
		return ""
	}
	if c, ok := CatalogModel(key); ok && c.InheritedFrom == "" && c.Name != "" {
		return c.Name
	}
	v := claudeModelVersion.FindStringSubmatch(key)
	if v == nil {
		return ""
	}
	name := strings.ToUpper(v[1][:1]) + v[1][1:] + " " + v[2]
	if v[3] != "" {
		name += "." + v[3]
	}
	return name
}

// tierNames names the rows of a Claude Code list whose name says only their tier ("Opus", "Opus (1M context)") by the
// model they run (what the alias resolves to, else the row's ID): "Opus 5.5", and "Opus 5.5 (1M context)"
// (assistant-models.model_1m_name) for one that runs with a 1M window. Claude Code names its tier aliases by tier, so
// the newest model of a tier did not say which it was beside its older versions. Only where the model's name
// (claudeModelName) starts with the row's tier: an alias the provider points at another kind of model keeps its own
// name. The Default row, which sends no model, and a typed ID keep theirs.
func tierNames(models []proto.AgentModel, lang i18n.Lang) {
	for i, m := range models {
		tier := tierOnlyName.FindStringSubmatch(strings.TrimSpace(m.Name))
		if tier == nil || m.ID == "default" || m.Custom {
			continue
		}
		runs := cmp.Or(m.Resolved, m.ID)
		name := claudeModelName(runs)
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(tier[1])+" ") {
			continue
		}
		if tier[2] != "" || idHas1M(m.ID) || idHas1M(runs) {
			name = Mc(lang, "model_1m_name", i18n.Args{"name": name})
		}
		models[i].Name = name
	}
}

// tierSlotDescription is how Claude Code describes a tier alias a launcher's settings point at another model ("Custom
// Opus model (1M context)", "Custom Sonnet model (claude-opus-5-5)"): the tier and what follows it.
var tierSlotDescription = lazyre.New(`(?i)^custom\s+(opus|sonnet|haiku|fable)\s+model(?:\s*\((.*)\))?$`)

// tierDescriptions says of each tier alias row Claude Code describes by its tier ("Custom Opus model (…)") what the
// alias runs instead: a Claude model's own family ("Custom Sonnet model (…)" for the Opus tier set to Sonnet), else
// nothing of a family ("Custom model (…)"). A gateway's model in the Opus tier is not Opus; it said so in every picker
// until the row was folded with the model's own (#26534). A row whose model is the tier's keeps its description.
func tierDescriptions(models []proto.AgentModel) {
	for i, m := range models {
		d := tierSlotDescription.FindStringSubmatch(strings.TrimSpace(m.Description))
		if d == nil {
			continue
		}
		runs, _ := strings.CutSuffix(strings.ToLower(cmp.Or(m.Resolved, m.ID)), "[1m]")
		if _, alias := apiTierAliasKey(runs); alias || runs == "" {
			continue // what the alias runs is not known
		}
		family, _, _ := strings.Cut(claudeModelName(runs), " ")
		if strings.EqualFold(family, d[1]) {
			continue
		}
		desc := "Custom model"
		if family != "" {
			desc = "Custom " + family + " model"
		}
		if detail := strings.TrimSpace(d[2]); detail != "" {
			desc += " (" + detail + ")"
		}
		models[i].Description = desc
	}
}

// oneRowPerModel is res's list with Claude Code's tier aliases named and described by their model (tierNames,
// tierDescriptions), folded (foldModels) and told apart (routeNames) for launcher name.
func (c *Component) oneRowPerModel(ctx context.Context, name string, res proto.LauncherModels) proto.LauncherModels {
	if res.Agent == "" || res.Agent == "claude" {
		tierNames(res.Models, c.RequestCtxLang(ctx))
		tierDescriptions(res.Models)
	}
	if len(res.Models) < 2 {
		return res
	}
	var declared []proto.ProviderModel
	concrete := false
	// A Messages API provider (kind api) is started as Claude Code too (with its address and key, as for the main
	// chat), so its /model list carries the same tier alias rows.
	if l, ok := c.ManagedNamed(ctx, name); ok && (l.Kind != "api" || MessagesAPI(l.API)) {
		declared = l.Models
		concrete = !proto.AnthropicAPI(c.effectiveBaseURL(l))
	}
	res.Models = foldModels(res.Models, concrete, declared)
	if res.Agent != "agy" { // Antigravity picks its effort variants itself (node agyEffortModel)
		res.Models = foldEffortVariants(res.Models, declared)
	}
	routeNames(res.Models, c.RequestCtxLang(ctx))
	return res
}

// foldEffortVariants is models with the ids that are a declared model at a thinking level (effortVariants over the
// provider's declared ids: the channel takes the effort as the id's suffix, as the hub judges it) folded into that
// model's one row, at the first one's place: the efforts they stand for added to its efforts, each id in its Aliases
// and its EffortModels. A model only its variants name gets a row of its own (the variant's windows, its name without
// the level). The picker then offers the model once and its efforts beside it, and a pick sends the base id and the
// effort, which the hub turns into the suffixed id (withExecTurn, withBindingTurn).
func foldEffortVariants(models []proto.AgentModel, declared []proto.ProviderModel) []proto.AgentModel {
	if len(declared) == 0 || len(models) < 2 {
		return models
	}
	ids := make([]string, len(declared))
	for i, m := range declared {
		ids[i] = m.ID
	}
	variants := effortVariants(ids)
	foldable := func(m proto.AgentModel) bool { return !m.Default && !m.Custom }
	// each base's row: its own when listed, else one made from its first variant
	rows := map[string]*proto.AgentModel{}
	for _, m := range models {
		if _, v := variants[m.ID]; !v && foldable(m) && rows[m.ID] == nil {
			row := m
			rows[m.ID] = &row
		}
	}
	grouped := false
	for _, m := range models {
		v, ok := variants[m.ID]
		if !ok || !foldable(m) {
			continue
		}
		row := rows[v.base]
		if row == nil {
			row = &proto.AgentModel{ID: v.base, Name: cmp.Or(withoutEffortName(m.Name, v.effort), v.base), Description: m.Description}
			rows[v.base] = row
		}
		if _, dup := row.EffortModels[v.effort]; dup {
			continue
		}
		if row.EffortModels == nil {
			row.EffortModels = map[string]string{}
		}
		row.EffortModels[v.effort] = m.ID
		row.Aliases = append(row.Aliases, m.ID)
		row.Efforts = proto.ProjectEfforts(append(slices.Clone(row.Efforts), v.effort), proto.EffortWords)
		if made := !slices.Contains(ids, v.base); made && row.Name == v.base {
			row.Name = cmp.Or(withoutEffortName(m.Name, v.effort), v.base) // a later variant may carry the name
		}
		grouped = true
	}
	if !grouped {
		return models
	}
	for base, row := range rows {
		if row.EffortModels != nil && row.DefaultEffort == "" && !slices.Contains(ids, base) {
			row.DefaultEffort = variantDefaultEffort(row.Efforts) // over all its efforts, once they are all known
		}
	}
	out := make([]proto.AgentModel, 0, len(models))
	placed := map[string]bool{}
	for _, m := range models {
		base := m.ID
		if v, ok := variants[m.ID]; ok && foldable(m) {
			base = v.base
		} else if !foldable(m) || rows[m.ID] == nil || rows[m.ID].EffortModels == nil {
			out = append(out, m)
			continue
		}
		if !placed[base] {
			placed[base] = true
			out = append(out, *rows[base])
		}
	}
	return out
}

// effectiveBaseURL is the gateway l's launches reach: its env's ANTHROPIC_BASE_URL over its own Base URL (the node's
// providerEnv), Anthropic's API for none.
func (c *Component) effectiveBaseURL(l StoredLauncher) string {
	base := l.LaunchBaseURL()
	if l.EnvSealed != "" {
		if env, err := c.OpenKey(l.EnvSealed); err == nil {
			if v, ok := EnvValue(env, "ANTHROPIC_BASE_URL"); ok {
				base = v
			}
		}
	}
	if base == "" {
		return "https://" + proto.AnthropicAPIHost
	}
	return base
}

// EnvValue is the last value a provider's env (one NAME=value a line, checkEnv) gives name, read as the node's envLine
// reads it: quotes dropped, a trailing " # …" comment of an unquoted value dropped.
func EnvValue(env, name string) (string, bool) {
	value, found := "", false
	for _, line := range strings.Split(env, "\n") {
		line = exportPrefix.ReplaceAllString(strings.TrimSpace(line), "")
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != name {
			continue
		}
		rest := strings.TrimLeft(v, " \t")
		switch {
		case rest != v && strings.HasPrefix(rest, "#"):
			v = "" // `A= # a note`: empty, as in a shell
		case rest != "" && (rest[0] == '"' || rest[0] == '\'') && strings.IndexByte(rest[1:], rest[0]) >= 0:
			v = rest[1 : strings.IndexByte(rest[1:], rest[0])+1]
		default:
			v = rest
			for _, sep := range []string{" #", "\t#"} {
				if i := strings.Index(v, sep); i >= 0 {
					v = v[:i]
				}
			}
		}
		value, found = strings.TrimSpace(v), true
	}
	return value, found
}
