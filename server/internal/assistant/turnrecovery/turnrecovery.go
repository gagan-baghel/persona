// Package turnrecovery holds the pure rules for recovering stopped turns: reading the words of turn errors an agent
// runtime vouches for with a structured code (proto.TurnErrorRuntimeStepDesync, #18239, continued once per input;
// proto.TurnErrorUpstreamInvalidArgument, bounded 1+1 recovery under autonomous only and stopped at once in the default
// tier; docs/assistant/agent-work.md "Runtime step desync" and "Upstream invalid argument"), deciding bounded continues
// and same-launcher alternative model selection, and computing wake/limit backoff schedules.
//
//persona:layer library
package turnrecovery

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	// desyncError is the start of the runtime's own words for a desync (Work.Wait keeps them, clipped). Besides the
	// cancelled variant, two agy processes running one conversation end it with the expected step already run (got
	// status CORTEX_STEP_STATUS_DONE) or replaced (got CORTEX_STEP_TYPE_PLANNER_RESPONSE).
	desyncError = lazyre.New(`^agent executor error: expected (?:pending )?tool step at index \d+, got (?:status CORTEX_STEP_STATUS_[A-Z_]+|CORTEX_STEP_TYPE_[A-Z_]+)\b`)
	// desyncCancelled is the variant where the runtime cancelled the queued steps: only then are tools named as not run.
	desyncCancelled = lazyre.New(`^agent executor error: expected (?:pending )?tool step at index \d+, got status CORTEX_STEP_STATUS_CANCELL?ED\b`)
	// notRun is the names of the tool steps that did not run, as the runtime appends them to the error: names only.
	notRun = lazyre.New(`\(not run: ([\w.:-]{1,80}(?:, [\w.:-]{1,80}){0,7})\)$`)
	// bareInvalidArgument is the service's bare 400 as the Antigravity runtime words it (its whole generic message,
	// nothing naming a cause), with the planned tool steps it names as not run when it names them.
	bareInvalidArgument = lazyre.New(`^(?:INVALID_ARGUMENT \(code 400\): )?Request contains an invalid argument\.?(?: \(not run: [\w.:-]{1,80}(?:, [\w.:-]{1,80}){0,7}\))?$`)
	// bareInvalidArgumentClipped is a bare 400 whose "(not run: ...)" tool list was clipped by textfmt.Clip when stored
	// in Work.Wait (past 200 runes, ending in "…"). It stays anchored to the bare-400 prefix and "(not run: " tool-name
	// syntax so cause-bearing 400 errors clipped with "…" never match.
	bareInvalidArgumentClipped = lazyre.New(`^(?:INVALID_ARGUMENT \(code 400\): )?Request contains an invalid argument\.? \(not run: [\w.:-]{1,80}(?:, [\w.:-]{1,80})*(?:, ?)?…$`)
)

// DesyncWords: text is the runtime's words for a runtime step desync.
func DesyncWords(text string) bool { return desyncError.MatchString(strings.TrimSpace(text)) }

// DesyncCollision: the desync is not the cancelled variant, so a step may have run twice or out of order and the
// continuation asks the model to check what already happened before it repeats anything.
func DesyncCollision(text string) bool {
	return DesyncWords(text) && !desyncCancelled.MatchString(strings.TrimSpace(text))
}

// DesyncTools: the tool names the runtime listed as not run, nil when it listed none or the desync is not the
// cancelled variant (a tool another executor ran must never be called not run).
func DesyncTools(text string) []string {
	text = strings.TrimSpace(text)
	if !desyncCancelled.MatchString(text) {
		return nil
	}
	if m := notRun.FindStringSubmatch(text); m != nil {
		return strings.Split(m[1], ", ")
	}
	return nil
}

// InvalidArgumentWords: text is the runtime's words for the service's bare generic 400 and nothing more. Any other
// words (a context or token limit, a picture, a sign-in, a cancel, another status) name a cause the user must see to.
func InvalidArgumentWords(text string) bool {
	return bareInvalidArgument.MatchString(strings.TrimSpace(text))
}

// InvalidArgumentWaitWords reports whether stored Work.Wait text represents a bare generic 400, either in full or
// clipped inside its "(not run: ...)" tool list with a trailing ellipsis ("…") as textfmt.Clip stores it.
func InvalidArgumentWaitWords(text string) bool {
	text = strings.TrimSpace(text)
	return bareInvalidArgument.MatchString(text) || bareInvalidArgumentClipped.MatchString(text)
}
