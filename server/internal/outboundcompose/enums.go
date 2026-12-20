package outboundcompose

import (
	"encoding/json"
	"fmt"
	"strings"
)

func marshalClosedEnum(typeName string, valid bool, wire string) ([]byte, error) {
	if !valid {
		return nil, fmt.Errorf("outboundcompose: cannot marshal invalid %s", typeName)
	}
	return json.Marshal(wire)
}

func unmarshalClosedEnum[T any](typeName string, data []byte, parse func(string) (T, bool), dst *T) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("outboundcompose: decode %s: %w", typeName, err)
	}
	parsed, ok := parse(raw)
	if !ok {
		return fmt.Errorf("outboundcompose: unknown %s %q", typeName, raw)
	}
	*dst = parsed
	return nil
}

// --- Mode ---

const (
	modeInvalid uint8 = iota
	modeOff
	modeShadow
	modeEnforce
)

// Mode controls whether Persona's stateless outbound composer is off, shadow-only, or enforcing.
type Mode struct{ value uint8 }

var (
	ModeOff     = Mode{value: modeOff}
	ModeShadow  = Mode{value: modeShadow}
	ModeEnforce = Mode{value: modeEnforce}
)

var modeNames = [...]string{
	modeOff:     "off",
	modeShadow:  "shadow",
	modeEnforce: "enforce",
}

func AllModes() []Mode {
	return []Mode{ModeOff, ModeShadow, ModeEnforce}
}

func ParseMode(raw string) (Mode, bool) {
	trimmed := strings.TrimSpace(raw)
	for i := modeOff; i <= modeEnforce; i++ {
		if modeNames[i] == trimmed {
			return Mode{value: i}, true
		}
	}
	return Mode{}, false
}

// NormalizeMode returns m when valid, otherwise ModeOff (fail-safe default).
func NormalizeMode(m Mode) Mode {
	if m.Valid() {
		return m
	}
	return ModeOff
}

// ResolveMode resolves the effective mode from an optional saved string and manager.json fallback,
// defaulting to ModeOff when neither is set or valid.
func ResolveMode(saved *string, fallback string) Mode {
	if saved != nil {
		if parsed, ok := ParseMode(*saved); ok {
			return parsed
		}
	}
	if parsed, ok := ParseMode(fallback); ok {
		return parsed
	}
	return ModeOff
}

func (m Mode) Valid() bool { return m.value >= modeOff && m.value <= modeEnforce }
func (m Mode) String() string {
	if !m.Valid() {
		return ""
	}
	return modeNames[m.value]
}
func (m Mode) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("Mode", m.Valid(), m.String())
}
func (m *Mode) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("Mode", data, ParseMode, m)
}

// --- OutcomeKind ---

const (
	outcomeInvalid uint8 = iota
	outcomeComposed
	outcomeFallbackTimeout
	outcomeFallbackGuard
	outcomeFallbackLengthBudget
	outcomeFallbackError
	outcomeFallbackCircuitOpen
	outcomeSkippedIneligible
	outcomeSkippedUnconfigured
	outcomeDeduplicated
)

// OutcomeKind classifies the final disposition of a Composer invocation.
type OutcomeKind struct{ value uint8 }

var (
	OutcomeComposed             = OutcomeKind{value: outcomeComposed}
	OutcomeFallbackTimeout      = OutcomeKind{value: outcomeFallbackTimeout}
	OutcomeFallbackGuard        = OutcomeKind{value: outcomeFallbackGuard}
	OutcomeFallbackLengthBudget = OutcomeKind{value: outcomeFallbackLengthBudget}
	OutcomeFallbackError        = OutcomeKind{value: outcomeFallbackError}
	OutcomeFallbackCircuitOpen  = OutcomeKind{value: outcomeFallbackCircuitOpen}
	OutcomeSkippedIneligible    = OutcomeKind{value: outcomeSkippedIneligible}
	OutcomeSkippedUnconfigured  = OutcomeKind{value: outcomeSkippedUnconfigured}
	OutcomeDeduplicated         = OutcomeKind{value: outcomeDeduplicated}
)

var outcomeKindNames = [...]string{
	outcomeComposed:             "composed",
	outcomeFallbackTimeout:      "fallback_timeout",
	outcomeFallbackGuard:        "fallback_guard",
	outcomeFallbackLengthBudget: "fallback_length_budget",
	outcomeFallbackError:        "fallback_error",
	outcomeFallbackCircuitOpen:  "fallback_circuit_open",
	outcomeSkippedIneligible:    "skipped_ineligible",
	outcomeSkippedUnconfigured:  "skipped_unconfigured",
	outcomeDeduplicated:         "deduplicated",
}

