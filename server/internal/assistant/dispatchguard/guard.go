// Package dispatchguard contains deterministic prerequisites for task dispatch: receipt wording, prompt to-do
// references and queue-age decisions. It performs no I/O and does not decide semantic duplicate-work similarity.
//
//persona:layer library
package dispatchguard

import (
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// QueueReminderAfter is how long a dispatch may remain queued before its supervisor gets one notice.
const QueueReminderAfter = 15 * time.Minute

// BlockerLabel uses the title and exact ID when both are known, and only the ID otherwise.
func BlockerLabel(id, title string) string {
	id = strings.TrimSpace(id)
	title = strings.TrimSpace(title)
	if title == "" {
		return id
	}
	if id == "" {
		return fmt.Sprintf("%q", title)
	}
	return fmt.Sprintf("%q (%s)", title, id)
}

// QueuedReceipt is the truthful automatic-dispatch line for a task with a saved queue. Empty blocker labels fall
// back to the queue's current reason (workspace, placement, request gate, and so on).
func QueuedReceipt(title, queueReason string, blockerLabels []string) string {
	waiting := make([]string, 0, len(blockerLabels))
	seen := map[string]bool{}
	for _, label := range blockerLabels {
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		waiting = append(waiting, label)
	}
	detail := strings.Join(waiting, ", ")
	if detail == "" {
		detail = strings.TrimSpace(queueReason)
	}
	if detail == "" {
		detail = "the dispatch queue"
	}
	return fmt.Sprintf("- %s: queued: waiting for %s; no Agent start was initiated.", title, detail)
}

// QueueReminderDue reports whether one continuous queue episode has lasted longer than the threshold. QueuedAt zero
// is legacy/unknown and must not produce a reminder from the zero time.
func QueueReminderDue(queuedAt time.Time, now time.Time) bool {
	return !queuedAt.IsZero() && now.Sub(queuedAt) > QueueReminderAfter
}

// WaitingOnShell reports a finished turn whose only activity is a node-confirmed shell wait.
// The raw node row has BackgroundWaiting, while a projected row also has BackgroundWorking.
func WaitingOnShell(s proto.Session) bool {
	if !s.BackgroundWaiting || s.BackgroundStalledSince != 0 || otherWork(s) {
		return false
	}
	waiting := false
	for b := range s.BlockingBackground() {
		if b.Kind != proto.BackgroundTaskKindShell || b.EndedAt != nil || b.Status != "" {
			return false
		}
		waiting = true
	}
	return waiting
}

// Executing reports whether a live session has work that blocks an evidenced external park.
func Executing(s proto.Session) bool {
	if WaitingOnShell(s) {
		return false
	}
	if s.BackgroundWorking || otherWork(s) {
		return true
	}
	for b := range s.BlockingBackground() {
		if b.EndedAt == nil && b.Status == "" {
			return true // running entries have no terminal status or EndedAt; retained entries do
		}
	}
	return false
}

func otherWork(s proto.Session) bool {
	if s.Starting || s.Status == proto.StatusWorking || s.State == proto.StateWorking && !s.BackgroundWorking || len(s.Queued) > 0 {
		return true
	}
	for _, a := range s.Subagents {
		if a.Running {
			return true
		}
	}
	for _, w := range s.Workflows {
		if w.Running {
			return true
		}
	}
	return false
}

var todoIDPattern = lazyre.New(`\btodo_[A-Za-z0-9]{6,64}\b`)

// PromptTodoIDs returns unique syntactically valid to-do IDs in first-seen order. Callers must still resolve every ID
// against the accessible store; a prompt can mention a dependency or another task as context.
func PromptTodoIDs(prompt string) []string {
	matches := todoIDPattern.FindAllString(prompt, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, id := range matches {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
