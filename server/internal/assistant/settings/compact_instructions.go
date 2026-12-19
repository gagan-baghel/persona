package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/compaction"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

var errCompactNoStore = errors.New("no database on this manager")

// Compact instructions owner settings (#32648). The additional instruction appended to /compact (and the equivalent
// Codex/Antigravity compact prompts) is configurable without changing the upstream default:
//
//   - CompactInstructionsModeDefault: the shipped profile for the current conversation.
//   - CompactInstructionsModeCustom: the owner's own instruction text (CompactInstructionsCustom), used verbatim.
//   - CompactInstructionsModeNone: no additional instruction; the runtime's built-in compact prompt is used.
const (
	CompactInstructionsModeKey   = "assistant.compact_instructions_mode"
	CompactInstructionsCustomKey = "assistant.compact_instructions_custom"
	CompactSummaryMaxBytesKey    = "assistant.compact_summary_max_bytes"

	CompactInstructionsModeDefault = "default"
	CompactInstructionsModeCustom  = "custom"
	CompactInstructionsModeNone    = "none"

	// DefaultCompactSummaryMaxBytes is the historical 4 KB ceiling rendered by the shipped template.
	DefaultCompactSummaryMaxBytes = 4096
	// MinCompactSummaryMaxBytes bounds a non-zero ceiling; 0 means no ceiling.
	MinCompactSummaryMaxBytes = 256
	MaxCompactSummaryMaxBytes = 65536
	// MaxCompactInstructionsCustomBytes bounds the owner-supplied instruction text.
	MaxCompactInstructionsCustomBytes = 16384
)

// ValidCompactInstructionsMode reports whether mode is an accepted value ("", default, custom or none).
func ValidCompactInstructionsMode(mode string) bool {
	switch mode {
	case "", CompactInstructionsModeDefault, CompactInstructionsModeCustom, CompactInstructionsModeNone:
		return true
	default:
		return false
	}
}

// NormalizeCompactInstructionsMode resolves stored or input mode values to canonical "default", "custom" or "none".
func NormalizeCompactInstructionsMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case CompactInstructionsModeCustom:
		return CompactInstructionsModeCustom
	case CompactInstructionsModeNone:
		return CompactInstructionsModeNone
	default:
		return CompactInstructionsModeDefault
	}
}

// ValidCompactSummaryMaxBytes reports whether n is an accepted ceiling: 0 (no ceiling) or [Min, Max].
func ValidCompactSummaryMaxBytes(n int) bool {
	return n == 0 || n >= MinCompactSummaryMaxBytes && n <= MaxCompactSummaryMaxBytes
}

// NormalizeCompactSummaryMaxBytes resolves a stored ceiling. Absent or an out-of-range non-zero value falls back to
// the historical default; an explicit 0 stays 0 (no ceiling).
func NormalizeCompactSummaryMaxBytes(n int, present bool) int {
	if !present {
		return DefaultCompactSummaryMaxBytes
	}
	if n == 0 {
		return 0
	}
	if !ValidCompactSummaryMaxBytes(n) {
		return DefaultCompactSummaryMaxBytes
	}
	return n
}

// CompactStore is the subset of the manager settings store the compact keys need.
type CompactStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// legacySettingsKey is the monolithic assistant profile blob the pre-sink builds stored these fields in.
const legacySettingsKey = "assistant"

// legacyCompactSettings reads the three compact fields from the old assistant profile blob (#32666). Pointer fields
// distinguish an absent field from an explicit empty/zero value.
type legacyCompactSettings struct {
	Mode     *string `json:"compact_instructions_mode"`
	Custom   *string `json:"compact_instructions_custom"`
	MaxBytes *int    `json:"compact_summary_max_bytes"`
}

func readLegacyCompact(ctx context.Context, st CompactStore) legacyCompactSettings {
	var legacy legacyCompactSettings
	if st == nil {
		return legacy
	}
	if ok, err := st.Setting(ctx, legacySettingsKey, &legacy); err != nil || !ok {
		return legacyCompactSettings{}
	}
	return legacy
}

