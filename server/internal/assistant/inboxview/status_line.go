package inboxview

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	statusDetailMaxRunes = 80
	statusLeaderMaxRunes = 32
	statusLineMaxRunes   = 120
)

// FormatTaskStatusLine renders a concise single-line localized task progress summary.
// On non-terminal tasks it prefers Task Workspace rolling progress unless superseded by newer
// Core Task progress; when unavailable (Pure Core, no rolling progress row, or stale snapshot)
// or when the Core Task is terminal, it degrades to Core Task phase, wait, and idle state.
func FormatTaskStatusLine(
	lang i18n.Lang,
	task assistantwire.TaskSummary,
	ws db.TaskWorkspaceProgressRow,
	leaderName string,
) string {
	return formatTaskStatusLine(lang, task, EffectiveWorkspaceProgress(task, ws, time.Time{}), leaderName)
}

func formatTaskStatusLine(
	lang i18n.Lang,
	task assistantwire.TaskSummary,
	effectiveWS db.TaskWorkspaceProgressRow,
	leaderName string,
) string {
	terminal := isTerminalTaskPhase(task.Phase)
	var status string
	if !terminal {
		if state := assistantwire.TaskProgressState(strings.TrimSpace(effectiveWS.ProgressState)); state.Valid() {
			status = formatWorkspaceStatus(lang, state, effectiveWS.ProgressSummary, effectiveWS.ProgressOn)
		}
	}
	if status == "" {
		status = formatCoreTaskStatus(lang, task)
	}
	if status == "" {
		return ""
	}
	if !terminal {
		if leader := textfmt.OneLine(leaderName); leader != "" {
			status = i18n.T(lang, "assistant-inbox.task_status_with_leader", i18n.Args{
				"leader": i18n.Verbatim(textfmt.Clip(leader, statusLeaderMaxRunes)),
				"status": i18n.Verbatim(status),
			})
		}
	}
	return textfmt.Clip(textfmt.OneLine(status), statusLineMaxRunes)
}

func isTerminalTaskPhase(phase assistantwire.CoreTaskPhase) bool {
	return phase == assistantwire.CoreTaskPhaseDone || phase == assistantwire.CoreTaskPhaseCancelled
}

// FormatTaskReceiptStatus renders the status a to-do/task write receipt reports, in the same words the Tasks list row
// shows to the owner: the Core phase as its state word followed by the recorded wait reason. It deliberately keeps the
// phase word ("Waiting") rather than substituting the wait kind ("Waiting externally"), so the assistant can quote the
// receipt as the page status without re-querying the API (#27785, N18). The language is supplied by the caller; write
// receipts use canonical English and the assistant relays it in the conversation language.
func FormatTaskReceiptStatus(lang i18n.Lang, task assistantwire.TaskSummary) string {
	if task.Phase == assistantwire.CoreTaskPhaseWaiting {
		label := i18n.T(lang, "assistant-inbox.task_phase_waiting")
		// The Tasks row prefers the blocking prerequisite titles over the free-text reason and kind label.
		if detail := blockedByDetail(lang, task.Wait); detail != "" {
			return taskStatusDetailLine(lang, label, detail)
		}
		if task.Wait != nil {
			if reason := textfmt.OneLine(string(task.Wait.Reason)); reason != "" {
				return taskStatusDetailLine(lang, label, textfmt.Clip(reason, statusDetailMaxRunes))
			}
			// No free-text reason: the row's second word is the kind label (e.g. "Waiting externally").
			if task.Wait.Kind.Valid() {
				if detail := waitKindLabel(lang, task.Wait.Kind); detail != "" && detail != label {
					return taskStatusDetailLine(lang, label, detail)
				}
			}
		}
		return label
	}
	return FormatTaskStatusLine(lang, task, db.TaskWorkspaceProgressRow{}, "")
}

// taskStatusDetailLine renders "{state} · {detail}" clipped to the receipt's single-line budget.
func taskStatusDetailLine(lang i18n.Lang, state, detail string) string {
	return textfmt.Clip(i18n.T(lang, "assistant-inbox.task_status_detail", i18n.Args{
		"state":  state,
		"detail": i18n.Verbatim(textfmt.Clip(detail, statusDetailMaxRunes)),
	}), statusLineMaxRunes)
}

