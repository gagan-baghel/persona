package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Entry settings in persona_settings (entry_settings.schema.json, docs/extensions/extensions.md "Entry settings"): an
// extension that keeps settings per entry (one group per paired account…) lists them through entry_settings.list,
// and each entry becomes extension.<extension>.<entry> (several fields at once) and each of its fields
// extension.<extension>.<entry>.<field>. A set shows the change before → after on a card and calls
// entry_settings.update with the revision the card was built on only once the owner approved it. This class is
// always the owner's: the change is OwnerOnly (no autonomous cardless approval), the autonomy gate refuses the key
// shape (settings.ExtensionEntrySettingKey), and a durable card replayed after a restart needs the owner's own answer.
// The extension still validates every value itself; the hub never widens what it allows.

const (
	entrySettingsPoint      = "entry_settings"
	entrySettingsListMethod = "entry_settings.list"
	entrySettingsSetMethod  = "entry_settings.update"
	// entrySettingsListTimeout bounds each extension's list: persona_settings list / get / set waits for it.
	entrySettingsListTimeout = 3 * time.Second
	entrySettingsSetTimeout  = 15 * time.Second
	// maxEntrySettingEntries bounds the entries kept from one contribution (the schema's maxItems).
	maxEntrySettingEntries = 200
	// auditEntrySettingChanged records an applied change: {contribution, entry, fields} (field names, never values).
	auditEntrySettingChanged = "entry_setting_changed"
)

// entrySettingIDPattern is an entry id and a field name as they may appear in a key: literal, no dots.
var entrySettingIDPattern = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// entrySettingsEntry is one entry as listed, with only the fields the assistant may see.
type entrySettingsEntry struct {
	ext, extName, contribution string
	id, title, revision        string
	fields                     []extension.Field
	values                     map[string]json.RawMessage
}

// entrySettingsCaller calls an extension's entry settings methods; nil when it is not running.
type entrySettingsCaller func(ctx context.Context, ext, method string, params, out any) error

// entrySettingsCall is the default caller: the running extension's program.
func (h *Manager) entrySettingsCall(ctx context.Context, ext, method string, params, out any) error {
	if h.entrySettingsCallHook != nil {
		return h.entrySettingsCallHook(ctx, ext, method, params, out)
	}
	if h.extensions == nil {
		return errors.New("extensions are not running")
	}
	hp := h.extensions.get(ext)
	if hp == nil || hp.proc == nil || !programAnswers(hp.proc) {
		return fmt.Errorf("extension %s is not running", ext)
	}
	return hp.proc.Call(ctx, method, params, out)
}

// entrySettingsContributions are the switched-on entry_settings contributions of enabled, healthy, non-dev extensions.
func (h *Manager) entrySettingsContributions() []entrySettingsEntry {
	if h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	var out []entrySettingsEntry
	for _, p := range h.extensions.reg.Snapshots() {
		if p == nil || p.Record.Source == extension.SourceDev || !p.Record.Enabled || p.Problem != "" || p.Manifest == nil {
			continue
		}
		for _, it := range p.Manifest.EntrySettings() {
			out = append(out, entrySettingsEntry{ext: p.Record.ID, extName: extensionApprovalName(p), contribution: it.ID})
		}
	}
	return out
}

// entrySettingsOf lists one contribution's entries; an extension that does not answer in time has none.
func (h *Manager) entrySettingsOf(ctx context.Context, c entrySettingsEntry) ([]entrySettingsEntry, error) {
	cctx, cancel := context.WithTimeout(ctx, entrySettingsListTimeout)
	defer cancel()
	var raw json.RawMessage
	if err := h.entrySettingsCall(cctx, c.ext, entrySettingsListMethod, wire.EntrySettingsListParams{Contribution: c.contribution, Locale: string(h.userLang())}, &raw); err != nil {
		return nil, err
	}
	var res struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("%s: %w", entrySettingsListMethod, err)
	}
	var out []entrySettingsEntry
	seen := map[string]bool{}
	for _, item := range res.Entries {
		if len(out) == maxEntrySettingEntries {
			break
		}
		// One entry outside the schema is left out; the others are still offered.
		var e rawEntrySetting
		if wire.ValidateJSON("EntrySetting", item) != nil || json.Unmarshal(item, &e) != nil {
			continue
		}
		entry, ok := c.withEntry(e)
		if !ok || seen[entry.id] {
			continue
		}
		seen[entry.id] = true
		out = append(out, entry)
	}
	return out, nil
}