// ReadCompact loads the three independent keys into the prompts config (Language left unset), applying defaults.
// A nil store yields defaults. When an independent key is absent it falls back to the same field in the legacy
// assistant profile blob, so a choice made before the sink keeps taking effect until the new key is written.
func ReadCompact(ctx context.Context, st CompactStore) prompts.CompactInstructionsConfig {
	v := prompts.CompactInstructionsConfig{Mode: CompactInstructionsModeDefault, MaxBytes: DefaultCompactSummaryMaxBytes}
	if st == nil {
		return v
	}
	legacy := readLegacyCompact(ctx, st)
	var mode string
	if ok, _ := st.Setting(ctx, CompactInstructionsModeKey, &mode); ok {
		v.Mode = NormalizeCompactInstructionsMode(mode)
	} else if legacy.Mode != nil {
		v.Mode = NormalizeCompactInstructionsMode(*legacy.Mode)
	}
	var custom string
	if ok, _ := st.Setting(ctx, CompactInstructionsCustomKey, &custom); ok {
		v.Custom = custom
	} else if legacy.Custom != nil {
		v.Custom = *legacy.Custom
	}
	var maxBytes int
	if ok, _ := st.Setting(ctx, CompactSummaryMaxBytesKey, &maxBytes); ok {
		v.MaxBytes = NormalizeCompactSummaryMaxBytes(maxBytes, true)
	} else if legacy.MaxBytes != nil {
		v.MaxBytes = NormalizeCompactSummaryMaxBytes(*legacy.MaxBytes, true)
	}
	return v
}

// ForProfile applies profile defaults only when the owner uses the shipped instructions.
func ForProfile(ctx context.Context, st CompactStore, language string, p compaction.CompactionProfile) *string {
	c := ReadCompact(ctx, st)
	c.Language = language
	if c.Mode == CompactInstructionsModeDefault && p == compaction.Discussion() {
		return CompactStringPtr(prompts.RenderDiscussion(language))
	}
	return CompactStringPtr(prompts.RenderConfiguredCompactInstructions(c))
}

// RenderCompact renders the configured additional instruction for a language.
func RenderCompact(ctx context.Context, st CompactStore, language string) string {
	v := ReadCompact(ctx, st)
	v.Language = language
	return prompts.RenderConfiguredCompactInstructions(v)
}

// CompactStringPtr is the presence marker used by the wire result.
func CompactStringPtr(s string) *string { return &s }

// compactSet is the validated intent of one write. It stays unexported so the domain layer gains no new exported
// record; callers receive it from PrepareCompactSet and use the exported accessors.
type compactSet struct {
	key, after, cardKey, savedKey, unchangedKey string
	cardArgs                                    map[string]any
	changed, isInt                              bool
	intValue                                    int
}

func (c compactSet) Changed() bool            { return c.changed }
func (c compactSet) After() string            { return c.after }
func (c compactSet) CardKey() string          { return c.cardKey }
func (c compactSet) CardArgs() map[string]any { return c.cardArgs }
func (c compactSet) SavedKey() string         { return c.savedKey }
func (c compactSet) UnchangedKey() string     { return c.unchangedKey }

// CardText is the approval-card text in l. It matches ownChange.cardText's signature.
func (c compactSet) CardText(l i18n.Lang) string { return i18n.T(l, c.cardKey, i18n.Args(c.cardArgs)) }

// UnchangedText is the no-op summary in l.
func (c compactSet) UnchangedText(l i18n.Lang, key string) string {
	if c.unchangedKey != "" {
		return i18n.T(l, c.unchangedKey)
	}
	return key + " is unchanged"
}

// SavedText is the post-apply result line in l.
func (c compactSet) SavedText(l i18n.Lang, key string) string {
	if c.savedKey != "" {
		return i18n.T(l, c.savedKey)
	}
	return key + " is " + c.after
}