// blockedByDetail renders the Tasks row's blocker wording for the titled prerequisites, or "" when there is none.
func blockedByDetail(lang i18n.Lang, wait *assistantwire.CoreTaskWait) string {
	if wait == nil || len(wait.BlockedBy) == 0 {
		return ""
	}
	titled := make([]assistantwire.CoreTaskPrerequisite, 0, len(wait.BlockedBy))
	for _, b := range wait.BlockedBy {
		if title := textfmt.OneLine(b.Title); title != "" {
			b.Title = title
			titled = append(titled, b)
		}
	}
	if len(titled) == 0 {
		return ""
	}
	first := textfmt.Clip(titled[0].Title, statusDetailMaxRunes)
	if len(titled) == 1 {
		return i18n.T(lang, "assistant-inbox.task_blocked_by", i18n.Args{"title": i18n.Verbatim(first)})
	}
	return i18n.T(lang, "assistant-inbox.task_blocked_by_more", i18n.Args{
		"title": i18n.Verbatim(first),
		"count": len(titled) - 1,
	})
}

func formatWorkspaceStatus(lang i18n.Lang, state assistantwire.TaskProgressState, summary, on string) string {
	label := progressStateLabel(lang, state)
	detail := textfmt.OneLine(summary)
	if detail == "" {
		detail = textfmt.OneLine(on)
	}
	if detail == "" {
		return label
	}
	return i18n.T(lang, "assistant-inbox.task_status_detail", i18n.Args{
		"state":  label,
		"detail": i18n.Verbatim(textfmt.Clip(detail, statusDetailMaxRunes)),
	})
}

func formatCoreTaskStatus(lang i18n.Lang, task assistantwire.TaskSummary) string {
	switch task.Phase {
	case assistantwire.CoreTaskPhaseDone:
		return i18n.T(lang, "assistant-inbox.task_phase_done")
	case assistantwire.CoreTaskPhaseCancelled:
		return i18n.T(lang, "assistant-inbox.task_phase_cancelled")
	case assistantwire.CoreTaskPhaseWorking:
		return i18n.T(lang, "assistant-inbox.task_phase_working")
	case assistantwire.CoreTaskPhasePendingReview:
		return i18n.T(lang, "assistant-inbox.task_phase_pending_review")
	case assistantwire.CoreTaskPhaseNeedsYou:
		label := i18n.T(lang, "assistant-inbox.task_phase_needs_you")
		return withWaitDetail(lang, label, task.Wait)
	case assistantwire.CoreTaskPhaseWaiting:
		label := i18n.T(lang, "assistant-inbox.task_phase_waiting")
		if task.Wait != nil && task.Wait.Kind.Valid() {
			label = waitKindLabel(lang, task.Wait.Kind)
		}
		return withWaitDetail(lang, label, task.Wait)
	case assistantwire.CoreTaskPhaseIdle:
		if task.Idle != nil && task.Idle.Reason.Valid() {
			return idleReasonLabel(lang, task.Idle.Reason)
		}
		return i18n.T(lang, "assistant-inbox.task_phase_idle")
	default:
		return ""
	}
}

func withWaitDetail(lang i18n.Lang, label string, wait *assistantwire.CoreTaskWait) string {
	if wait == nil {
		return label
	}
	detail := textfmt.OneLine(string(wait.Reason))
	if detail == "" {
		return label
	}
	return i18n.T(lang, "assistant-inbox.task_status_detail", i18n.Args{
		"state":  label,
		"detail": i18n.Verbatim(textfmt.Clip(detail, statusDetailMaxRunes)),
	})
}

func progressStateLabel(lang i18n.Lang, state assistantwire.TaskProgressState) string {
	switch state {
	case assistantwire.TaskProgressWorking:
		return i18n.T(lang, "assistant-inbox.task_progress_working")
	case assistantwire.TaskProgressWaitingOnYou:
		return i18n.T(lang, "assistant-inbox.task_progress_waiting_on_you")
	case assistantwire.TaskProgressDoneForReview:
		return i18n.T(lang, "assistant-inbox.task_progress_done_for_review")
	case assistantwire.TaskProgressStuck:
		return i18n.T(lang, "assistant-inbox.task_progress_stuck")
	default:
		return ""
	}
}

