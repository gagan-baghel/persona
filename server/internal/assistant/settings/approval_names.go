package settings

import (
	"github.com/nwverse/persona/server/internal/i18n"
	"slices"
	"strconv"
	"strings"
)

// Disambiguate repeated display names and use short IDs when a name is unavailable.
func DisambiguateApprovalNames(names map[string]string) {
	counts := make(map[string]int, len(names))
	for id, name := range names {
		if name == "" || name == id {
			name = ShortApprovalID(id)
			names[id] = name
		}
		counts[name]++
	}
	for id, name := range names {
		if counts[name] > 1 && name != ShortApprovalID(id) {
			names[id] = name + " (" + ShortApprovalID(id) + ")"
		}
	}
}

func DirectionApprovalGroup(l i18n.Lang, before, after []string, names map[string]string) CardDiffGroup {
	group := CardDiffGroup{Title: i18n.T(l, "assistant-settings_tool.title_leaders")}
	var keptBefore, keptAfter []string
	seen := make(map[string]bool, len(before))
	for _, id := range before {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if slices.Contains(after, id) {
			keptBefore = append(keptBefore, id)
		} else {
			group.Fields = append(group.Fields, CardDiffField{Label: DiffLabel(l, "removed"), Before: names[id]})
			group.Note = DiffLabel(l, "direction_removal_note")
		}
	}
	for index, id := range after {
		if slices.Contains(before, id) {
			keptAfter = append(keptAfter, id)
		} else {
			name := i18n.T(l, "assistant-settings_diff.direction_position", i18n.Args{"name": names[id], "position": strconv.Itoa(index + 1)})
			group.Fields = append(group.Fields, CardDiffField{Label: DiffLabel(l, "added"), Before: name})
		}
	}
	// Insertions and removals can shift indexes without changing the order of the remaining directions.
	if !slices.Equal(keptBefore, keptAfter) {
		start, end := 0, len(keptBefore)
		for keptBefore[start] == keptAfter[start] {
			start++
		}
		for keptBefore[end-1] == keptAfter[end-1] {
			end--
		}
		show := func(ids []string) string {
			labels := make([]string, 0, len(ids))
			for _, id := range ids {
				labels = append(labels, names[id])
			}
			return strings.Join(labels, " · ")
		}
		group.Fields = append(group.Fields, DiffField(DiffLabel(l, "direction_order"), show(keptBefore[start:end]), show(keptAfter[start:end])))
	}
	if len(group.Fields) == 0 {
		group.Note = DiffLabel(l, "directions_order_unchanged")
	}
	return group
}
