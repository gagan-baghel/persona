package prompts

import (
	"strconv"
	"strings"
)

// Compact instruction delivery modes (#32648). These are the prompts-layer vocabulary; the assistant settings
// package keeps the persisted keys and validation with the same string values.
const (
	CompactModeDefault = "default" // the shipped Persona template
	CompactModeCustom  = "custom"  // the owner's own instruction text, verbatim
	CompactModeNone    = "none"    // no additional instruction: the runtime's built-in compact prompt
)

// DefaultCompactMaxBytes is the historical 4 KB ceiling in the shipped template.
const DefaultCompactMaxBytes = 4096

// CompactInstructionsConfig selects the additional compaction instruction.
type CompactInstructionsConfig struct {
	Language string
	Mode     string
	Custom   string
	// MaxBytes is the size ceiling rendered into the default template. 0 means no ceiling; callers normalize an
	// unset pointer to DefaultCompactMaxBytes before constructing the config.
	MaxBytes int
}

// RenderCompactInstructions follows the owner's configured language while preserving quoted source wording. It is the
// historical default render (shipped template, 4 KB ceiling) and stays for callers and tests that only need it.
func RenderCompactInstructions(language string) string {
	return RenderConfiguredCompactInstructions(CompactInstructionsConfig{
		Language: language, Mode: CompactModeDefault, MaxBytes: DefaultCompactMaxBytes,
	})
}

// RenderConfiguredCompactInstructions renders the owner-selected compact instruction.
//
//   - none returns "" so the node sends a bare "/compact" and runtimes use their built-in prompt;
//   - custom returns the owner text verbatim (it is data, never re-templated);
//   - default renders the shipped template with the configured size clause.
func RenderConfiguredCompactInstructions(c CompactInstructionsConfig) string {
	switch NormalizeCompactMode(c.Mode) {
	case CompactModeNone:
		return ""
	case CompactModeCustom:
		return c.Custom
	default:
		return render("assistant/compact_instructions", compactInstructionsData{
			Language:          compactLanguage(c.Language),
			CompactSizeClause: CompactSizeClause(c.Language, c.MaxBytes),
		})
	}
}

// NormalizeCompactMode resolves an empty or unknown mode to the default template.
func NormalizeCompactMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case CompactModeCustom:
		return CompactModeCustom
	case CompactModeNone:
		return CompactModeNone
	default:
		return CompactModeDefault
	}
}

type compactInstructionsData struct {
	Discussion        bool
	Language          string
	CompactSizeClause string
}

// CompactSizeClause renders the language-specific size phrase for the template. MaxBytes <= 0 means no ceiling.
func CompactSizeClause(language string, maxBytes int) string {
	lang := compactLanguage(language)
	isJA, isZH := lang == "ja", lang == "zh-Hans"
	if maxBytes <= 0 {
		switch {
		case isJA:
			return "（上限なし）"
		case isZH:
			return "（不设上限，勿改用英文）"
		default:
			return "(no cap)"
		}
	}
	switch {
	case isJA:
		return "（" + compactSizeText(maxBytes, false) + "以内）"
	case isZH:
		return "（≤" + compactSizeText(maxBytes, false) + "，勿改用英文）"
	default:
		return "(<=" + compactSizeText(maxBytes, true) + ")"
	}
}

// Spell the delivery ceiling in bytes to avoid ambiguity between decimal and binary units.
func compactSizeText(maxBytes int, english bool) string {
	sep := ""
	if english {
		sep = " "
	}
	if maxBytes != DefaultCompactMaxBytes && maxBytes%1024 == 0 {
		return strconv.Itoa(maxBytes/1024) + sep + "KB"
	}
	return strconv.Itoa(maxBytes) + sep + "B"
}

// RecoveryEntry keeps a source reference and its exact text together under one byte budget.
type RecoveryEntry struct{ Source, Text string }
type CompactRecovery struct {
	Evidence                               string
	TimedOut                               bool
	WaitCount                              int // Before fitting entries, so truncation never implies an empty ledger.
	Language, ID, About, Unknown, Promises string
	Waits, Active, Legacy                  []RecoveryEntry
	More                                   [7]int
	State, Rules, Decisions, Pins          []RecoveryEntry
}

func RenderCompactRecovery(d CompactRecovery) string { return render("assistant/compact_recovery", d) }

func compactLanguage(language string) string {
	lang := strings.ToLower(strings.TrimSpace(language))
	switch {
	case strings.HasPrefix(lang, "ja"), language == "日本語":
		return "ja"
	case lang == "", strings.HasPrefix(lang, "zh"), lang == "chinese", language == "中文":
		return "zh-Hans"
	default:
		return "en"
	}
}

func RenderDiscussion(language string) string {
	return render("assistant/compact_instructions", compactInstructionsData{Language: compactLanguage(language), Discussion: true})
}

type AutoCompact struct{ CompactMode, CompactCustom, CompactSizeClause string }

func (c *AutoCompact) defaults(lang string) {
	if c.CompactSizeClause == "" {
		c.CompactSizeClause = CompactSizeClause(lang, DefaultCompactMaxBytes)
	}
}