func AllOutcomeKinds() []OutcomeKind {
	return []OutcomeKind{
		OutcomeComposed,
		OutcomeFallbackTimeout,
		OutcomeFallbackGuard,
		OutcomeFallbackLengthBudget,
		OutcomeFallbackError,
		OutcomeFallbackCircuitOpen,
		OutcomeSkippedIneligible,
		OutcomeSkippedUnconfigured,
		OutcomeDeduplicated,
	}
}

func ParseOutcomeKind(raw string) (OutcomeKind, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := outcomeComposed; i <= outcomeDeduplicated; i++ {
		if outcomeKindNames[i] == norm {
			return OutcomeKind{value: i}, true
		}
	}
	return OutcomeKind{}, false
}

func (k OutcomeKind) Valid() bool {
	return k.value >= outcomeComposed && k.value <= outcomeDeduplicated
}
func (k OutcomeKind) IsFallback() bool {
	return k.value >= outcomeFallbackTimeout && k.value <= outcomeFallbackCircuitOpen
}
func (k OutcomeKind) IsSkipped() bool {
	return k.value == outcomeSkippedIneligible || k.value == outcomeSkippedUnconfigured
}
func (k OutcomeKind) String() string {
	if !k.Valid() {
		return ""
	}
	return outcomeKindNames[k.value]
}
func (k OutcomeKind) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("OutcomeKind", k.Valid(), k.String())
}
func (k *OutcomeKind) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("OutcomeKind", data, ParseOutcomeKind, k)
}

// --- FallbackReason ---

const (
	fallbackInvalid uint8 = iota
	fallbackNone
	fallbackTimeout
	fallbackGuard
	fallbackLengthBudget
	fallbackProviderError
	fallbackCircuitOpen
	fallbackEmptyOutput
	fallbackModelUnconfigured
)

// FallbackReason records the closed anonymous cause when Composer falls back to deterministic baseline.
type FallbackReason struct{ value uint8 }

var (
	FallbackNone              = FallbackReason{value: fallbackNone}
	FallbackTimeout           = FallbackReason{value: fallbackTimeout}
	FallbackGuard             = FallbackReason{value: fallbackGuard}
	FallbackLengthBudget      = FallbackReason{value: fallbackLengthBudget}
	FallbackProviderError     = FallbackReason{value: fallbackProviderError}
	FallbackCircuitOpen       = FallbackReason{value: fallbackCircuitOpen}
	FallbackEmptyOutput       = FallbackReason{value: fallbackEmptyOutput}
	FallbackModelUnconfigured = FallbackReason{value: fallbackModelUnconfigured}
)

var fallbackReasonNames = [...]string{
	fallbackNone:              "none",
	fallbackTimeout:           "timeout",
	fallbackGuard:             "guard",
	fallbackLengthBudget:      "length_budget",
	fallbackProviderError:     "provider_error",
	fallbackCircuitOpen:       "circuit_open",
	fallbackEmptyOutput:       "empty_output",
	fallbackModelUnconfigured: "model_unconfigured",
}

func AllFallbackReasons() []FallbackReason {
	return []FallbackReason{
		FallbackNone,
		FallbackTimeout,
		FallbackGuard,
		FallbackLengthBudget,
		FallbackProviderError,
		FallbackCircuitOpen,
		FallbackEmptyOutput,
		FallbackModelUnconfigured,
	}
}

func ParseFallbackReason(raw string) (FallbackReason, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := fallbackNone; i <= fallbackModelUnconfigured; i++ {
		if fallbackReasonNames[i] == norm {
			return FallbackReason{value: i}, true
		}
	}
	return FallbackReason{}, false
}

func (r FallbackReason) Valid() bool {
	return r.value >= fallbackNone && r.value <= fallbackModelUnconfigured
}
func (r FallbackReason) String() string {
	if !r.Valid() {
		return ""
	}
	return fallbackReasonNames[r.value]
}
func (r FallbackReason) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("FallbackReason", r.Valid(), r.String())
}
func (r *FallbackReason) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("FallbackReason", data, ParseFallbackReason, r)
}

// --- SnippetSource ---

