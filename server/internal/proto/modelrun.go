package proto

import (
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/aiwire"
)

// model.run: one request of an API purpose answered by a launcher's CLI run headless on a computer
// (docs/assistant/model-config.md "Running API purposes on a launcher", docs/protocol/protocol.md "hub ↔ node RPC").

// MethodModelRun is the node method.
const MethodModelRun = "model.run"

// ModelRunEffortVocab is one family's headless model.run effort vocabulary:
// the canonical effort ids it accepts (weakest first) and whether the "auto"
// selection is valid. Levels carries the closed DriverEffortLevel set so a
// vocabulary cannot name an arbitrary string at compile time. The zero value is
// the Claude-Code-compatible default.
type ModelRunEffortVocab struct {
	Levels    []DriverEffortLevel
	AllowAuto bool
}

// typedEffortLevels projects the canonical string word lists (EffortLevels /
// CodexEffortLevels stay []string because many CLI and projection callers use
// them as plain words) onto the closed DriverEffortLevel enum. Every source id
// is canonical, so the closed parse never collapses one to Unknown.
func typedEffortLevels(ids []string) []DriverEffortLevel {
	out := make([]DriverEffortLevel, len(ids))
	for i, id := range ids {
		out[i] = ParseDriverEffortLevel(id)
	}
	return out
}

// modelRunEffortVocabs is the dependency-free per-family effort table for the
// model.run contract. proto is the wire-vocabulary layer and cannot import
// agentexec (agentexec imports proto), so this table is the low-level fact the
// agentexec/builtin DriverDescriptor projects its Vocabulary.EffortLevels and
// AllowAutoEffort from. Live control-plane and node callers query the built-in
// descriptor first; ValidModelRunEffort stays as the compatibility predicate
// and the fallback for families without a descriptor (cursor).
var modelRunEffortVocabs = map[string]ModelRunEffortVocab{
	"codex":  {Levels: typedEffortLevels(CodexEffortLevels), AllowAuto: true},
	"traex":  {Levels: typedEffortLevels(CodexEffortLevels)},
	"cursor": {Levels: typedEffortLevels(CodexEffortLevels)},
	"agy":    {Levels: typedEffortLevels(EffortLevels)},
}

// ModelRunEffortVocabulary returns the effort vocabulary for agent. An unknown
// or empty agent resolves to the Claude-Code-compatible default (the five
// EffortLevels plus "auto").
func ModelRunEffortVocabulary(agent string) ModelRunEffortVocab {
	if v, ok := modelRunEffortVocabs[agent]; ok {
		return v
	}
	return ModelRunEffortVocab{Levels: typedEffortLevels(EffortLevels), AllowAuto: true}
}

// ValidModelRunEffort is the node's vocabulary for a local model selection.
// It is the retained compatibility predicate; new callers resolve the family's
// DriverDescriptor and call its effort capability query instead.
func ValidModelRunEffort(agent, effort string) bool {
	if effort == "" {
		return true
	}
	v := ModelRunEffortVocabulary(agent)
	return (v.AllowAuto && effort == "auto") || slices.Contains(v.Levels, ParseDriverEffortLevel(effort))
}

// model.run's error codes (rpc.Error.Code), for the manager to say in the user's language.
const (
	CodeModelRunTimeout   = "model_run_timeout"    // no answer within timeout_ms
	CodeModelRunLoggedOut = "model_run_logged_out" // the CLI is not logged in there
	CodeModelRunQuota     = "model_run_quota"      // the CLI's account quota or usage limit is reached
	CodeModelRunRateLimit = "model_run_rate_limit" // the CLI was throttled (HTTP 429 or rate limit)
)

// ModelRunParams are model.run's params. System and Prompt are the request's text: the node neither keeps nor logs them.
type ModelRunParams struct {
	Launcher       string              `json:"launcher"`
	Configured     bool                `json:"configured,omitempty"`      // the manager vouches for a launcher its config names (launchers.* "configured")
	Model          string              `json:"model,omitempty"`           // "": the launcher's own
	Effort         string              `json:"effort,omitempty"`          // "": the launcher's own
	EffortOptional bool                `json:"effort_optional,omitempty"` // best-effort lowering (e.g. DisableThinking / "off"); skip if the model lacks it
	Orchestrator   *OrchestratorConfig `json:"orchestrator,omitempty"`
	System         string              `json:"system,omitempty"`
	Prompt         string              `json:"prompt"`
	TimeoutMS      int64               `json:"timeout_ms,omitempty"` // the whole run, waiting for a slot included; the node caps it
}

// ModelRunAnswer is the final text, model and usage reported by the CLI.
type ModelRunAnswer struct {
	Text      string       `json:"text"`
	Model     string       `json:"model,omitempty"`
	Usage     aiwire.Usage `json:"usage,omitzero"`
	Truncated bool         `json:"truncated,omitempty"`
	Refused   bool         `json:"refused,omitempty"`
}

