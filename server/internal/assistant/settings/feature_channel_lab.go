package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// FeatureChannelKey is the settings tool's key for the assistant's feature channel.
const FeatureChannelKey = "features.channel"

// toolChannels is the channels the settings tool may set, oldest first (docs/architecture/feature-channels.md, "Where
// people choose"): dev is chosen in Labs, on a device where Developing Persona is on.
func toolChannels() []string { return []string{"stable", "beta"} }

// movesBack says whether moving from channel from to channel to (wire names; anything else is stable, as the
// manager reads it) goes to an older channel, which turns features off and none on.
func movesBack(from, to string) bool {
	rank := func(c string) int { return max(0, slices.Index([]string{"stable", "beta", "dev"}, c)) }
	return rank(to) < rank(from)
}

// Channel builds features.channel (docs/architecture/feature-channels.md, "Where people choose"): the channel in
// effect, which set moves to "stable" or "beta" (dev is chosen in Labs). labs reaches the owner's Labs choices, view
// what the manager decides on its channel (featurechanneladapt.Record.ChannelView) and move the change itself
// (Record.MoveToChannel); health says whether the manager runs the Health module. Moving to an older channel only turns
// features off, so it follows the Tier 1 rule; a newer one always asks, its card naming the features it turns on.
func (c LabCatalog[P, C]) Channel(labs func(*P) *assistantwire.UILabs, view func(P, assistantwire.UILabs, bool) assistantwire.FeatureChannels,
	move func(*P, assistantwire.UILabs, string), health func() bool) Lab[P, C] {
	title := labSettingTitle(FeatureChannelKey)
	offered := `"` + strings.Join(toolChannels(), `" or "`) + `"`
	now := func(v P) assistantwire.FeatureChannels { return view(v, *labs(&v), health()) }
	current := func(v P) json.RawMessage { return SettingJSON(now(v).FeatureChannel) }
	info := func(v P) string {
		return fmt.Sprintf("Current: %s. Set with %s; In development is chosen in Labs. Moving to an older channel is "+
			"Tier 1 and reversible; a newer one always asks.", current(v), offered)
	}
	return Lab[P, C]{
		spec: assistantwire.Setting{Key: FeatureChannelKey, Category: "labs", Title: title(i18n.Default),
			About: "How early this assistant turns on new features. Set with " + offered, Actions: []string{"get", "set"}},
		title:        title,
		catalogValue: info,
		get: func(ctx context.Context) (string, error) {
			v, ok := c.read(ctx)
			if !ok {
				return "", c.unread
			}
			return info(v), nil
		},
		set: func(ctx context.Context, raw json.RawMessage) (C, error) {
			var next string
			if err := json.Unmarshal(raw, &next); err != nil || !slices.Contains(toolChannels(), next) {
				var zero C
				return zero, fmt.Errorf("value must be %s; In development is chosen in Labs, on a device where Developing Persona is on", offered)
			}
			v, ok := c.saved(ctx)
			if !ok {
				var zero C
				return zero, c.unread
			}
			before := now(v)
			change := newLabChange(FeatureChannelKey, current, v, next, func(p *P) { move(p, *labs(p), next) },
				before.FeatureChannel, next, movesBack(before.FeatureChannel, next), title)
			change.label = channelLabel
			change.note = channelNote(before, next)
			return c.prepare(change)
		},
	}
}

// channelLabel names a channel on the card.
func channelLabel(l i18n.Lang, value any) string {
	return i18n.T(l, "assistant-settings_tool.features_channel_"+fmt.Sprint(value))
}

// channelNote is the card's line naming what moving from the decisions in now to channel next turns on and off, a
// feature that makes model calls marked as such.
func channelNote(now assistantwire.FeatureChannels, next string) func(i18n.Lang) string {
	change := now.FeatureChannelChanges[next]
	model := map[string]bool{}
	for _, d := range now.Features {
		model[d.Feature] = d.Cost == "model"
	}
	return func(l i18n.Lang) string {
		names := func(ids []string) string {
			out := make([]string, 0, len(ids))
			for _, id := range ids {
				name := i18n.T(l, "assistant-settings_tool.labs."+id)
				if model[id] {
					name = i18n.T(l, "assistant-settings_tool.features_channel_uses_model", i18n.Args{"feature": name})
				}
				out = append(out, name)
			}
			return strings.Join(out, i18n.T(l, "assistant-settings_tool.features_channel_separator"))
		}
		var lines []string
		if len(change.On) > 0 {
			lines = append(lines, i18n.T(l, "assistant-settings_tool.features_channel_turns_on", i18n.Args{"features": names(change.On)}))
		}
		if len(change.Off) > 0 {
			lines = append(lines, i18n.T(l, "assistant-settings_tool.features_channel_turns_off", i18n.Args{"features": names(change.Off)}))
		}
		return strings.Join(lines, "\n")
	}
}