// PrepareCompactSet validates raw JSON for one of the three keys and resolves before/after and card localization.
func PrepareCompactSet(ctx context.Context, st CompactStore, key string, raw json.RawMessage) (compactSet, error) {
	cur := ReadCompact(ctx, st)
	switch key {
	case CompactInstructionsModeKey:
		mode, err := ParseCompactInstructionsModeSetting(raw)
		if err != nil {
			return compactSet{}, err
		}
		return compactSet{key: key, after: mode, changed: mode != cur.Mode,
			cardKey: "assistant-settings_tool.change_compact_instructions_mode", cardArgs: map[string]any{"before": cur.Mode, "after": mode}}, nil
	case CompactInstructionsCustomKey:
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return compactSet{}, i18n.Err("assistant-settings_tool.bad_compact_instructions_custom")
		}
		text, err := ValidateCompactInstructionsCustom(text)
		if err != nil {
			return compactSet{}, err
		}
		b, a := ChangedExcerpt(cur.Custom, text)
		return compactSet{key: key, after: text, changed: text != cur.Custom,
			cardKey: "assistant-settings_tool.change_compact_instructions_custom", cardArgs: map[string]any{"before": b, "after": a}}, nil
	default:
		var n int
		if err := json.Unmarshal(raw, &n); err != nil || !ValidCompactSummaryMaxBytes(n) {
			return compactSet{}, i18n.Err("assistant-settings_tool.bad_compact_summary_max_bytes")
		}
		return compactSet{key: key, after: strconv.Itoa(n), changed: n != cur.MaxBytes, isInt: true, intValue: n,
			cardKey:      "assistant-settings_tool.change_compact_summary_max_bytes",
			cardArgs:     map[string]any{"before": strconv.Itoa(cur.MaxBytes), "after": strconv.Itoa(n)},
			savedKey:     "assistant-settings_tool.saved_compact_summary_max_bytes",
			unchangedKey: "assistant-settings_tool.compact_summary_max_bytes_unchanged"}, nil
	}
}

// PersistCompactSet writes the validated value through the independent settings key.
func PersistCompactSet(ctx context.Context, st CompactStore, cs compactSet) error {
	if cs.isInt {
		return st.PutSetting(ctx, cs.key, cs.intValue)
	}
	return st.PutSetting(ctx, cs.key, cs.after)
}

// CompactWrite prepares a persona_settings write for one compact key. It returns a no-op summary when unchanged
// (card is nil); otherwise card renders the approval text and apply persists and runs afterWrite. The root layer
// wraps these in its ownChange; no exported record type is added to the application package.
func CompactWrite(ctx context.Context, st CompactStore, key string, raw json.RawMessage, lang i18n.Lang, afterWrite func(context.Context)) (summary string, card func(i18n.Lang) string, apply func(context.Context) (string, error), err error) {
	if st == nil {
		return "", nil, nil, errCompactNoStore
	}
	cs, err := PrepareCompactSet(ctx, st, key, raw)
	if err != nil {
		return "", nil, nil, err
	}
	if !cs.Changed() {
		return cs.UnchangedText(lang, key), nil, nil, nil
	}
	return "", cs.CardText, func(ctx context.Context) (string, error) {
		if err := PersistCompactSet(ctx, st, cs); err != nil {
			return "", err
		}
		if afterWrite != nil {
			afterWrite(ctx)
		}
		return cs.SavedText(lang, key), nil
	}, nil
}

// ValidateCompactInstructionsCustom trims and validates owner text.
func ValidateCompactInstructionsCustom(text string) (string, error) {
	text = strings.TrimSpace(text)
	if len(text) > MaxCompactInstructionsCustomBytes {
		return "", i18n.Err("assistant-settings_tool.bad_compact_instructions_custom")
	}
	return text, nil
}

// ParseCompactInstructionsModeSetting parses a persona_settings JSON string value.
func ParseCompactInstructionsModeSetting(raw json.RawMessage) (string, error) {
	var mode string
	if err := json.Unmarshal(raw, &mode); err != nil {
		return "", i18n.Err("assistant-settings_tool.bad_compact_instructions_mode")
	}
	mode = strings.TrimSpace(mode)
	if !ValidCompactInstructionsMode(mode) {
		return "", i18n.Err("assistant-settings_tool.bad_compact_instructions_mode")
	}
	return NormalizeCompactInstructionsMode(mode), nil
}
