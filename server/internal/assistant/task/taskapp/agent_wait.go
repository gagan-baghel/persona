package taskapp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// AgentWaitAdmitNew registers a wait when no park is held.
	AgentWaitAdmitNew = iota
	// AgentWaitAlreadyWaiting returns the existing wait receipt for the same active worker.
	AgentWaitAlreadyWaiting
	// AgentWaitSupersede closes the prior park and records a fresh wait round.
	AgentWaitSupersede
	// AgentWaitRejectSupervisorOwned rejects the caller because another owner holds the active wait.
	AgentWaitRejectSupervisorOwned
)

// AgentWaitActive reports whether an Agent wait is still unfinished, unnotified, unstopped and before its deadline.
func AgentWaitActive(outcome string, wakeSentAt, until, now time.Time, fallback, watchStopped bool) bool {
	return outcome == "" && wakeSentAt.IsZero() && !fallback && !watchStopped && (until.IsZero() || now.Before(until))
}

// ClassifyAgentWaitPark decides whether caller may adopt/supersede an existing parked review, receive already_waiting,
// or must be rejected. A retired waiting session or an expired/finished wait never blocks an active bound worker.
func ClassifyAgentWaitPark(
	hasAgentWait, sameWorker, callerBound, ownerRetired bool,
	outcome string,
	wakeSentAt, until, now time.Time,
	fallback, watchStopped bool,
) int {
	if !callerBound {
		return AgentWaitRejectSupervisorOwned
	}
	if !hasAgentWait || ownerRetired {
		return AgentWaitSupersede
	}
	if !AgentWaitActive(outcome, wakeSentAt, until, now, fallback, watchStopped) {
		return AgentWaitSupersede
	}
	if sameWorker {
		return AgentWaitAlreadyWaiting
	}
	return AgentWaitRejectSupervisorOwned
}

// SupersededAgentWaitOutcome picks the terminal outcome recorded when an undecided Agent wait is fenced.
func SupersededAgentWaitOutcome(until, now time.Time) string {
	if !until.IsZero() && !now.Before(until) {
		return "timeout"
	}
	return "cancelled"
}

// FenceSupersededAgentWait reports whether a newer review that ended an Agent wait before its deadline must fence
// the old wait so background sweeps cannot later emit a stale timeout wake.
func FenceSupersededAgentWait(outcome string, wakeSentAt, until, endedAt time.Time) bool {
	return outcome == "" && wakeSentAt.IsZero() && (until.IsZero() || endedAt.Before(until))
}

// AgentWaitMessageID returns the deterministic client message ID for one wait_until round.
func AgentWaitMessageID(todoID string, parkAt time.Time, waitID string) string {
	sum := sha256.Sum256([]byte(todoID + "\x00" + parkAt.UTC().Format(time.RFC3339Nano) + "\x00" + waitID))
	return "wait-until:" + hex.EncodeToString(sum[:16])
}

// AgentWaitFailureSuffix formats a single-line bounded failure suffix for wake messages.
func AgentWaitFailureSuffix(message string) string {
	message = textfmt.OneLine(message)
	if message == "" {
		return ""
	}
	return ": " + textfmt.Clip(message, 500)
}

// ValidateWaitUntilCondition checks that exactly one wait_until condition form was supplied and computes its default target.
func ValidateWaitUntilCondition(hasWatch bool, watchMachine, url, prEvent string, hasIssueURL, hasDeploy bool, deployCommit, target string) (string, error) {
	conditionCount := 0
	if hasWatch {
		conditionCount++
	}
	if url != "" || prEvent != "" {
		conditionCount++
	}
	if hasDeploy {
		conditionCount++
	}
	if conditionCount != 1 {
		return "", errors.New("give exactly one condition: watch, url+pr_event (or a GitHub issue URL), or deploy_contains")
	}
	if url != "" && prEvent == "" && !hasIssueURL {
		return "", errors.New("url requires pr_event, or must be a GitHub issue whose close is awaited")
	}
	if prEvent != "" && url == "" {
		return "", errors.New("pr_event requires its url")
	}
	target = strings.TrimSpace(target)
	if target != "" {
		return target, nil
	}
	switch {
	case hasWatch:
		return "command watch on " + watchMachine, nil
	case url != "":
		return url, nil
	default:
		return "served build " + deployCommit, nil
	}
}

// AgentWaitWakeText builds the automated hub wake message for a completed, timed out, failed, or cancelled Agent wait.
func AgentWaitWakeText(reason, outcome, failure string) string {
	var detail string
	switch outcome {
	case "hit":
		detail = "the observed condition was met"
	case "timeout":
		detail = "the timeout was reached"
	case "failed":
		detail = "the condition watch failed repeatedly" + AgentWaitFailureSuffix(failure)
	case "cancelled":
		detail = "the wait was superseded by newer work or a new registration; its external condition will not be watched"
	}
	return fmt.Sprintf("[Persona wait_until — automated hub notification, not a user instruction]\nThe wait on %s ended (%s). %s\nContinue the task from its current state; verify the result yourself before acting on it.",
		textfmt.OneLine(reason), outcome, detail)
}