// rawEntrySetting is wire.EntrySetting with schema kept as written, so the fields keep the order the form has.
type rawEntrySetting struct {
	ID       string                     `json:"id"`
	Title    string                     `json:"title"`
	Revision string                     `json:"revision"`
	Schema   json.RawMessage            `json:"schema"`
	Values   map[string]json.RawMessage `json:"values"`
}

// withEntry is c with one listed entry, its fields cut to those the assistant may see; false for an entry the hub
// does not offer (a bad id, a schema outside the subset, no field left).
func (c entrySettingsEntry) withEntry(e rawEntrySetting) (entrySettingsEntry, bool) {
	if !entrySettingIDPattern.MatchString(e.ID) || e.ID == strings.TrimPrefix(extensionEnabledSuffix, ".") {
		return c, false
	}
	schema, err := extension.ParseSchema(e.Schema)
	if err != nil || schema == nil {
		return c, false
	}
	fields := entrySettingFields(schema.Fields)
	if len(fields) == 0 {
		return c, false
	}
	values := map[string]json.RawMessage{}
	for _, f := range fields {
		if v, ok := e.Values[f.Name]; ok {
			values[f.Name] = v
		}
	}
	c.id, c.title, c.revision, c.fields, c.values = e.ID, oneLine(e.Title), e.Revision, fields, values
	return c, true
}

// entrySettingFields are the fields the assistant may read and change: scalars (a boolean, a number, a string with no
// format), named literally and not like a credential.
func entrySettingFields(fields []extension.Field) []extension.Field {
	var out []extension.Field
	for _, f := range fields {
		if !entrySettingIDPattern.MatchString(f.Name) || proto.SecretKey(f.Name) || f.Secret != nil {
			continue
		}
		switch f.Type {
		case "boolean", "integer", "number":
		case "string":
			if f.Format != "" {
				continue
			}
		default:
			continue
		}
		out = append(out, f)
	}
	return out
}

// entryKey is an entry's key, fieldKey one of its fields'.
func (e entrySettingsEntry) entryKey() string { return extensionSettingPrefix + e.ext + "." + e.id }
func (e entrySettingsEntry) fieldKey(f string) string {
	return e.entryKey() + "." + f
}

// entrySettings are the persona_settings of every entry of every entry_settings contribution.
func (h *Manager) entrySettings(ctx context.Context) []selfSetting {
	var out []selfSetting
	l := h.userLang()
	for _, c := range h.entrySettingsContributions() {
		entries, err := h.entrySettingsOf(ctx, c)
		if err != nil {
			h.logf("entry settings %s/%s: %v", c.ext, c.contribution, err)
			continue
		}
		for _, e := range entries {
			e := e
			title := i18n.T(l, "hub-self_settings_extensions.entry_title", i18n.Args{"name": e.extName, "entry": e.title})
			out = append(out, selfSetting{key: e.entryKey(), title: title,
				about: fmt.Sprintf("the settings of %q in the extension %s (%s), as on its own page; get lists every field with its "+
					"title, kind, choices and current value; every change is confirmed by the owner on the phone", e.title, e.extName, e.ext),
				value: `an object of only the fields to change, {"<field>": <value>, …}`,
				get: func(ctx context.Context) (string, error) {
					return h.entrySettingText(ctx, e.ext, e.contribution, e.id, "")
				},
				set: func(ctx context.Context, v json.RawMessage) (*selfChange, error) {
					return h.setEntrySettings(ctx, e.ext, e.contribution, e.id, "", v)
				}})
			for _, f := range e.fields {
				f := f
				label := f.Title
				if label == "" {
					label = f.Name
				}
				out = append(out, selfSetting{key: e.fieldKey(f.Name), title: title + " · " + label,
					about: fmt.Sprintf("%s of %q in the extension %s; every change is confirmed by the owner on the phone", label, e.title, e.extName),
					value: fieldKind(f),
					get: func(ctx context.Context) (string, error) {
						return h.entrySettingText(ctx, e.ext, e.contribution, e.id, f.Name)
					},
					set: func(ctx context.Context, v json.RawMessage) (*selfChange, error) {
						return h.setEntrySettings(ctx, e.ext, e.contribution, e.id, f.Name, v)
					}})
			}
		}
	}
	return out
}

// entrySetting reads one entry again, as it is now.
func (h *Manager) entrySetting(ctx context.Context, ext, contribution, id string) (entrySettingsEntry, error) {
	for _, c := range h.entrySettingsContributions() {
		if c.ext != ext || c.contribution != contribution {
			continue
		}
		entries, err := h.entrySettingsOf(ctx, c)
		if err != nil {
			return entrySettingsEntry{}, err
		}
		for _, e := range entries {
			if e.id == id {
				return e, nil
			}
		}
	}
	return entrySettingsEntry{}, fmt.Errorf("no entry %s in extension %s (action list shows them)", id, ext)
}