// A CLI can end a run normally with its own error where the answer would be. agy streams an account or service error
// as the whole answer (e.g. "⚠ RESOURCE_EXHAUSTED (code 429): Individual quota reached. Resets in 118h.", a multi-line
// or code-less "⚠ STATUS: ..." error, or a known stream/execution termination sentinel), and the run still ends in
// success. That output is no answer (#18444, #22224): taken as one, a used-up quota or broken turn counted as an
// answered call, a JSON purpose then failed with "no JSON object in reply", and the connection test passed with the
// error as its answer.

// What a CLI's error line says went wrong (CLIErrorKind).
const (
	CLIErrorQuota     = "quota"      // the account's quota is used up
	CLIErrorSignedOut = "signed_out" // the account is signed out, or its sign-in was refused
	CLIErrorOther     = "error"      // any other status the CLI reported in place of an answer
)

// Compiled on first use; a contract depends on the standard library only, so not internal/lazyre.
var (
	// cliErrorStatus matches agy's streamed status error: "⚠ STATUS (code NNN): ..." or "⚠ STATUS: ...",
	// single-line or multi-line. STATUS is uppercase (2+ chars) so prose warnings such as "⚠ Careful: ..." do not match.
	cliErrorStatus = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?s)^⚠\x{FE0F}? ([A-Z][A-Z_]+)(?: \(code (\d{3})\))?: (.+)$`)
	})
	// Without a status, only a complete warning line counts. An answer may discuss the same quota.
	cliQuotaLine = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^(?:⚠\x{FE0F}? |RESOURCE_EXHAUSTED(?: \(code 429\))?: )((?:Individual|Third-party) quota reached(?:\.[^\r\n]*)?)$`)
	})
	cliVerificationRequiredLine = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?i)^(?:⚠\x{FE0F}?\s+)?(Verification Required(?:\.?|:\s*[^\r\n]+))$`)
	})
	// cliErrorPrefix matches agy's non-status warning errors ("⚠ Error: ...", "⚠ API error: ..."), single- or multi-line.
	cliErrorPrefix = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?is)^⚠\x{FE0F}?\s+(?:api )?error:\s*(.+)$`)
	})
	// cliErrorStreamInterrupted matches agy's known stream-interrupted sentinel strings (with or without a leading "⚠ ").
	cliErrorStreamInterrupted = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?is)^(?:⚠\x{FE0F}?\s+)?(api error:\s*the stream was interrupted\b.*|the stream was interrupted\.?(?:\s+please continue\b.*)?)$`)
	})
	// cliErrorExecTerminated matches agy's execution-terminated sentinel string (with or without a leading "⚠ ").
	cliErrorExecTerminated = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`(?is)^(?:⚠\x{FE0F}?\s+)?(agent execution terminated due to error(?:\.?$|:\s*.+$))`)
	})
)

func classifyCLIError(status, code, words string) (string, string) {
	words = strings.TrimSpace(words)
	low := strings.ToLower(words)
	switch {
	case status == "RESOURCE_EXHAUSTED", code == "429", strings.Contains(low, "quota"), strings.Contains(low, "resource_exhausted"):
		return CLIErrorQuota, words
	case status == "UNAUTHENTICATED", code == "401", strings.Contains(low, "unauthenticated"), strings.Contains(low, "verification required"):
		return CLIErrorSignedOut, words
	}
	return CLIErrorOther, words
}

// CLIErrorKind says what a run's whole answer reports when it is the CLI's error output instead of an answer, and the
// words that follow the status in it; kind is "" for an answer. Only the whole text counts: an answer that quotes
// such a line, or a JSON object holding one, is an answer.
func CLIErrorKind(text string) (kind, words string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", ""
	}
	if m := cliErrorStatus().FindStringSubmatch(trimmed); m != nil {
		return classifyCLIError(m[1], m[2], m[3])
	}
	if m := cliQuotaLine().FindStringSubmatch(trimmed); m != nil {
		return CLIErrorQuota, m[1]
	}
	if m := cliVerificationRequiredLine().FindStringSubmatch(trimmed); m != nil {
		return CLIErrorSignedOut, strings.TrimSpace(m[1])
	}
	if m := cliErrorStreamInterrupted().FindStringSubmatch(trimmed); m != nil {
		return CLIErrorOther, strings.TrimSpace(m[1])
	}
	if m := cliErrorExecTerminated().FindStringSubmatch(trimmed); m != nil {
		return CLIErrorOther, strings.TrimSpace(m[1])
	}
	if m := cliErrorPrefix().FindStringSubmatch(trimmed); m != nil {
		return classifyCLIError("", "", m[1])
	}
	return "", ""
}
