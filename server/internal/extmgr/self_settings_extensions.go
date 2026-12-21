package extmgr

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// An extension's settings in persona_settings (#2385): extension.<id>.enabled for every switchable extension (matching
// Settings › Extensions and PUT /api/v1/admin/extensions/{id}/enabled) and extension.<id> for every extension the user
// can configure that has a form. Both are read and changed in a conversation the way Settings › Extensions does it:
// get describes the current state or fields; set validates before showing a before → after approval card on the phone
// and applies only after explicit user approval. Secrets never pass here; an extension set in manager.json or dev mode
// is not listed.

const (
	extensionSettingPrefix = "extension."
	extensionEnabledSuffix = ".enabled"
)

// extensionSettings is one enable/disable entry per switchable extension and one form entry per configurable extension
// with a form.
func (h *Manager) extensionSettings() []selfSetting {
	if h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	l := h.userLang()
	var out []selfSetting
	for _, p := range h.extensions.reg.Snapshots() {
		if p.ReadOnly() || p.Record.Source == extension.SourceDev {
			continue
		}
		id, name := p.Record.ID, extensionApprovalName(p)
		enabledTitle := i18n.T(l, "hub-self_settings_extensions.enabled_title", i18n.Args{"name": name})
		out = append(out, selfSetting{
			key:   extensionSettingPrefix + id + extensionEnabledSuffix,
			title: enabledTitle,
			about: fmt.Sprintf("whether the extension %s (%s) is enabled, as in Settings › Extensions › %s; "+
				"get reports its current enabled state and any active dependents or pack members; "+
				"set turns it on or off after phone approval", name, id, name),
			value: `true or false, or {"enabled": false, "cascade": true} (set cascade true when disabling an extension that other enabled extensions depend on)`,
			get:   func(ctx context.Context) (string, error) { return h.extensionEnabledText(ctx, id) },
			set: func(ctx context.Context, v json.RawMessage) (*selfChange, error) {
				return h.setExtensionEnabled(ctx, id, enabledTitle, v)
			},
		})
		if p.Schema == nil || len(assistantExtensionFields(p.Schema.Fields)) == 0 {
			continue
		}
		title := i18n.T(l, "hub-self_settings_extensions.title", i18n.Args{"name": name})
		out = append(out, selfSetting{key: extensionSettingPrefix + id, title: title,
			about: fmt.Sprintf("the settings of the extension %s (%s), as in Settings › Extensions › %s; get lists every field "+
				"with its title, kind, choices and current value", name, id, name),
			value: `an object of only the fields to change, {"<field>": <value>, …} (an object field takes an object of its own ` +
				`fields to change); null puts a field back to its default. Secrets are not set here`,
			get: func(context.Context) (string, error) { return h.extensionSettingsText(id) },
			set: func(_ context.Context, v json.RawMessage) (*selfChange, error) {
				return h.setExtensionSettings(id, title, v)
			}})
	}
	return out
}

func extensionEnabledStateText(l i18n.Lang, enabled bool) string {
	if enabled {
		return i18n.T(l, "hub-self_settings_extensions.enabled_on")
	}
	return i18n.T(l, "hub-self_settings_extensions.enabled_off")
}

func formatDependentViews(deps []DependentView) string {
	parts := make([]string, 0, len(deps))
	for _, d := range deps {
		if d.Name != "" && d.Name != d.ID {
			parts = append(parts, fmt.Sprintf("%s (%s)", d.Name, d.ID))
		} else {
			parts = append(parts, d.ID)
		}
	}
	return strings.Join(parts, ", ")
}

func joinDependentNames(deps []DependentView, sep string) string {
	names := make([]string, 0, len(deps))
	for _, d := range deps {
		if d.Name != "" && d.Name != d.ID {
			names = append(names, d.Name)
		} else {
			names = append(names, settings.ShortApprovalID(d.ID))
		}
	}
	return strings.Join(names, sep)
}

func (h *Manager) packOffRestorable(ids []string) []DependentView {
	var out []DependentView
	for _, mid := range ids {
		m := h.extensions.reg.Snapshot(mid)
		if m == nil || m.Record.Source != extension.SourceInstalled || m.Record.Enabled {
			continue
		}
		out = append(out, DependentView{ID: m.Record.ID, Name: extensionDisplayName(m)})
	}
	return out
}

