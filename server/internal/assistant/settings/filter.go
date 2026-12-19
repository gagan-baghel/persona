package settings

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/settingscatalog"
)

const (
	listOwnerTimeout = 2 * time.Second
	maxListBytes     = 8 * 1024
	maxCategoryBytes = 512
	listLocale       = "assistant-settings_tool."
)

func listFilteredSettings(ctx context.Context, h toolHost, filter assistantwire.SettingsFilter) proto.ToolResult {
	manager := settingscatalog.Filter(filter, h.ManagerSettings(ctx))
	extCtx, cancel := context.WithTimeout(ctx, listOwnerTimeout)
	ext, extErr := h.ListExtensionSettings(extCtx, filter)
	cancel()
	hubCtx, cancel := context.WithTimeout(ctx, listOwnerTimeout)
	var hub assistantwire.SettingsCatalog
	hubErr := h.AppCall(hubCtx, assistantwire.AppSettings, assistantwire.SettingsListFiltered, filter, &hub)
	cancel()
	if err := ctx.Err(); err != nil {
		return proto.TextResult(err.Error(), true)
	}
	l := h.Lang(ctx)
	var notices string
	if hubErr != nil {
		h.Logf("settings list: hub: %v", hubErr)
		notices += "\n" + i18n.T(l, listLocale+"list_hub_unavailable")
		hub = assistantwire.SettingsCatalog{}
	}
	// The hub sends its own settings as they are: they are matched and trimmed here, as the manager's are (#23437).
	hub = settingscatalog.Filter(filter, slices.Values(hub.Settings))
	if extErr != nil {
		h.Logf("settings list: extensions: %v", extErr)
		notices += "\n" + i18n.T(l, listLocale+"list_extensions_unavailable")
		ext = assistantwire.SettingsCatalog{}
	}
	if len(manager.Settings)+len(hub.Settings)+len(ext.Settings) == 0 {
		return proto.TextResult(i18n.T(l, listLocale+"list_no_matches")+notices, false)
	}
	return proto.TextResult(formatCatalog(l, notices, manager, hub, ext), false)
}

func formatCatalog(l i18n.Lang, notices string, catalogs ...assistantwire.SettingsCatalog) string {
	var all []assistantwire.Setting
	categories := map[string]struct{}{}
	truncated := false
	for _, catalog := range catalogs {
		all = append(all, catalog.Settings...)
		truncated = truncated || catalog.Truncated
		for _, category := range catalog.Categories {
			categories[category] = struct{}{}
		}
	}
	// Reserve room for the truncation and owner status messages before writing any rows.
	more := "\n" + i18n.T(l, listLocale+"list_truncated")
	budget := maxListBytes - len(more) - len(notices)
	var b strings.Builder
	b.WriteString(i18n.T(l, listLocale+"list_summary") + "\n")
	if len(categories) > 0 {
		b.WriteString(i18n.T(l, listLocale+"list_categories"))
		max := b.Len() + maxCategoryBytes
		sep := " "
		for _, category := range slices.Sorted(maps.Keys(categories)) {
			if b.Len()+len(sep)+len(category) > max {
				truncated = true
				break
			}
			b.WriteString(sep + category)
			sep = ", "
		}
		b.WriteByte('\n')
	}
	slices.SortStableFunc(all, func(a, b assistantwire.Setting) int { return strings.Compare(a.Key, b.Key) })
	for i, st := range all {
		line := fmt.Sprintf("- %s [%s] (%s): %s [%s]", st.Key, st.Category, st.Title, st.About, strings.Join(st.Actions, ", "))
		if st.Value != "" {
			line += " " + st.Value
		}
		if i == settingscatalog.MaxEntries || b.Len()+len(line)+1 > budget {
			truncated = true
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if truncated {
		b.WriteString(more)
	}
	b.WriteString(notices)
	return b.String()
}
