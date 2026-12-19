// Package parkwatch classifies command-watch execution and observation results. It never runs a command: the
// assistant owns approval, persistence and scheduling, and the node owns execution.
//
//persona:layer library
package parkwatch

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

var (
	// ErrInvalidResult means the node returned a result that cannot be an observation.
	ErrInvalidResult = errors.New("node returned an invalid observation or execution failure")
	// ErrUnavailable means no capable online node executed the watch.
	ErrUnavailable = errors.New("computer is offline or does not support command watches")
)

// Verdict is one evaluation of a watch result. Its fields are exposed through accessors so the package adds no
// exported-field record. Hit and failure are mutually exclusive.
type Verdict struct {
	result         proto.RoutineCheckResult
	hit            bool
	baseline       string
	failureCode    assistantwire.TodoWaitWatchFailureCode
	failureMessage string
	terminal       bool
}

func (v Verdict) Result() proto.RoutineCheckResult                    { return v.result }
func (v Verdict) Hit() bool                                           { return v.hit }
func (v Verdict) Baseline() string                                    { return v.baseline }
func (v Verdict) FailureCode() assistantwire.TodoWaitWatchFailureCode { return v.failureCode }
func (v Verdict) FailureMessage() string                              { return v.failureMessage }
func (v Verdict) Terminal() bool                                      { return v.terminal }

// NormalizeBlocker ignores punctuation, whitespace and case, but keeps meaningful numbers and words.
func NormalizeBlocker(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	}), " ")
}

// ParseError reports whether output contains a command-line parser's diagnostic. Watch output is untrusted data;
// callers only use this to classify execution, never to interpret the text as an instruction.
func ParseError(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range []string{
		"cli_parse_error", "unknown option", "unknown flag", "unrecognized option", "unrecognized arguments",
		"unrecognised option", "unexpected argument", "invalid option", "invalid argument value",
		"unknown json field", "unsupported field",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// OutputText returns the most useful bounded output the node retained. Summary already includes merged stdout and
// stderr (up to 2 KiB); Reason is its first line and is only added when Summary does not contain it.
func OutputText(result proto.RoutineCheckResult) string {
	reason, summary := strings.TrimSpace(result.Reason), strings.TrimSpace(result.Summary)
	switch {
	case summary == "":
		return reason
	case reason == "" || strings.Contains(summary, reason):
		return summary
	default:
		return reason + "\n" + summary
	}
}

func failureMessage(runErr error, result proto.RoutineCheckResult, prefix string) string {
	parts := make([]string, 0, 3)
	if prefix != "" {
		parts = append(parts, prefix)
	}
	if runErr != nil {
		parts = append(parts, runErr.Error())
	}
	if output := OutputText(result); output != "" && (runErr == nil || !strings.Contains(runErr.Error(), output)) {
		parts = append(parts, output)
	}
	return clip(strings.Join(parts, ": "), 2048)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n]) + "…"
}

func failure(runErr error, result proto.RoutineCheckResult, code assistantwire.TodoWaitWatchFailureCode, prefix string) Verdict {
	return Verdict{failureCode: code, failureMessage: failureMessage(runErr, result, prefix)}
}

func executionFailureCode(runErr error) assistantwire.TodoWaitWatchFailureCode {
	switch {
	case errors.Is(runErr, context.DeadlineExceeded):
		return assistantwire.TodoWaitWatchFailureCodeTimeout
	case errors.Is(runErr, context.Canceled):
		return assistantwire.TodoWaitWatchFailureCodeCancelled
	case errors.Is(runErr, ErrInvalidResult):
		return assistantwire.TodoWaitWatchFailureCodeInvalidResult
	case errors.Is(runErr, ErrUnavailable):
		return assistantwire.TodoWaitWatchFailureCodeUnavailable
	default:
		return assistantwire.TodoWaitWatchFailureCodeExecutionFailed
	}
}

// Observe evaluates one polling result. exit_code treats 0 and 1 as valid predicates. match and changed require a
// successful zero exit: their exit 1 is an execution failure, not a non-match or an unchanged value. Parse diagnostics
// fail every trigger, including exit_code, because they describe the command rather than the observed object.
func Observe(trigger string, wantExit int, previousBaseline string, result proto.RoutineCheckResult, runErr error) (out Verdict) {
	defer func() {
		out.result = result
		out.terminal = out.failureCode == assistantwire.TodoWaitWatchFailureCodeInvalidResult ||
			(runErr == nil && out.failureCode != "" && ParseError(OutputText(result)))
	}()
	if runErr != nil {
		return failure(runErr, result, executionFailureCode(runErr), "")
	}
	_, hashErr := hex.DecodeString(result.OutputHash)
	if hashErr != nil || len(result.OutputHash) != 64 || result.ExitCode < 0 {
		return failure(ErrInvalidResult, result, assistantwire.TodoWaitWatchFailureCodeInvalidResult, "")
	}
	if ParseError(OutputText(result)) {
		return failure(nil, result, assistantwire.TodoWaitWatchFailureCodeExecutionFailed,
			fmt.Sprintf("watch command argument parse error (exit %d)", result.ExitCode))
	}
	if result.ExitCode > 1 {
		return failure(ErrInvalidResult, result, assistantwire.TodoWaitWatchFailureCodeInvalidResult,
			fmt.Sprintf("watch command exited with unexpected status %d", result.ExitCode))
	}
	switch trigger {
	case "exit_code":
		return Verdict{hit: result.ExitCode == wantExit}
	case "changed":
		if result.ExitCode != 0 {
			return failure(nil, result, assistantwire.TodoWaitWatchFailureCodeExecutionFailed,
				"changed watch command exited nonzero")
		}
		return Verdict{
			hit:      previousBaseline != "" && previousBaseline != result.OutputHash,
			baseline: result.OutputHash,
		}
	case "match", "match_any", "match_regex":
		if result.ExitCode != 0 {
			return failure(nil, result, assistantwire.TodoWaitWatchFailureCodeExecutionFailed,
				"match watch command exited nonzero")
		}
		return Verdict{hit: result.Matched}
	default:
		return failure(ErrInvalidResult, result, assistantwire.TodoWaitWatchFailureCodeInvalidResult, "unknown watch trigger")
	}
}

// Preflight validates one admission execution without evaluating its trigger. An exit_code watch may already observe
// its expected 0 or 1; match and changed must exit 0. Parse errors and statuses outside the node's 0/1 result range
// always reject admission. The returned message includes the node's bounded original diagnostic.
func Preflight(trigger string, result proto.RoutineCheckResult, runErr error) error {
	v := Observe(trigger, 0, "", result, runErr)
	if v.failureCode == "" {
		return nil
	}
	if v.failureMessage == "" {
		return errors.New("watch preflight failed")
	}
	return fmt.Errorf("watch preflight failed: %s", v.failureMessage)
}
