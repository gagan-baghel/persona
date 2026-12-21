package models

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A channel's runtime settings and model edits (docs/assistant/execution-spec.md "Runtime settings" and "Model
// discovery"). The launch settings of each runtime a channel runs (Claude Code's default model and thinking level,
// its tiers, small and subagent models, context and compact windows, extra arguments) live on the alias name of that
// runtime's slot, so the alias every computer reads starts the runtime with them. A save names the slots and the
// fields it changes; one left out keeps what is stored, so an older client and a launcher folded in lose nothing.

// maxRuntimeArgs bounds one slot's extra arguments, and maxRuntimeArgLen one argument.
const (
	maxRuntimeArgs   = 32
	maxRuntimeArgLen = 512
)

// maxModelEffortLen bounds one thinking level a save gives a model, as a discovery does.
const maxModelEffortLen = 32

// runtimeSettingsOf is run r's launch settings as a view names them: every field that is set, none that is not.
func runtimeSettingsOf(r ChannelRun) proto.ChannelRuntimeSettings {
	str := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	num := func(v int) *int {
		if v == 0 {
			return nil
		}
		return &v
	}
	flag := func(v bool) proto.OptionalBool {
		if v {
			return proto.BoolTrue
		}
		return proto.BoolUnset
	}
	s := proto.ChannelRuntimeSettings{Runtime: r.Runtime, API: r.API, Alias: r.Name, Model: str(r.Model),
		Effort: str(r.Effort), SmallModel: str(r.SmallModel), SubagentModel: str(r.SubagentModel),
		SubagentForce: flag(r.SubagentForce), OpusModel: str(r.OpusModel), SonnetModel: str(r.SonnetModel),
		HaikuModel: str(r.HaikuModel), FableModel: str(r.FableModel), CompactWindow: num(r.CompactWindow),
		MaxContext: num(r.MaxContext), DisableOneMillionSuffix: flag(r.DisableOneMillionSuffix)}
	if len(r.Args) > 0 {
		args := slices.Clone(r.Args)
		s.Args = &args
	}
	return s
}

// trimRuntimeSettings is in with the spaces around its words removed, empty arguments dropped and the read-only
// alias name cleared.
func trimRuntimeSettings(in []proto.ChannelRuntimeSettings) []proto.ChannelRuntimeSettings {
	if in == nil {
		return nil
	}
	trim := func(p *string) *string {
		if p == nil {
			return nil
		}
		v := strings.TrimSpace(*p)
		return &v
	}
	out := slices.Clone(in)
	for i := range out {
		s := &out[i]
		s.Runtime, s.API, s.Alias = strings.TrimSpace(s.Runtime), strings.TrimSpace(s.API), ""
		s.Model, s.Effort, s.SmallModel, s.SubagentModel = trim(s.Model), trim(s.Effort), trim(s.SmallModel), trim(s.SubagentModel)
		s.OpusModel, s.SonnetModel, s.HaikuModel, s.FableModel = trim(s.OpusModel), trim(s.SonnetModel), trim(s.HaikuModel), trim(s.FableModel)
		if s.Args != nil {
			args := []string{}
			for _, a := range *s.Args {
				if a = strings.TrimSpace(a); a != "" {
					args = append(args, a)
				}
			}
			s.Args = &args
		}
	}
	return out
}

// applyRuntimeSettings writes the runtime settings a save names into the alias names of their slots: each must be a
// runtime or direct API c runs, named once, and of each only the fields given change.
func (c *StoredChannel) applyRuntimeSettings(in []proto.ChannelRuntimeSettings, caps map[string]proto.RuntimeCapability) error {
	if len(in) == 0 {
		return nil
	}
	bad := i18n.Err("assistant-execution.err_channel_field", i18n.Args{"channel": c.Name, "field": "runtime_settings"})
	if len(in) > maxChannelAliasNames {
		return bad
	}
	runs := c.Runs(caps)
	var done []ChannelAliasName
	for _, s := range in {
		slot := ChannelAliasName{Runtime: s.Runtime, API: s.API}
		if (s.Runtime == "") == (s.API == "") || slices.ContainsFunc(done, slot.sameSlot) {
			return bad
		}
		i := slices.IndexFunc(runs, func(r ChannelRun) bool { return r.sameSlot(slot) })
		if i < 0 {
			return i18n.Err("assistant-execution.err_channel_runtime_unknown", i18n.Args{"channel": cmp.Or(c.DisplayName, c.Name),
				"runtime": cmp.Or(s.Runtime, s.API)})
		}
		n := runs[i].ChannelAliasName
		if err := applyRuntimeSetting(&n, s, caps[s.Runtime], bad); err != nil {
			return err
		}
		c.setAliasName(n)
		done = append(done, slot)
	}
	return nil
}