// extensionEnabledText is get's answer for extension.<id>.enabled.
func (h *Manager) extensionEnabledText(ctx context.Context, id string) (string, error) {
	p := h.extensions.reg.Snapshot(id)
	if p == nil {
		return "", fmt.Errorf("no extension %s", id)
	}
	state := "disabled (false)"
	if p.Record.Enabled {
		state = "enabled (true)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Extension %s (%s): %s.", extensionDisplayName(p), p.Record.ID, state)
	isPack := p.Full != nil && p.Full.IsPack()
	if isPack {
		if p.Record.Enabled {
			if members := h.extensions.packMembersOn(p); len(members) > 0 {
				fmt.Fprintf(&b, "\nActive pack members that disabling will also turn off: %s.", formatDependentViews(members))
			}
		} else if restorable := h.packOffRestorable(p.Record.PackOff); len(restorable) > 0 {
			fmt.Fprintf(&b, "\nPack members that re-enabling will turn back on: %s.", formatDependentViews(restorable))
		}
	}
	if p.Record.Enabled {
		targetIDs := []string{p.Record.ID}
		if isPack {
			targetIDs = append(targetIDs, dependentIDs(h.extensions.packMembersOn(p))...)
		}
		if deps := h.extensions.dependentsOf(targetIDs); len(deps) > 0 {
			fmt.Fprintf(&b, "\nEnabled extensions depending on it: %s (disabling requires {\"enabled\": false, \"cascade\": true}).", formatDependentViews(deps))
		}
		// What else stops with it, as the settings' confirmations say it (bots_tokens.go botTokenTurnOffWarnings).
		for _, w := range h.botTokenTurnOffWarnings(ctx, targetIDs, i18n.En) {
			fmt.Fprintf(&b, "\nDisabling it: %s", w)
		}
	}
	return b.String(), nil
}

func parseExtensionEnabledValue(v json.RawMessage) (enabled, cascade bool, err error) {
	const usage = `value must be true, false, or {"enabled": true|false, "cascade"?: true|false}`
	trimmed := bytes.TrimSpace(v)
	if len(trimmed) == 0 {
		return false, false, errors.New(usage)
	}
	if trimmed[0] == 't' || trimmed[0] == 'f' {
		var b bool
		if err := json.Unmarshal(trimmed, &b); err != nil {
			return false, false, errors.New(usage)
		}
		return b, false, nil
	}
	if trimmed[0] != '{' {
		return false, false, errors.New(usage)
	}
	var obj struct {
		Enabled *bool `json:"enabled"`
		Cascade bool  `json:"cascade"`
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&obj); err != nil {
		return false, false, errors.New(usage)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return false, false, errors.New(usage)
	}
	if obj.Enabled == nil {
		return false, false, errors.New(`value object must include boolean field "enabled"`)
	}
	return *obj.Enabled, obj.Cascade, nil
}