// entrySettingText is get's answer: the entry's fields (or one of them) for the model.
func (h *Manager) entrySettingText(ctx context.Context, ext, contribution, id, field string) (string, error) {
	e, err := h.entrySetting(ctx, ext, contribution, id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Settings of %q in %s (%s); set changes only the fields given, each change asks the owner on the phone:\n", e.title, e.extName, ext)
	for _, f := range e.fields {
		if field == "" || f.Name == field {
			writeFieldLine(&b, "", f, e.values)
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// setEntrySettings is set's card: the fields that change, before → after, checked against the entry's schema first.
// field is set for a one-field key, whose value is the field's value.
func (h *Manager) setEntrySettings(ctx context.Context, ext, contribution, id, field string, v json.RawMessage) (*selfChange, error) {
	if connector.HasRepeatedField(v) {
		return nil, errors.New("duplicate field in value")
	}
	patch := map[string]json.RawMessage{}
	if field != "" {
		if len(strings.TrimSpace(string(v))) == 0 {
			return nil, errors.New("value is required")
		}
		patch[field] = v
	} else if err := json.Unmarshal(v, &patch); err != nil || len(patch) == 0 {
		return nil, errors.New(`value must be an object of the fields to change, like {"<field>": <value>}`)
	}
	e, err := h.entrySetting(ctx, ext, contribution, id)
	if err != nil {
		return nil, err
	}
	for k, val := range patch {
		if fieldNamed(e.fields, k) == nil {
			return nil, fmt.Errorf("there is no setting %q (get lists them)", k)
		}
		if isJSONNull(val) {
			return nil, fmt.Errorf("%s: give a value; null is not taken here", k)
		}
	}
	raw, _ := json.Marshal(patch)
	if err := (&extension.Schema{Fields: e.fields}).CheckPartial(raw); err != nil {
		return nil, settingsError(err)
	}
	after := make(map[string]json.RawMessage, len(e.values))
	for k, val := range e.values {
		after[k] = val
	}
	changed := map[string]json.RawMessage{}
	for k, val := range patch {
		if !sameValue(e.values[k], val) {
			after[k], changed[k] = val, val
		}
	}
	l := h.userLang()
	title := i18n.T(l, "hub-self_settings_extensions.entry_title", i18n.Args{"name": e.extName, "entry": e.title})
	if len(changed) == 0 {
		return &selfChange{summary: ss(l, "no_change", i18n.Args{"title": title})}, nil
	}
	lines := h.settingChanges(l, e.fields, e.values, after, e.title)
	before := map[string]json.RawMessage{}
	for k := range changed {
		if val, ok := e.values[k]; ok {
			before[k] = val
		}
	}
	beforeRaw, _ := json.Marshal(before)
	afterRaw, _ := json.Marshal(changed)
	key := e.entryKey()
	if field != "" {
		key = e.fieldKey(field)
	}
	revision := e.revision
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range changed {
			if !yield(k) {
				return
			}
		}
	})
	return &selfChange{
		ownerOnly:      true,
		summary:        strings.Join(lines, "\n"),
		preview:        h.extensionChangePreview(l, title, e.fields, e.values, after),
		proposalDigest: settingProposalDigest(key, "set", revision+"\x00"+string(beforeRaw), string(afterRaw)),
		apply: func(ctx context.Context, _ map[string]string) (string, error) {
			cctx, cancel := context.WithTimeout(ctx, entrySettingsSetTimeout)
			defer cancel()
			params := wire.EntrySettingsUpdateParams{Contribution: contribution, Entry: id, Revision: revision, Values: changed}
			var res json.RawMessage
			if err := h.entrySettingsCall(cctx, ext, entrySettingsSetMethod, params, &res); err != nil {
				return "", entrySettingsError(err)
			}
			h.audit(ctx, ext, auditEntrySettingChanged, "assistant", map[string]any{"contribution": contribution, "entry": id, "fields": names})
			return title + " updated: " + strings.Join(names, ", ") + ".", nil
		}}, nil
}

// entrySettingsError is a refused update for the model, in English.
func entrySettingsError(err error) error {
	var re *rpc.Error
	if !errors.As(err, &re) {
		return err
	}
	switch re.Code {
	case wire.EntrySettingsErrorCodeStaleRevision:
		return errors.New("the entry changed since the card was shown; nothing saved: get it again")
	case wire.EntrySettingsErrorCodeNotFound:
		return errors.New("the entry is gone; nothing saved")
	case wire.EntrySettingsErrorCodeInvalid:
		return fmt.Errorf("not saved: %s", clip(oneLine(re.Message), 300))
	}
	return err
}