// applyRuntimeSetting writes the fields s gives into n. A value that changes is checked as a launcher's own is
// (models_launchers_save.go): a model id, a thinking level of the runtime's (rc), a window of 0 or more, at most
// maxRuntimeArgs arguments that each start with "-". A value sent back as stored passes as it is, so saving what a
// folded launcher or an older client's binding left is never refused for it. A direct API takes no launch
// arguments, small or subagent model.
func applyRuntimeSetting(n *ChannelAliasName, s proto.ChannelRuntimeSettings, rc proto.RuntimeCapability, bad error) error {
	for _, f := range []struct {
		dst *string
		v   *string
	}{{&n.Model, s.Model}, {&n.SmallModel, s.SmallModel}, {&n.SubagentModel, s.SubagentModel}, {&n.OpusModel, s.OpusModel},
		{&n.SonnetModel, s.SonnetModel}, {&n.HaikuModel, s.HaikuModel}, {&n.FableModel, s.FableModel}} {
		if f.v == nil || *f.v == *f.dst {
			continue
		}
		if err := CheckModelID(*f.v); err != nil {
			return err
		}
		*f.dst = *f.v
	}
	if s.Effort != nil && *s.Effort != n.Effort {
		levels := rc.Efforts
		if len(levels) == 0 {
			levels = proto.EffortWords
		}
		if *s.Effort != "" && !slices.Contains(levels, *s.Effort) {
			return i18n.Err("assistant-models_launchers.err_effort_default", i18n.Args{"effort": strconv.Quote(*s.Effort),
				"levels": strings.Join(levels, " / ")})
		}
		n.Effort = *s.Effort
	}
	for _, f := range []struct {
		dst *int
		v   *int
		key string
	}{{&n.CompactWindow, s.CompactWindow, "err_compact_window_negative"}, {&n.MaxContext, s.MaxContext, "err_max_context_negative"}} {
		if f.v == nil || *f.v == *f.dst {
			continue
		}
		if *f.v < 0 {
			return i18n.Err("assistant-models_launchers." + f.key)
		}
		*f.dst = *f.v
	}
	if s.SubagentForce != proto.BoolUnset {
		n.SubagentForce = s.SubagentForce == proto.BoolTrue
	}
	if s.DisableOneMillionSuffix != proto.BoolUnset {
		n.DisableOneMillionSuffix = s.DisableOneMillionSuffix == proto.BoolTrue
	}
	if s.Args != nil && !slices.Equal(*s.Args, n.Args) {
		if len(*s.Args) > maxRuntimeArgs {
			return bad
		}
		for _, a := range *s.Args {
			if !strings.HasPrefix(a, "-") {
				return i18n.Err("assistant-models_launchers.err_arg_dash", i18n.Args{"arg": strconv.Quote(a)})
			}
			if len(a) > maxRuntimeArgLen {
				return bad
			}
		}
		n.Args = nil
		if len(*s.Args) > 0 {
			n.Args = slices.Clone(*s.Args)
		}
	}
	if n.API != "" && (len(n.Args) > 0 || n.SmallModel != "" || n.SubagentModel != "") {
		return i18n.Err("assistant-models_launchers.err_api_launch_fields")
	}
	return nil
}