// setExtensionEnabled validates an enable/disable toggle before showing the phone confirmation card, and applies the
// exact same serialized switch logic as PUT /api/v1/admin/extensions/{id}/enabled after user approval.
func (h *Manager) setExtensionEnabled(ctx context.Context, id, title string, v json.RawMessage) (*selfChange, error) {
	enabled, cascade, err := parseExtensionEnabledValue(v)
	if err != nil {
		return nil, err
	}
	p := h.extensions.reg.Snapshot(id)
	if p == nil {
		return nil, fmt.Errorf("no extension %s", id)
	}
	if p.ReadOnly() {
		return nil, fmt.Errorf("%s is set in manager.json: change it there (or in the admin page)", id)
	}
	if p.Record.Source == extension.SourceDev {
		return nil, fmt.Errorf("%s is running in dev mode: stop or edit it there", id)
	}
	l := h.userLang()
	if p.Record.Enabled == enabled {
		return &selfChange{summary: ss(l, "no_change", i18n.Args{"title": title})}, nil
	}
	if err := h.extensions.reg.CheckEnable(ctx, id, enabled); err != nil {
		return nil, errors.New(i18n.Localize(err, i18n.En))
	}
	isPack := p.Full != nil && p.Full.IsPack()
	sep := i18n.T(l, "hub-self_settings_extensions.list_separator")
	expected := extensionSwitchExpectation{enabled: p.Record.Enabled}
	lines := []string{changeSummary(l, title, extensionEnabledStateText(l, p.Record.Enabled), extensionEnabledStateText(l, enabled))}
	var packMembers []DependentView
	var deps []DependentView
	var offWarnings []string
	if !enabled {
		targetIDs := []string{id}
		if isPack {
			packMembers = h.extensions.packMembersOn(p)
			expected.packMembers = dependentIDs(packMembers)
			targetIDs = append(targetIDs, expected.packMembers...)
			if len(packMembers) > 0 {
				lines = append(lines, i18n.T(l, "hub-self_settings_extensions.enabled_pack_off", i18n.Args{"names": joinDependentNames(packMembers, sep)}))
			}
		}
		deps = h.extensions.dependentsOf(targetIDs)
		expected.dependents = dependentIDs(deps)
		if len(deps) > 0 {
			if !cascade {
				return nil, fmt.Errorf("cannot disable %s because enabled extensions depend on it: %s (pass {\"enabled\": false, \"cascade\": true} to disable them too)", id, formatDependentViews(deps))
			}
			for _, d := range deps {
				dp := h.extensions.reg.Snapshot(d.ID)
				if dp != nil && dp.ReadOnly() {
					return nil, fmt.Errorf("cannot disable %s: dependent extension %s is set in manager.json", id, d.ID)
				}
				if dp != nil && dp.Record.Source == extension.SourceDev {
					return nil, fmt.Errorf("cannot disable %s: dependent extension %s is running in dev mode", id, d.ID)
				}
			}
			lines = append(lines, i18n.T(l, "hub-self_settings_extensions.enabled_cascade_off", i18n.Args{"names": joinDependentNames(deps, sep)}))
		}
		// The card says what else stops with it, in the owner's words, as the settings' turn-off confirmation does (the
		// Lark bot's tokens, bots_tokens.go botTokenTurnOffWarnings); the tool's answer says it to the assistant.
		lines = append(lines, h.botTokenTurnOffWarnings(ctx, targetIDs, l)...)
		offWarnings = h.botTokenTurnOffWarnings(ctx, targetIDs, i18n.En)
	} else if isPack {
		expected.packOff = slices.Clone(p.Record.PackOff)
		if restorable := h.packOffRestorable(p.Record.PackOff); len(restorable) > 0 {
			lines = append(lines, i18n.T(l, "hub-self_settings_extensions.enabled_pack_on", i18n.Args{"names": joinDependentNames(restorable, sep)}))
		}
	}
	name := extensionDisplayName(p)
	key := extensionSettingPrefix + id + extensionEnabledSuffix
	var identity func() (string, string)
	if !isPack && !cascade && len(deps) == 0 && !p.Record.InstalledAt.IsZero() && !p.Record.UpdatedAt.IsZero() {
		expected.revision = switchRevision(p)
		identity = func() (string, string) {
			return p.Record.InstalledAt.UTC().String() + "/" + p.Record.Version, expected.revision
		}
	}
	return &selfChange{switchIdentity: identity,
		summary: strings.Join(lines, "\n"),
		apply: func(ctx context.Context, _ map[string]string) (string, error) {
			warnings, swErr := h.switchExtensionCore(ctx, id, enabled, cascade, actorAssistant, actorAssistant, i18n.En, l, &expected)
			if swErr != nil {
				if errors.Is(swErr, approval.ErrStale) {
					return "", fmt.Errorf("%s changed since the card was shown; nothing saved: get it again (%w)", key, approval.ErrStale)
				}
				return "", errors.New(i18n.Localize(swErr, i18n.En))
			}
			if enabled {
				out := fmt.Sprintf("%s (%s) is now enabled.", name, id)
				if len(warnings) > 0 {
					out += " Warnings: " + strings.Join(warnings, "; ")
				}
				return out, nil
			}
			out := fmt.Sprintf("%s (%s) is now disabled.", name, id)
			var also []DependentView
			also = append(also, packMembers...)
			also = append(also, deps...)
			if len(also) > 0 {
				out += " Also disabled: " + formatDependentViews(also) + "."
			}
			for _, w := range offWarnings {
				out += " Warning: " + w
			}
			return out, nil
		},
	}, nil
}

func extensionApprovalName(p *extension.Extension) string {
	name := extensionDisplayName(p)
	if name == p.Record.ID {
		return settings.ShortApprovalID(name)
	}
	return name
}

