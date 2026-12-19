package models

import (
	"strings"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Terminal cooldown match modes for the assistant.model_terminal_cooldown setting.
const (
	// terminalCooldownMatchStrict trips only on explicit missing / unsupported / key-unauthorized wording. This is
	// the default: the broad classifier still labels generic "model ... invalid" answers as model-unavailable for
	// every other caller, but the cooldown must not stop a whole model on a wording this narrow.
	terminalCooldownMatchStrict = "strict"
	// terminalCooldownMatchBroad keeps the exact FailureModelUnavailable trigger set the cooldown had when it shipped.
	terminalCooldownMatchBroad = "broad"
)

// strictModelUnavailableWords is the cooling-only tightening of ai.modelFailureWords. It recognizes the strong
// "the model itself is gone / unsupported / inaccessible to this key" shapes and deliberately does not treat a bare
// invalid/unknown word somewhere after "model" as proof: "model output was invalid" must not trip it. The trigger
// additionally requires ai.IsModelUnavailable, so the parameter/effort refusals the classifier already keeps as
// FailureOther never reach this predicate.
var strictModelUnavailableWords = lazyre.New(`(?i)` +
	`model_not_found` + // OpenAI-style machine code, any nesting
	`|not_found_error` + // Anthropic missing-model type identifier carried by ai.LogReason
	`|model[^\n]{0,80}?\bnot\s+found\b` +
	`|model[^\n]{0,80}?does\s+not\s+exist` +
	`|model[^\n]{0,80}?\bnot\s+supported\b` +
	`|model[^\n]{0,40}?is\s+unsupported\b` +
	`|model[^\n]{0,80}?(?:is\s+)?(?:unavailable|not\s+available)[^\n]{0,40}?to\s+this\s+(?:api\s+)?key` +
	`|(?:unknown|invalid|unsupported)\s+model\b` + // adjective directly naming the model
	`|no\s+such\s+model` +
	`|knows\s+no\s+model`)

// normalizeCooldownText folds whitespace so line wraps and repeated spaces cannot hide a phrase.
func normalizeCooldownText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// strictTerminalCooldownText reports whether a classifier-positive error's text carries one of the strong
// model-unavailable shapes. It is a pure predicate so the wording table is fully pinned by tests.
func strictTerminalCooldownText(text string) bool {
	text = normalizeCooldownText(text)
	if text == "" {
		return false
	}
	return strictModelUnavailableWords.MatchString(text)
}

// terminalCooldownMatchText is the evidence the strict predicate reads: the sanitized structured gateway message
// plus the short machine identifier ai.LogReason already extracts (the error code/type, e.g. model_not_found). The
// raw response body is never used, so an echoed request cannot broaden the match. For plain-text/non-envelope answers
// LogReason is the error's own text. Matching only decides whether to cool; the owner notice is built separately from
// the sanitized summary.
func terminalCooldownMatchText(err error) string {
	return strings.TrimSpace(ai.GatewayErrorMessage(err) + " " + ai.LogReason(err))
}

// terminalCooldownTriggerAllowed decides whether a classifier-positive FailureModelUnavailable error may trip the
// cooldown under the configured match mode. Broad preserves the shipped behavior; strict adds the strong-word gate.
func terminalCooldownTriggerAllowed(err error, match string) bool {
	if err == nil || !ai.IsModelUnavailable(err) {
		return false
	}
	if match == terminalCooldownMatchBroad {
		return true
	}
	return strictTerminalCooldownText(terminalCooldownMatchText(err))
}

// normalizeTerminalCooldownMatch resolves a stored/requested mode to a known value; an empty or unknown value
// falls back to strict (the safe default). Route validation rejects unknown explicit values before persisting.
func normalizeTerminalCooldownMatch(match string) string {
	switch strings.TrimSpace(match) {
	case terminalCooldownMatchBroad:
		return terminalCooldownMatchBroad
	case terminalCooldownMatchStrict, "":
		return terminalCooldownMatchStrict
	default:
		return terminalCooldownMatchStrict
	}
}
