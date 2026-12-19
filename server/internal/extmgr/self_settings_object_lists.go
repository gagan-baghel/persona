package extmgr

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func isAssistantEditableObjectList(f extension.Field) bool {
	if f.EntryList() || !f.ObjectList() || f.Secret != nil || f.ClearsSecret || proto.SecretKey(f.Name) ||
		f.MaxItems == nil || *f.MaxItems < 1 || len(f.Items.Fields) == 0 {
		return false
	}
	for _, sub := range f.Items.Fields {
		if sub.Name == "_id" || sub.Secret != nil || sub.ClearsSecret || proto.SecretKey(sub.Name) {
			return false
		}
		switch sub.Type {
		case "string", "boolean", "integer", "number":
		default:
			return false
		}
	}
	return true
}

func assistantPreservedListFields(fields []extension.Field) map[string]bool {
	hidden := map[string]bool{}
	for _, f := range fields {
		if f.EntryList() || f.ObjectList() && !isAssistantEditableObjectList(f) {
			hidden[f.Name] = true
		}
	}
	return hidden
}

func normalizeSavedConfig(s *extension.Schema, raw json.RawMessage) (map[string]json.RawMessage, error) {
	normalized, _, err := s.NormalizeKVStringLists(raw)
	// Migration diagnostics can contain the original contents of a hidden row.
	if err != nil {
		return nil, errors.New("could not read saved extension settings")
	}
	saved := savedSettings(normalized)
	// A schema downgrade must not expose undeclared columns from an older row.
	if s != nil {
		for _, f := range s.Fields {
			if !isAssistantEditableObjectList(f) || saved[f.Name] == nil {
				continue
			}
			part, _ := json.Marshal(map[string]json.RawMessage{f.Name: saved[f.Name]})
			if s.CheckPartial(part) != nil {
				return nil, errors.New("could not read saved extension list")
			}
		}
	}
	return saved, nil
}

type settingsRow map[string]json.RawMessage

func listRows(f extension.Field, v json.RawMessage) []settingsRow {
	if len(v) == 0 || isJSONNull(v) {
		v = f.Default
	}
	var rows []settingsRow
	_ = json.Unmarshal(v, &rows)
	return rows
}

func listState(l i18n.Lang, f extension.Field, v json.RawMessage, n int) string {
	if len(v) == 0 || isJSONNull(v) {
		if f.Default == nil {
			return settings.DiffLabel(l, "unspecified")
		}
		return i18n.T(l, "hub-self_settings_extensions.list_default", i18n.Args{"count": n})
	}
	if n == 0 {
		return i18n.T(l, "hub-self_settings_extensions.list_empty")
	}
	return i18n.T(l, "hub-self_settings_extensions.list_count", i18n.Args{"count": n})
}

// A string identifies rows only when it is present and unique on both sides.
func listKey(f extension.Field, b, a []settingsRow) string {
	name := ""
	for _, sub := range f.Items.Fields {
		if sub.Type == "string" {
			if sub.Required {
				name = sub.Name
				break
			}
			if name == "" {
				name = sub.Name
			}
		}
	}
	for _, rows := range [][]settingsRow{b, a} {
		seen := map[string]bool{}
		for _, row := range rows {
			var key string
			if json.Unmarshal(row[name], &key) != nil || key == "" || seen[key] {
				return ""
			}
			seen[key] = true
		}
	}
	return name
}

func (h *Manager) rowText(l i18n.Lang, f extension.Field, row, compare settingsRow) string {
	var parts []string
	for _, sub := range f.Items.Fields {
		v := row[sub.Name]
		if compare != nil && sameValue(v, compare[sub.Name]) {
			continue
		}
		if compare == nil && (len(v) == 0 || isJSONNull(v) || string(v) == `""`) {
			continue
		}
		value := settings.DiffDefault(l, h.fieldValueText(l, sub, v))
		parts = append(parts, cmp.Or(sub.Title, sub.Name)+"="+oneLine(value))
	}
	return settings.DiffDefault(l, strings.Join(parts, " · "))
}

type listReview struct {
	fields  []settings.CardDiffField
	summary []string
}