func extensionDisplayName(p *extension.Extension) string {
	if p.Manifest != nil && strings.TrimSpace(p.Manifest.Name) != "" {
		return p.Manifest.Name
	}
	return p.Record.ID
}

// savedSettings decodes the saved configuration by field.
func savedSettings(raw json.RawMessage) map[string]json.RawMessage {
	saved := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &saved)
	return saved
}

// extensionSettingsText is get's answer: every field, in the form's order, for the model.
func (h *Manager) extensionSettingsText(id string) (string, error) {
	p := h.extensions.reg.Get(id)
	if p == nil {
		return "", fmt.Errorf("no extension %s", id)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Settings of %s (%s); set changes only the fields given, null puts one back to its default:\n", extensionDisplayName(p), p.Record.ID)
	saved, err := normalizeSavedConfig(p.Schema, h.extensions.reg.SavedConfig(p))
	if err != nil {
		return "", err
	}
	for _, f := range assistantExtensionFields(p.Schema.Fields) {
		if f.Type == "object" {
			fmt.Fprintf(&b, "- %s%s: a group of these fields (set takes {\"%s\": {<field>: <value>}})\n", f.Name, quotedTitle(f), f.Name)
			if f.Description != "" {
				fmt.Fprintf(&b, "  %s\n", clip(oneLine(f.Description), 300))
			}
			group := map[string]json.RawMessage{}
			_ = json.Unmarshal(saved[f.Name], &group)
			for _, sub := range f.Fields {
				writeFieldLine(&b, "  ", sub, group)
			}
			continue
		}
		writeFieldLine(&b, "", f, saved)
		if f.ObjectList() {
			for _, sub := range f.Items.Fields {
				required := ""
				if sub.Required {
					required = " (required)"
				}
				fmt.Fprintf(&b, "  - %s%s: %s%s\n", sub.Name, quotedTitle(sub), fieldKind(sub), required)
				if sub.Description != "" {
					fmt.Fprintf(&b, "    %s\n", clip(oneLine(sub.Description), 300))
				}
			}
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func assistantExtensionFields(fields []extension.Field) []extension.Field {
	hidden := assistantPreservedListFields(fields)
	return slices.DeleteFunc(slices.Clone(fields), func(f extension.Field) bool { return hidden[f.Name] })
}

func quotedTitle(f extension.Field) string {
	if f.Title == "" {
		return ""
	}
	return " (" + strconv.Quote(f.Title) + ")"
}

// writeFieldLine is one field for the model: name, title, kind, value (or its default), then what it is for.
func writeFieldLine(b *strings.Builder, indent string, f extension.Field, saved map[string]json.RawMessage) {
	now := "not set"
	if v, ok := saved[f.Name]; ok && !isJSONNull(v) {
		now = string(v)
	} else if f.Default != nil {
		now = string(f.Default) + " (the default)"
	}
	fmt.Fprintf(b, "%s- %s%s: %s; now %s\n", indent, f.Name, quotedTitle(f), fieldKind(f), now)
	if f.Description != "" {
		fmt.Fprintf(b, "%s  %s\n", indent, clip(oneLine(f.Description), 300))
	}
}

// fieldKind says what a field takes, in the model's terms.
func fieldKind(f extension.Field) string {
	if len(f.Enum) > 0 {
		choices := make([]string, 0, len(f.Enum))
		for _, c := range f.Enum {
			s := string(c.Value)
			if c.Title != "" {
				s += " (" + c.Title + ")"
			}
			choices = append(choices, s)
		}
		return "one of " + strings.Join(choices, ", ")
	}
	switch f.Type {
	case "boolean":
		return "true or false"
	case "integer", "number":
		kind := map[string]string{"integer": "a whole number", "number": "a number"}[f.Type]
		if f.Minimum != nil {
			kind += " from " + strconv.FormatFloat(*f.Minimum, 'f', -1, 64)
		}
		if f.Maximum != nil {
			kind += " up to " + strconv.FormatFloat(*f.Maximum, 'f', -1, 64)
		}
		return kind
	case "array":
		if isAssistantEditableObjectList(f) {
			return objectListKind(f)
		}
		if f.Items == nil {
			return "a list"
		}
		return "a list, each " + fieldKind(*f.Items)
	}
	switch f.Format {
	case "machine":
		kind := "a machine id (machines_list)"
		if len(f.OS) > 0 {
			kind += " of " + strings.Join(f.OS, "/")
		}
		return kind
	case "launcher":
		return "a launcher name of this hub"
	case "model":
		kind := "a model id for " + f.LauncherField
		if f.MachineField != "" {
			kind += " on " + f.MachineField
		}
		return kind
	case "effort":
		return "reasoning effort for " + f.ModelField + " (auto, none, minimal, low, medium, high, xhigh, max)"
	case "uri", "email", "hostname":
		return "text, " + map[string]string{"uri": "a URL", "email": "an email address", "hostname": "a host name"}[f.Format]
	}
	if f.MaxLength != nil {
		return "text of at most " + strconv.Itoa(*f.MaxLength) + " characters"
	}
	return "text"
}

func isJSONNull(v json.RawMessage) bool { return string(bytes.TrimSpace(v)) == "null" }

// patchSettings applies the fields of patch to saved (null deletes one, an object field takes its own fields the same
// way) and says which are not the form's.
func patchSettings(fields []extension.Field, saved, patch map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	next := maps.Clone(saved)
	if next == nil {
		next = map[string]json.RawMessage{}
	}
	for k, v := range patch {
		f := fieldNamed(fields, k)
		if f == nil {
			return nil, fmt.Errorf("there is no setting %q (get lists them)", k)
		}
		if isJSONNull(v) {
			delete(next, k)
			continue
		}
		if f.Type != "object" {
			next[k] = v
			continue
		}
		var sub map[string]json.RawMessage
		if json.Unmarshal(v, &sub) != nil || sub == nil {
			return nil, fmt.Errorf("%s: an object of its fields to change", k)
		}
		group := map[string]json.RawMessage{}
		if old, ok := next[k]; ok {
			_ = json.Unmarshal(old, &group)
		}
		for sk, sv := range sub {
			if fieldNamed(f.Fields, sk) == nil {
				return nil, fmt.Errorf("%s has no setting %q (get lists them)", k, sk)
			}
			if isJSONNull(sv) {
				delete(group, sk)
			} else {
				group[sk] = sv
			}
		}
		if len(group) == 0 {
			delete(next, k)
		} else {
			next[k], _ = json.Marshal(group)
		}
	}
	return next, nil
}

func fieldNamed(fields []extension.Field, name string) *extension.Field {
	for i := range fields {
		if fields[i].Name == name {
			return &fields[i]
		}
	}
	return nil
}

// sameValue says whether two values (either maybe missing) are the same JSON.
func sameValue(a, b json.RawMessage) bool {
	var x, y any
	decode := func(raw json.RawMessage, out *any) error {
		if !json.Valid(raw) {
			return errors.New("invalid JSON")
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		return d.Decode(out)
	}
	if len(a) > 0 && decode(a, &x) != nil {
		return false
	}
	if len(b) > 0 && decode(b, &y) != nil {
		return false
	}
	ab, _ := json.Marshal(x)
	bb, _ := json.Marshal(y)
	return bytes.Equal(ab, bb)
}

// setExtensionSettings is set's card: the fields that change, before → after, checked first.
func (h *Manager) setExtensionSettings(id, title string, v json.RawMessage) (*selfChange, error) {
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(v, &patch); err != nil || patch == nil || connector.HasRepeatedField(v) {
		return nil, errors.New(`value must be an object of the fields to change, like {"<field>": <value>}`)
	}
	p := h.extensions.reg.Snapshot(id)
	if p == nil {
		return nil, fmt.Errorf("no extension %s", id)
	}
	for _, f := range iphoneOwnFields {
		if _, ok := patch[f]; ok && id == iphoneExtensionID {
			return nil, errors.New(f + " is set by each iPhone's own consent: only that iPhone's Persona app changes it (Settings › Devices & Persona Server › This iPhone)")
		}
	}
	if p.ReadOnly() {
		return nil, fmt.Errorf("%s is set in manager.json: change it there (or in the admin page)", id)
	}
	before, err := normalizeSavedConfig(p.Schema, p.Record.Config)
	if err != nil {
		return nil, err
	}
	fields := assistantExtensionFields(p.Schema.Fields)
	next, err := patchSettings(fields, before, patch)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(next)
	if err := h.checkExtensionSettings(p, raw); err != nil {
		return nil, err
	}
	l := h.userLang()
	lines := h.settingChanges(l, fields, before, next, "")
	if len(lines) == 0 {
		return &selfChange{summary: ss(l, "no_change", i18n.Args{"title": title})}, nil
	}
	patchedBefore := map[string]json.RawMessage{}
	patchedAfter := map[string]json.RawMessage{}
	for k := range patch {
		if v, ok := before[k]; ok {
			patchedBefore[k] = v
		}
		if v, ok := next[k]; ok {
			patchedAfter[k] = v
		}
	}
	beforeRaw, _ := json.Marshal(patchedBefore)
	afterRaw, _ := json.Marshal(patchedAfter)
	preview := h.extensionChangePreview(l, title, fields, before, next)
	var runtime *runtimePatch
	if assessment := h.assessRuntimePatch(p, patchedAfter, raw); len(patch) == len(patchedAfter) && assessment.tier == autonomy.Tier1InternalReversible {
		runtime = &runtimePatch{h, id, assessment}
	}
	return &selfChange{runtime: runtime,
		summary:        strings.Join(lines, "\n"),
		preview:        preview,
		proposalDigest: settingProposalDigest(extensionSettingPrefix+id, "set", string(beforeRaw), string(afterRaw)),
		apply: func(ctx context.Context, _ map[string]string) (string, error) {
			reg := h.extensions.reg
			p := reg.Snapshot(id)
			if p == nil {
				return "", fmt.Errorf("no extension %s", id)
			}
			// The form projection can include a separate meeting consent switch.
			// Only patch the stored configuration from this same immutable snapshot.
			_, revision := reg.ConfigSnapshot(p)
			now, err := normalizeSavedConfig(p.Schema, p.Record.Config)
			if err != nil {
				return "", err
			}
			// What the card showed is still so: one of these fields changed meanwhile (on another device) is not
			// overwritten with a value the user did not see next to it.
			for k := range patch {
				if !sameValue(now[k], before[k]) {
					return "", fmt.Errorf("%s changed since the card was shown; nothing saved: get it again", k)
				}
			}
			next, err := patchSettings(assistantExtensionFields(p.Schema.Fields), now, patch)
			if err != nil {
				return "", err
			}
			raw, _ := json.Marshal(next)
			if raw, err = h.keepIPhonePhones(p, raw); err != nil {
				return "", err
			}
			if err := h.checkExtensionSettings(p, raw); err != nil {
				return "", err
			}
			cleared, err := reg.SaveConfigPreservingFields(ctx, id, raw, "assistant", assistantPreservedListFields(p.Schema.Fields), revision)
			if err != nil {
				return "", settingsError(err)
			}
			out := title + " updated; " + extensionDisplayName(p) + " restarts with them."
			if len(cleared) > 0 {
				out += " Secrets bound to the old settings were deleted: " + strings.Join(cleared, ", ") + "."
			}
			return out, nil
		}}, nil
}

// checkExtensionSettings holds a whole configuration to the schema, and to what PUT …/-/config asks besides.
func (h *Manager) checkExtensionSettings(p *extension.Extension, raw json.RawMessage) error {
	if p.Record.ID == imessageExtensionID {
		if fe := h.imessageOneMac(raw); fe != nil {
			return errors.New(fe.Path + ": " + fe.Message)
		}
	}
	if err := p.Schema.CheckPreservingFields(raw, assistantPreservedListFields(p.Schema.Fields)); err != nil {
		return settingsError(err)
	}
	return nil
}

// settingsError is a refused value for the model, in English.
func settingsError(err error) error {
	var fe *extension.FieldError
	if errors.As(err, &fe) {
		return fmt.Errorf("not saved: %s", fe.Text(i18n.En))
	}
	return err
}

// settingChanges are the card's lines, a field each in the form's order: its title, before → after; with the
// sentence the form asks before such a switch is turned on (x-confirm) when this turns it on.
func (h *Manager) settingChanges(l i18n.Lang, fields []extension.Field, before, after map[string]json.RawMessage, group string) []string {
	return h.settingChangesMasked(l, fields, before, after, group, false)
}

func (h *Manager) settingChangesMasked(l i18n.Lang, fields []extension.Field, before, after map[string]json.RawMessage, group string, masked bool) []string {
	var lines []string
	for _, f := range fields {
		was, now := before[f.Name], after[f.Name]
		if sameValue(was, now) {
			continue
		}
		label := f.Title
		if label == "" {
			label = f.Name
		}
		if group != "" {
			label = group + " · " + label
		}
		fieldMasked := masked || proto.SecretKey(f.Name)
		if f.Type == "object" {
			b, a := map[string]json.RawMessage{}, map[string]json.RawMessage{}
			_ = json.Unmarshal(was, &b)
			_ = json.Unmarshal(now, &a)
			lines = append(lines, h.settingChangesMasked(l, f.Fields, b, a, label, fieldMasked)...)
			continue
		}
		if fieldMasked {
			lines = append(lines, changeSummary(l, label, proto.Redacted, proto.Redacted))
		} else if isAssistantEditableObjectList(f) {
			lines = append(lines, h.reviewList(l, f, label, was, now).summary...)
		} else {
			lines = append(lines, changeSummary(l, label, h.fieldValueText(l, f, was), h.fieldValueText(l, f, now)))
		}
		if f.Confirm != "" && turnsOn(f, was, now) {
			lines = append(lines, f.Confirm)
		}
	}
	return lines
}

// extensionChangePreview builds a redacted, non-secret before/after JSON preview of changed extension fields.
// If every changed field is secret-named, the preview is marked redacted with empty before/after.
func (h *Manager) extensionChangePreview(l i18n.Lang, title string, fields []extension.Field, before, after map[string]json.RawMessage) *settingPreview {
	beforeObj, afterObj := map[string]any{}, map[string]any{}
	var notes []string
	var hasVisible, hasSecret bool
	var groups []settings.CardDiffGroup
	var rows []settings.CardDiffField
	var collect func(fields []extension.Field, b, a map[string]json.RawMessage, prefix, group string, masked bool)
	collect = func(fields []extension.Field, b, a map[string]json.RawMessage, prefix, group string, masked bool) {
		for _, f := range fields {
			was, now := b[f.Name], a[f.Name]
			if sameValue(was, now) {
				continue
			}
			path := f.Name
			if prefix != "" {
				path = prefix + "." + f.Name
			}
			label := cmp.Or(f.Title, f.Name)
			if group != "" {
				label = group + " · " + label
			}
			fieldMasked := masked || proto.SecretKey(f.Name)
			if f.Type == "object" {
				bSub, aSub := map[string]json.RawMessage{}, map[string]json.RawMessage{}
				_ = json.Unmarshal(was, &bSub)
				_ = json.Unmarshal(now, &aSub)
				collect(f.Fields, bSub, aSub, path, label, fieldMasked)
				continue
			}
			if f.Confirm != "" && turnsOn(f, was, now) {
				notes = append(notes, f.Confirm)
			}
			if fieldMasked {
				hasSecret = true
				rows = append(rows, settings.CardDiffField{Label: label, Before: proto.Redacted})
				continue
			}
			hasVisible = true
			if isAssistantEditableObjectList(f) {
				var note string
				if f.Confirm != "" && turnsOn(f, was, now) {
					note = f.Confirm
				}
				groups = append(groups, settings.CardDiffGroup{Title: title + " · " + label, Fields: h.reviewList(l, f, label, was, now).fields, Note: note})
				beforeObj[path], afterObj[path] = was, now
				continue
			}
			beforeText, afterText := h.fieldValueText(l, f, was), h.fieldValueText(l, f, now)
			beforeObj[path], afterObj[path] = beforeText, afterText
			rows = append(rows, settings.DiffField(label, settings.DiffDefault(l, beforeText), settings.DiffDefault(l, afterText)))
		}
	}
	collect(fields, before, after, "", "", false)
	if !hasVisible {
		if hasSecret {
			return &settingPreview{redacted: true}
		}
		return nil
	}
	hasLongText := false
	for k, bv := range beforeObj {
		bs, _ := bv.(string)
		as, _ := afterObj[k].(string)
		if strings.Contains(bs, "\n") || strings.Contains(as, "\n") || utf8.RuneCountInString(bs) > 80 || utf8.RuneCountInString(as) > 80 {
			hasLongText = true
			break
		}
	}
	if !hasLongText && len(groups) == 0 {
		return nil
	}
	// If a single string field changed, show its plain text directly so line-level diffs compare prose cleanly.
	if len(groups) == 0 && len(beforeObj) == 1 && !hasSecret {
		for k, bv := range beforeObj {
			if bs, okB := bv.(string); okB {
				if as, okA := afterObj[k].(string); okA {
					return &settingPreview{before: bs, after: as, note: strings.Join(notes, "\n")}
				}
			}
		}
	}
	hasLists := len(groups) > 0
	if len(rows) > 0 {
		groups = append(groups, settings.CardDiffGroup{Title: title, Fields: rows, Note: strings.Join(notes, "\n")})
	}
	bJSON, _ := json.MarshalIndent(beforeObj, "", "  ")
	aJSON, _ := json.MarshalIndent(afterObj, "", "  ")
	return &settingPreview{
		before:      string(bJSON),
		after:       string(aJSON),
		note:        strings.Join(notes, "\n"),
		diff:        settings.NewCardDiff(l, groups),
		listChanges: hasLists,
	}
}

// turnsOn: a switch going on, or a machine added to a list of them.
func turnsOn(f extension.Field, was, now json.RawMessage) bool {
	if f.Type == "boolean" {
		var b, a bool
		_ = json.Unmarshal(was, &b)
		_ = json.Unmarshal(now, &a)
		return a && !b
	}
	if isAssistantEditableObjectList(f) {
		b, a := listRows(f, was), listRows(f, now)
		if len(a) > len(b) {
			return true
		}
		seen := map[string]int{}
		for _, row := range b {
			raw, _ := json.Marshal(row)
			seen[string(raw)]++
		}
		for _, row := range a {
			raw, _ := json.Marshal(row)
			seen[string(raw)]--
			if seen[string(raw)] < 0 {
				return true
			}
		}
		return false
	}
	var b, a []string
	_ = json.Unmarshal(was, &b)
	_ = json.Unmarshal(now, &a)
	return slices.ContainsFunc(a, func(m string) bool { return !slices.Contains(b, m) })
}

// fieldValueText is a value as the card shows it, in l: a switch on or off, a choice by its title, a machine by its
// name, a list joined; a missing one is its default, said so.
func (h *Manager) fieldValueText(l i18n.Lang, f extension.Field, v json.RawMessage) string {
	if len(v) == 0 || isJSONNull(v) {
		if f.Default == nil {
			return ""
		}
		return i18n.T(l, "hub-self_settings_extensions.default", i18n.Args{"value": h.fieldValueText(l, f, f.Default)})
	}
	switch f.Type {
	case "boolean":
		var on bool
		_ = json.Unmarshal(v, &on)
		if on {
			return i18n.T(l, "hub-self_settings_extensions.on")
		}
		return i18n.T(l, "hub-self_settings_extensions.off")
	case "array":
		var items []json.RawMessage
		_ = json.Unmarshal(v, &items)
		if len(items) == 0 {
			return ""
		}
		item := extension.Field{Type: "string"}
		if f.Items != nil {
			item = *f.Items
		}
		texts := make([]string, 0, len(items))
		for _, it := range items {
			texts = append(texts, h.fieldValueText(l, item, it))
		}
		return strings.Join(texts, i18n.T(l, "hub-self_settings_extensions.list_separator"))
	}
	for _, c := range f.Enum {
		if sameValue(c.Value, v) && c.Title != "" {
			return c.Title
		}
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return string(v)
	}
	if f.Format == "machine" {
		name := h.machineName(s)
		if name == "" || name == s {
			return settings.ShortApprovalID(s)
		}
		return name
	}
	return s
}

func switchRevision(p *extension.Extension) string {
	return p.Record.InstalledAt.UTC().String() + "/" + p.Record.Version + "/" + p.Record.UpdatedAt.UTC().String()
}

// RestoreScopedSwitch uses the same serialized, non-cascading comparison as a live switch.
func (h *Manager) RestoreScopedSwitch(ctx context.Context, id, rev string, enabled bool) error {
	if rev == "" {
		return approval.ErrStale
	}
	_, err := h.switchExtensionCore(ctx, id, !enabled, false, actorAssistant, actorAssistant, i18n.En, h.userLang(), &extensionSwitchExpectation{enabled: enabled, revision: rev})
	if err != nil {
		return err
	}
	return nil
}
