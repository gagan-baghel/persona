package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	objectListMost       = 64
	objectListFieldsMost = 16
)

// kvListMigration (x-from-kv) describes how a legacy array of "<head>=<k1>=<v1>,<k2>=<v2>" strings upgrades into a
// plain object list and converts back on rollback.
type kvListMigration struct {
	// head is the string property in items.properties receiving the prefix before the first "=".
	head string
	// bare is an optional string property receiving a comma-separated token that omits "=" (e.g. "/ai=main" -> target).
	bare string
	// aliases maps legacy option keys (e.g. "machine_id", "cwd") to string properties in items.properties.
	aliases map[string]string
	// ignore lists legacy key -> expected value pairs (matched case-insensitively) that are redundant in the object
	// schema and safely dropped on upgrade (also matched against bare tokens when key has no "=").
	ignore map[string]string
}

func parseKVListMigration(raw json.RawMessage) (*kvListMigration, error) {
	var wire struct {
		Head    string            `json:"head"`
		Bare    string            `json:"bare,omitempty"`
		Aliases map[string]string `json:"aliases,omitempty"`
		Ignore  map[string]string `json:"ignore,omitempty"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	return &kvListMigration{head: wire.Head, bare: wire.Bare, aliases: wire.Aliases, ignore: wire.Ignore}, nil
}

// ObjectList reports whether f is a top-level array of plain flat objects (without x-secret or host-minted _id).
func (f Field) ObjectList() bool {
	return f.Type == "array" && f.Items != nil && f.Items.Type == "object" && !f.Items.Entry
}

// ObjectListFields returns the top-level plain object-list fields in manifest order.
func (s *Schema) ObjectListFields() []Field {
	if s == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(s.Fields), func(f Field) bool { return !f.ObjectList() })
}

func validateObjectList(f Field) error {
	if !f.ObjectList() {
		if f.fromKV != nil {
			return errors.New("x-from-kv: only on a top-level plain object list")
		}
		return nil
	}
	if f.MaxItems == nil || *f.MaxItems < 1 || *f.MaxItems > objectListMost {
		return fmt.Errorf("maxItems: required, from 1 to %d", objectListMost)
	}
	if f.MinItems != nil && *f.MinItems > *f.MaxItems {
		return errors.New("minItems: no more than maxItems")
	}
	if f.Items.Default != nil {
		return errors.New("default: object-list items have no defaults")
	}
	if len(f.Items.Fields) == 0 || len(f.Items.Fields) > objectListFieldsMost {
		return fmt.Errorf("items.properties: from 1 to %d fields", objectListFieldsMost)
	}
	byName := make(map[string]Field, len(f.Items.Fields))
	for _, sub := range f.Items.Fields {
		if sub.Name == entryIDField {
			return errors.New("items.properties._id: reserved")
		}
		if sub.Type == "object" || sub.Type == "array" {
			return errors.New("items.properties: scalar fields only")
		}
		if sub.Secret != nil || sub.From != nil || sub.fromKV != nil {
			return fmt.Errorf("items.properties.%s: list annotations belong on the list", sub.Name)
		}
		byName[sub.Name] = sub
	}
	if f.fromKV != nil {
		if err := validateKVListMigration(f.fromKV, byName); err != nil {
			return err
		}
	}
	return nil
}

func validateKVListMigration(kv *kvListMigration, byName map[string]Field) error {
	head, ok := byName[kv.head]
	if kv.head == "" || !ok || head.Type != "string" {
		return fmt.Errorf("x-from-kv.head: %q must name a string field in items.properties", kv.head)
	}
	if kv.bare != "" {
		bare, ok := byName[kv.bare]
		if !ok || bare.Type != "string" || kv.bare == kv.head {
			return fmt.Errorf("x-from-kv.bare: %q must name a non-head string field in items.properties", kv.bare)
		}
	}
	for alias, target := range kv.aliases {
		a := strings.ToLower(strings.TrimSpace(alias))
		if a == "" || a != alias {
			return fmt.Errorf("x-from-kv.aliases: key %q must be non-empty lowercase", alias)
		}
		if _, exists := byName[a]; exists {
			return fmt.Errorf("x-from-kv.aliases: %q collides with an item property", alias)
		}
		sub, ok := byName[target]
		if !ok || sub.Type != "string" || target == kv.head {
			return fmt.Errorf("x-from-kv.aliases.%s: %q must name a non-head string field in items.properties", alias, target)
		}
	}
	for k, v := range kv.ignore {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" || key != k || strings.TrimSpace(v) == "" {
			return fmt.Errorf("x-from-kv.ignore: %q must map a lowercase key to a non-empty value", k)
		}
		if _, exists := byName[key]; exists {
			return fmt.Errorf("x-from-kv.ignore: %q collides with an item property", k)
		}
		if _, exists := kv.aliases[key]; exists {
			return fmt.Errorf("x-from-kv.ignore: %q collides with an alias", k)
		}
	}
	return nil
}

// NormalizeKVStringLists upgrades any saved legacy string-array values on plain object-list fields declaring x-from-kv
// into structured object arrays. Empty arrays, absent fields, and already-migrated object arrays are returned unchanged.
func (s *Schema) NormalizeKVStringLists(raw json.RawMessage) (json.RawMessage, bool, error) {
	if s == nil {
		return compactConfig(raw), false, nil
	}
	var lists []Field
	for _, f := range s.ObjectListFields() {
		if f.fromKV != nil {
			lists = append(lists, f)
		}
	}
	config := compactConfig(raw)
	if len(lists) == 0 {
		return config, false, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(config, &values); err != nil || values == nil {
		return config, false, nil
	}
	changed := false
	for _, f := range lists {
		cur, ok := values[f.Name]
		if !ok || isJSONNull(cur) {
			continue
		}
		converted, didChange, err := convertKVStringsToObjects(f, cur)
		if err != nil {
			return nil, false, fmt.Errorf("configuration.%s: %w", f.Name, err)
		}
		if didChange {
			values[f.Name] = converted
			changed = true
		}
	}
	if !changed {
		return config, false, nil
	}
	out, err := json.Marshal(values)
	return out, err == nil, err
}

func convertKVStringsToObjects(f Field, raw json.RawMessage) (json.RawMessage, bool, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return raw, false, nil
	}
	// Detect whether elements are legacy strings (if the first element is not a string, leave untouched for schema check).
	var first string
	if json.Unmarshal(items[0], &first) != nil {
		return raw, false, nil
	}
	kv := f.fromKV
	byName := make(map[string]Field, len(f.Items.Fields))
	for _, sub := range f.Items.Fields {
		byName[sub.Name] = sub
	}
	out := make([]map[string]any, 0, len(items))
	for i, item := range items {
		var line string
		if err := json.Unmarshal(item, &line); err != nil {
			return nil, false, fmt.Errorf("item %d: mixed string and object entries in legacy list", i+1)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		headVal, specRaw, ok := strings.Cut(line, "=")
		headVal, spec := strings.TrimSpace(headVal), strings.TrimSpace(specRaw)
		if !ok || headVal == "" || spec == "" {
			return nil, false, fmt.Errorf("item %d (%q): expected \"<%s>=<key>=<value>,...\"", i+1, line, kv.head)
		}
		row := map[string]any{kv.head: headVal}
		seen := map[string]bool{kv.head: true}
		for _, part := range strings.Split(spec, ",") {
			tok := strings.TrimSpace(part)
			if tok == "" {
				return nil, false, fmt.Errorf("item %d (%q): empty option", i+1, line)
			}
			kRaw, vRaw, hasEq := strings.Cut(tok, "=")
			if !hasEq {
				if matchedIgnoreValue(kv.ignore, tok) {
					continue
				}
				if kv.bare == "" {
					return nil, false, fmt.Errorf("item %d (%q): unknown token %q", i+1, line, tok)
				}
				if seen[kv.bare] {
					return nil, false, fmt.Errorf("item %d (%q): %q set more than once", i+1, line, kv.bare)
				}
				seen[kv.bare] = true
				row[kv.bare] = normalizeKVValue(byName[kv.bare], tok)
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kRaw))
			v := strings.TrimSpace(vRaw)
			if k == "" || v == "" {
				return nil, false, fmt.Errorf("item %d (%q): malformed option %q", i+1, line, tok)
			}
			if expected, ignored := kv.ignore[k]; ignored {
				if !strings.EqualFold(v, expected) {
					return nil, false, fmt.Errorf("item %d (%q): option %s=%q cannot be migrated", i+1, line, k, v)
				}
				if seen[k] {
					return nil, false, fmt.Errorf("item %d (%q): %q set more than once", i+1, line, k)
				}
				seen[k] = true
				continue
			}
			if mapped, ok := kv.aliases[k]; ok {
				k = mapped
			}
			sub, ok := byName[k]
			if !ok || sub.Type != "string" || k == kv.head {
				return nil, false, fmt.Errorf("item %d (%q): unknown option %q", i+1, line, k)
			}
			if seen[k] {
				return nil, false, fmt.Errorf("item %d (%q): %q set more than once", i+1, line, k)
			}
			seen[k] = true
			row[k] = normalizeKVValue(sub, v)
		}
		out = append(out, row)
	}
	encoded, err := json.Marshal(out)
	return encoded, true, err
}

func matchedIgnoreValue(ignore map[string]string, tok string) bool {
	for _, expected := range ignore {
		if strings.EqualFold(tok, expected) {
			return true
		}
	}
	return false
}

func normalizeKVValue(sub Field, val string) string {
	if sub.Format == "effort" {
		return strings.ToLower(val)
	}
	for _, choice := range sub.Enum {
		var s string
		if json.Unmarshal(choice.Value, &s) == nil && strings.EqualFold(s, val) {
			return s
		}
	}
	return val
}

func convertObjectsToKVStrings(f Field, raw json.RawMessage) (json.RawMessage, bool, error) {
	if len(raw) == 0 || isJSONNull(raw) {
		return raw, false, nil
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return raw, false, nil
	}
	kv := f.fromKV
	lines := make([]string, 0, len(rows))
	for i, row := range rows {
		var head string
		if rawHead, ok := row[kv.head]; !ok || json.Unmarshal(rawHead, &head) != nil || strings.TrimSpace(head) == "" {
			return nil, false, fmt.Errorf("item %d: missing %s", i+1, kv.head)
		}
		head = strings.TrimSpace(head)
		if strings.ContainsAny(head, "=,") {
			return nil, false, fmt.Errorf("item %d: %s %q cannot be encoded in legacy format", i+1, kv.head, head)
		}
		var pairs []string
		for _, sub := range f.Items.Fields {
			if sub.Name == kv.head {
				continue
			}
			rawVal, ok := row[sub.Name]
			if !ok || isJSONNull(rawVal) {
				continue
			}
			var s string
			if err := json.Unmarshal(rawVal, &s); err != nil {
				return nil, false, fmt.Errorf("item %d.%s: non-string value cannot roll back to key=value string", i+1, sub.Name)
			}
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if strings.ContainsAny(s, ",=") {
				return nil, false, fmt.Errorf("item %d.%s: %q cannot be encoded in legacy format", i+1, sub.Name, s)
			}
			pairs = append(pairs, sub.Name+"="+s)
		}
		if len(pairs) == 0 {
			return nil, false, fmt.Errorf("item %d: no options to encode in legacy format", i+1)
		}
		lines = append(lines, head+"="+strings.Join(pairs, ","))
	}
	encoded, err := json.Marshal(lines)
	return encoded, true, err
}

func migrateKVStringLists(oldSchema, nextSchema *Schema, raw json.RawMessage) (json.RawMessage, bool, error) {
	if oldSchema == nil || nextSchema == nil {
		return compactConfig(raw), false, nil
	}
	oldByName := make(map[string]Field, len(oldSchema.Fields))
	for _, f := range oldSchema.Fields {
		oldByName[f.Name] = f
	}
	declared := false
	for _, list := range nextSchema.ObjectListFields() {
		if list.fromKV == nil {
			continue
		}
		if prev, ok := oldByName[list.Name]; ok && prev.Type == "array" && prev.Items != nil && prev.Items.Type == "string" {
			declared = true
		}
	}
	if !declared {
		return compactConfig(raw), false, nil
	}
	converted, _, err := nextSchema.NormalizeKVStringLists(raw)
	if err != nil {
		return nil, true, err
	}
	return converted, true, nil
}

func rollbackKVStringLists(currentSchema, previousSchema *Schema, values map[string]json.RawMessage) (bool, error) {
	if currentSchema == nil || previousSchema == nil {
		return false, nil
	}
	prevByName := make(map[string]Field, len(previousSchema.Fields))
	for _, f := range previousSchema.Fields {
		prevByName[f.Name] = f
	}
	changed := false
	for _, list := range currentSchema.ObjectListFields() {
		if list.fromKV == nil {
			continue
		}
		prev, ok := prevByName[list.Name]
		if !ok || prev.Type != "array" || prev.Items == nil || prev.Items.Type != "string" {
			continue
		}
		cur, exists := values[list.Name]
		if !exists || isJSONNull(cur) {
			continue
		}
		converted, didChange, err := convertObjectsToKVStrings(list, cur)
		if err != nil {
			return false, fmt.Errorf("configuration.%s: cannot invert string-list migration: %w", list.Name, err)
		}
		if didChange {
			values[list.Name] = converted
			changed = true
		}
	}
	return changed, nil
}