func (h *Manager) reviewList(l i18n.Lang, f extension.Field, label string, was, now json.RawMessage) listReview {
	b, a := listRows(f, was), listRows(f, now)
	key := listKey(f, b, a)
	identity := func(row settingsRow) string {
		if key == "" {
			raw, _ := json.Marshal(row)
			return string(raw)
		}
		var s string
		_ = json.Unmarshal(row[key], &s)
		return s
	}
	display := func(row settingsRow) string {
		if key == "" {
			return h.rowText(l, f, row, nil)
		}
		return oneLine(identity(row))
	}
	before, after := listState(l, f, was, len(b)), listState(l, f, now, len(a))
	r := listReview{summary: []string{changeSummary(l, label, before, after)}}
	if before != after {
		r.fields = append(r.fields, settings.DiffField(label, before, after))
	}
	changes := 0
	add := func(mark string, field settings.CardDiffField) {
		r.fields = append(r.fields, field)
		changes++
		if changes <= 6 {
			line := mark + " " + field.Label + " · " + field.Before
			if field.After != nil {
				line += " → " + *field.After
			}
			r.summary = append(r.summary, clip(oneLine(line), 160))
		}
	}
	// Consume each match once so duplicate rows keep their multiplicity.
	positions := map[string][]int{}
	for i, row := range b {
		id := identity(row)
		positions[id] = append(positions[id], i)
	}
	used := make([]bool, len(b))
	var oldOrder, newOrder []string
	for _, row := range a {
		id := identity(row)
		matches := positions[id]
		if len(matches) == 0 {
			add("+", settings.CardDiffField{Label: settings.DiffLabel(l, "added") + " · " + display(row), Before: h.rowText(l, f, row, nil)})
			continue
		}
		i := matches[0]
		positions[id] = matches[1:]
		used[i] = true
		newOrder = append(newOrder, display(row))
		old := b[i]
		x, y := h.rowText(l, f, old, row), h.rowText(l, f, row, old)
		if x != y {
			add("~", settings.DiffField(display(row), x, y))
		}
	}
	for i, row := range b {
		if used[i] {
			oldOrder = append(oldOrder, display(row))
			continue
		}
		add("-", settings.CardDiffField{Label: settings.DiffLabel(l, "removed") + " · " + display(row), Before: h.rowText(l, f, row, nil)})
	}
	if !slices.Equal(oldOrder, newOrder) {
		add("~", settings.DiffField(settings.DiffLabel(l, "order"), strings.Join(oldOrder, " → "), strings.Join(newOrder, " → ")))
	}
	if changes > 6 {
		r.summary = append(r.summary, i18n.T(l, "hub-self_settings_extensions.list_more", i18n.Args{"count": changes - 6}))
	}
	if len(r.fields) == 0 {
		r.fields = append(r.fields, settings.DiffField(label, before, after))
	}
	return r
}

func objectListKind(f extension.Field) string {
	kind := "a list of objects (maxItems " + strconv.Itoa(*f.MaxItems)
	if f.MinItems != nil {
		kind += ", minItems " + strconv.Itoa(*f.MinItems)
	}
	if f.UniqueItems {
		kind += ", uniqueItems true"
	}
	return kind + "; set replaces the whole list, [] clears it even when defaulted, null restores the default)"
}

// Keep a structured excerpt if verbose row titles or values exceed the card budget.
// The full proposal is hashed separately and the transport marks this excerpt truncated.
func compactListDiff(diff *settings.CardDiff) *settings.CardDiff {
	out := *diff
	out.Groups = nil
	remaining := maxSettingPreviewBytes / 2
	for _, g := range diff.Groups {
		group := settings.CardDiffGroup{Title: clip(g.Title, 120), Note: clip(g.Note, 240)}
		header, _ := json.Marshal(group)
		remaining -= len(header) + 2
		for _, field := range g.Fields {
			row := settings.CardDiffField{Label: clip(field.Label, 120), Before: clip(field.Before, 240)}
			if field.After != nil {
				v := clip(*field.After, 240)
				row.After = &v
			}
			raw, _ := json.Marshal(row)
			remaining -= len(raw) + 1
			if remaining < 0 {
				break
			}
			group.Fields = append(group.Fields, row)
		}
		if len(group.Fields) > 0 {
			out.Groups = append(out.Groups, group)
		}
		if remaining < 0 {
			break
		}
	}
	return &out
}