const (
	snippetSourceInvalid uint8 = iota
	snippetSourceTodoNotes
	snippetSourceProjectMemory
	snippetSourceProjectSummary
	snippetSourceThreadHistory
	snippetSourceExplicitContext
)

// SnippetSource identifies the local runtime origin of a Context Pack decoding snippet.
type SnippetSource struct{ value uint8 }

var (
	SourceTodoNotes       = SnippetSource{value: snippetSourceTodoNotes}
	SourceProjectMemory   = SnippetSource{value: snippetSourceProjectMemory}
	SourceProjectSummary  = SnippetSource{value: snippetSourceProjectSummary}
	SourceThreadHistory   = SnippetSource{value: snippetSourceThreadHistory}
	SourceExplicitContext = SnippetSource{value: snippetSourceExplicitContext}
)

var snippetSourceNames = [...]string{
	snippetSourceTodoNotes:       "todo_notes",
	snippetSourceProjectMemory:   "project_memory",
	snippetSourceProjectSummary:  "project_summary",
	snippetSourceThreadHistory:   "thread_history",
	snippetSourceExplicitContext: "explicit_context",
}

func AllSnippetSources() []SnippetSource {
	return []SnippetSource{
		SourceTodoNotes,
		SourceProjectMemory,
		SourceProjectSummary,
		SourceThreadHistory,
		SourceExplicitContext,
	}
}

func ParseSnippetSource(raw string) (SnippetSource, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := snippetSourceTodoNotes; i <= snippetSourceExplicitContext; i++ {
		if snippetSourceNames[i] == norm {
			return SnippetSource{value: i}, true
		}
	}
	return SnippetSource{}, false
}

func (s SnippetSource) Valid() bool {
	return s.value >= snippetSourceTodoNotes && s.value <= snippetSourceExplicitContext
}
func (s SnippetSource) String() string {
	if !s.Valid() {
		return ""
	}
	return snippetSourceNames[s.value]
}
func (s SnippetSource) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("SnippetSource", s.Valid(), s.String())
}
func (s *SnippetSource) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("SnippetSource", data, ParseSnippetSource, s)
}

func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// --- DocOperation ---

const (
	docOpInvalid uint8 = iota
	docOpNew
	docOpFullDraft
	docOpPartialEdit
	docOpBlockReplace
	docOpMeetingNotes
	docOpTable
	docOpRawDump
)

// DocOperation classifies the document write operation so Decision Brief insertion activates ONLY
// for explicit new documents or full-draft writes and 100% bypasses partial edits, block replaces,
// meeting notes, tables, and raw dumps.
type DocOperation struct{ value uint8 }

var (
	DocOpNew          = DocOperation{value: docOpNew}
	DocOpFullDraft    = DocOperation{value: docOpFullDraft}
	DocOpPartialEdit  = DocOperation{value: docOpPartialEdit}
	DocOpBlockReplace = DocOperation{value: docOpBlockReplace}
	DocOpMeetingNotes = DocOperation{value: docOpMeetingNotes}
	DocOpTable        = DocOperation{value: docOpTable}
	DocOpRawDump      = DocOperation{value: docOpRawDump}
)

var docOperationNames = [...]string{
	docOpNew:          "new",
	docOpFullDraft:    "full_draft",
	docOpPartialEdit:  "partial_edit",
	docOpBlockReplace: "block_replace",
	docOpMeetingNotes: "meeting_notes",
	docOpTable:        "table",
	docOpRawDump:      "raw_dump",
}

func AllDocOperations() []DocOperation {
	return []DocOperation{
		DocOpNew,
		DocOpFullDraft,
		DocOpPartialEdit,
		DocOpBlockReplace,
		DocOpMeetingNotes,
		DocOpTable,
		DocOpRawDump,
	}
}

func ParseDocOperation(raw string) (DocOperation, bool) {
	norm := asciiLower(strings.TrimSpace(raw))
	for i := docOpNew; i <= docOpRawDump; i++ {
		if docOperationNames[i] == norm {
			return DocOperation{value: i}, true
		}
	}
	return DocOperation{}, false
}

func (o DocOperation) Valid() bool { return o.value >= docOpNew && o.value <= docOpRawDump }
func (o DocOperation) String() string {
	if !o.Valid() {
		return ""
	}
	return docOperationNames[o.value]
}
func (o DocOperation) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("DocOperation", o.Valid(), o.String())
}
func (o *DocOperation) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("DocOperation", data, ParseDocOperation, o)
}