// checkModelEdits checks the models a save adds or changes against stored, the channel's models as kept (none for a
// new channel), within the bounds a model discovery keeps: a context window and an output limit of 0 or more, and at
// most discoveryMaxEfforts thinking levels of at most maxModelEffortLen bytes, each once and none empty. A field sent
// back as stored passes as it is, so a save of what a discovery or an extension wrote is never refused for it. A
// default level outside the levels is left as before: a runtime reads the levels first (proto.ProjectEfforts).
func checkModelEdits(channel string, in, stored []proto.ChannelModel) error {
	for _, m := range in {
		var was proto.ChannelModel
		known := false
		if i := slices.IndexFunc(stored, func(o proto.ChannelModel) bool { return o.Canonical == m.Canonical }); i >= 0 {
			was, known = stored[i], true
		}
		id := m.Canonical
		if (!known || m.ContextWindow != was.ContextWindow) && m.ContextWindow < 0 {
			return i18n.Err("assistant-models_launchers.err_model_context_negative", i18n.Args{"model": id})
		}
		if (!known || m.MaxOutputTokens != was.MaxOutputTokens) && m.MaxOutputTokens < 0 {
			return i18n.Err("assistant-models_launchers.err_model_output_negative", i18n.Args{"model": id})
		}
		if known && slices.Equal(m.Efforts, was.Efforts) {
			continue
		}
		if len(m.Efforts) > discoveryMaxEfforts {
			return i18n.Err("assistant-execution.err_channel_field", i18n.Args{"channel": channel, "field": "models"})
		}
		for j, e := range m.Efforts {
			switch {
			case strings.TrimSpace(e) == "":
				return i18n.Err("assistant-models_launchers.err_model_effort_empty", i18n.Args{"model": id})
			case len(e) > maxModelEffortLen || e != strings.TrimSpace(e):
				return i18n.Err("assistant-models_launchers.err_effort_model", i18n.Args{"model": id, "effort": strconv.Quote(e),
					"levels": strings.Join(proto.EffortWords, " / ")})
			case slices.Contains(m.Efforts[:j], e):
				return i18n.Err("assistant-execution.err_channel_field", i18n.Args{"channel": channel, "field": "models"})
			}
		}
	}
	return nil
}

// removedByOwner is the discovered models of old the owner has taken out once this save keeps models: the ones old
// already counted, unless models offers one again, and the discovered ones (in old's upstream snapshot) models leaves
// out. A save that sends no model list (nil, an older client's or one that clears it) adds none.
func removedByOwner(old StoredChannel, models []proto.ChannelModel) []string {
	sent := map[string]bool{}
	for _, m := range models {
		sent[m.Canonical] = true
	}
	var out []string
	for _, id := range old.DiscoveryRemoved {
		if !sent[id] && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if models == nil {
		return out
	}
	discovered := map[string]bool{}
	for _, m := range old.DiscoveredModels {
		discovered[m.Canonical] = true
	}
	for _, m := range old.Models {
		if discovered[m.Canonical] && !sent[m.Canonical] && !slices.Contains(out, m.Canonical) {
			out = append(out, m.Canonical)
		}
	}
	return out
}

// ownerRemoved is c's removed models that listed (what the upstream lists now) still has, in c's order, and as a
// set: one the upstream no longer lists is forgotten, so it is new again if it comes back.
func (c StoredChannel) ownerRemoved(listed []proto.ChannelModel) ([]string, map[string]bool) {
	if len(c.DiscoveryRemoved) == 0 {
		return nil, map[string]bool{}
	}
	upstream := map[string]bool{}
	for _, m := range listed {
		upstream[m.Canonical] = true
	}
	var keep []string
	set := map[string]bool{}
	for _, id := range c.DiscoveryRemoved {
		if upstream[id] && !set[id] {
			keep = append(keep, id)
			set[id] = true
		}
	}
	return keep, set
}

// withoutRemoved is models without the ones in removed.
func withoutRemoved(models []proto.ChannelModel, removed map[string]bool) []proto.ChannelModel {
	if len(removed) == 0 {
		return models
	}
	return slices.DeleteFunc(slices.Clone(models), func(m proto.ChannelModel) bool { return removed[m.Canonical] })
}

// removedModels are the discovered models the owner took out of c's list, as the upstream last listed them, for
// Settings to offer back.
func (c StoredChannel) removedModels() []proto.ChannelModel {
	var out []proto.ChannelModel
	for _, id := range c.DiscoveryRemoved {
		if slices.ContainsFunc(c.Models, func(m proto.ChannelModel) bool { return m.Canonical == id }) {
			continue
		}
		if i := slices.IndexFunc(c.DiscoveredModels, func(m proto.ChannelModel) bool { return m.Canonical == id }); i >= 0 {
			out = append(out, c.DiscoveredModels[i])
		} else {
			out = append(out, proto.ChannelModel{Canonical: id})
		}
	}
	return out
}
