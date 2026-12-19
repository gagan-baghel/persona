// Package settingscatalog matches and summarizes the metadata each settings owner publishes.
//
//persona:layer library
package settingscatalog

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// MaxEntries is the most entries one owner sends per list request.
const MaxEntries = 24

// Filter matches the full metadata before clipping it for discovery. Owners can name a category explicitly
// or use the namespace they already own in the catalog. Search matches each word against the key, category, title or help.
// Entries arrive in the owner's stable catalog order.
func Filter(filter assistantwire.SettingsFilter, entries iter.Seq[assistantwire.Setting]) assistantwire.SettingsCatalog {
	out := assistantwire.SettingsCatalog{Settings: []assistantwire.Setting{}}
	categories := map[string]struct{}{}
	category := strings.TrimSpace(filter.Category)
	words := strings.Fields(strings.ToLower(filter.Query))
	for entry := range entries {
		namespace, _, _ := strings.Cut(entry.Key, ".")
		entry.Category = cmp.Or(entry.Category, namespace)
		if category != "" && !strings.EqualFold(category, entry.Category) {
			continue
		}
		if len(words) > 0 {
			text := strings.ToLower(entry.Key + " " + entry.Category + " " + entry.Title + " " + entry.About)
			if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
				continue
			}
		}
		categories[entry.Category] = struct{}{}
		if len(out.Settings) == MaxEntries {
			out.Truncated = true
			continue
		}
		entry.Title = textfmt.Clip(textfmt.OneLine(entry.Title), 64)
		entry.About = textfmt.Clip(textfmt.OneLine(entry.About), 100)
		entry.Value = textfmt.Clip(textfmt.OneLine(entry.Value), 160)
		out.Settings = append(out.Settings, entry)
	}
	out.Categories = slices.Sorted(maps.Keys(categories))
	out.Categories = out.Categories[:min(len(out.Categories), MaxEntries)]
	return out
}