func idleReasonLabel(lang i18n.Lang, reason assistantwire.CoreTaskIdleReason) string {
	switch reason {
	case assistantwire.CoreTaskIdleReasonNotStarted:
		return i18n.T(lang, "assistant-inbox.task_idle_not_started")
	case assistantwire.CoreTaskIdleReasonQueued:
		return i18n.T(lang, "assistant-inbox.task_idle_queued")
	case assistantwire.CoreTaskIdleReasonStartFailed:
		return i18n.T(lang, "assistant-inbox.task_idle_start_failed")
	case assistantwire.CoreTaskIdleReasonFinished:
		return i18n.T(lang, "assistant-inbox.task_idle_finished")
	case assistantwire.CoreTaskIdleReasonStopped:
		return i18n.T(lang, "assistant-inbox.task_idle_stopped")
	case assistantwire.CoreTaskIdleReasonComputerOffline:
		return i18n.T(lang, "assistant-inbox.task_idle_computer_offline")
	default:
		return i18n.T(lang, "assistant-inbox.task_phase_idle")
	}
}

func waitKindLabel(lang i18n.Lang, kind assistantwire.TaskWaitKind) string {
	switch kind {
	case assistantwire.TaskWaitKindUser:
		return i18n.T(lang, "assistant-inbox.task_wait_user")
	case assistantwire.TaskWaitKindExternal:
		return i18n.T(lang, "assistant-inbox.task_wait_external")
	case assistantwire.TaskWaitKindDependency:
		return i18n.T(lang, "assistant-inbox.task_wait_dependency")
	case assistantwire.TaskWaitKindDate:
		return i18n.T(lang, "assistant-inbox.task_wait_date")
	case assistantwire.TaskWaitKindAgent:
		return i18n.T(lang, "assistant-inbox.task_wait_agent")
	case assistantwire.TaskWaitKindUsageLimit:
		return i18n.T(lang, "assistant-inbox.task_wait_usage_limit")
	case assistantwire.TaskWaitKindParked:
		return i18n.T(lang, "assistant-inbox.task_wait_parked")
	default:
		return i18n.T(lang, "assistant-inbox.task_phase_waiting")
	}
}

// PrimaryConfirmedTaskStatusLine selects the most urgent confirmed linked task's StatusLine using a
// deterministic 5-tier priority order aligned across Web, HarmonyOS, and Feishu surfaces:
//  1. Ignore non-confirmed links (suggested or unknown; empty LinkState is treated as confirmed for
//     N-1 compatibility) and blank StatusLine entries.
//  2. Non-terminal phases beat terminal phases (done, cancelled).
//  3. ProgressState urgency: waiting_on_you > stuck > done_for_review > working > other/empty.
//  4. Following == true beats Following == false.
//  5. Newer ProgressAt beats older (or zero) ProgressAt; ties keep the earlier element in tasks.
func PrimaryConfirmedTaskStatusLine(tasks []assistantwire.InboxLinkedTask) string {
	var best assistantwire.InboxLinkedTask
	bestLine := ""
	hasBest := false
	for _, task := range tasks {
		if !isConfirmedLinkedTask(task) {
			continue
		}
		line := strings.TrimSpace(task.StatusLine)
		if line == "" {
			continue
		}
		if !hasBest || betterPrimaryConfirmedTask(task, best) {
			best, bestLine, hasBest = task, line, true
		}
	}
	return bestLine
}

func isConfirmedLinkedTask(task assistantwire.InboxLinkedTask) bool {
	return task.LinkState == "" || task.LinkState == assistantwire.TaskLinkStateConfirmed
}

func betterPrimaryConfirmedTask(cand, cur assistantwire.InboxLinkedTask) bool {
	if candOpen, curOpen := !isTerminalTaskPhase(cand.Phase), !isTerminalTaskPhase(cur.Phase); candOpen != curOpen {
		return candOpen
	}
	if candRank, curRank := progressStateUrgency(cand.ProgressState), progressStateUrgency(cur.ProgressState); candRank != curRank {
		return candRank > curRank
	}
	if cand.Following != cur.Following {
		return cand.Following
	}
	if cand.ProgressAt.IsZero() != cur.ProgressAt.IsZero() {
		return !cand.ProgressAt.IsZero()
	}
	return cand.ProgressAt.After(cur.ProgressAt)
}

func progressStateUrgency(state assistantwire.TaskProgressState) int {
	switch state {
	case assistantwire.TaskProgressWaitingOnYou:
		return 4
	case assistantwire.TaskProgressStuck:
		return 3
	case assistantwire.TaskProgressDoneForReview:
		return 2
	case assistantwire.TaskProgressWorking:
		return 1
	default:
		return 0
	}
}
