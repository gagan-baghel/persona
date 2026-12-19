package assistant

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/workspace"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func projectionViewCountsAsOpen(v assistantwire.TodoSummary) bool {
	return workspace.ViewCountsAsOpen(v)
}

func projectionViewIsClosed(v assistantwire.TodoSummary) bool {
	return workspace.ViewIsClosed(v)
}

func projectionViewNeedsYou(v assistantwire.TodoSummary, quiet bool) bool {
	return workspace.ViewNeedsYou(v, quiet)
}

// todoCarriedByParent mirrors the section count membership of projection.Counts. The caller supplies
// whether the direct parent is present and unclosed. Outside decisions keep their own count.
func todoCarriedByParent(t Todo, parentUnclosed bool) bool {
	return parentUnclosed && t.PartOf != "" && t.PartOf != t.ID && !isOutsideDecisionTodo(t.ID)
}

// todoTriageFromProjectionView maps a projection TodoSummary into todoTriage so server consumers
// (direction_tree, leader_reports, tasks_snapshot) follow todo/projection.
func todoTriageFromProjectionView(t listedTodo, v assistantwire.TodoSummary, look triageLookup) todoTriage {
	last := triageLastActivity(t, look, time.Time{}, true)
	if last.IsZero() && !v.Since.IsZero() {
		last = v.Since
	}
	at := func(section, rule string) todoTriage {
		return todoTriage{Section: section, Rule: rule, Last: last}
	}
	switch {
	case projectionViewIsClosed(v):
		switch v.Reason {
		case assistantwire.TodoReasonCanceled:
			return at(triageCancelled, ruleCancelled)
		case assistantwire.TodoReasonSuperseded:
			return at(triageDone, ruleSuperseded)
		default:
			if v.Section == assistantwire.TodoListSectionJustFinished {
				return at(triageJustDone, ruleClosed)
			}
			return at(triageDone, ruleClosed)
		}
	case v.Section == assistantwire.TodoListSectionNeedsYou:
		switch v.Reason {
		case assistantwire.TodoReasonFailedStart:
			return at(triageWaiting, ruleFailedStart)
		case assistantwire.TodoReasonAgentAsks, assistantwire.TodoReasonInterrupted, assistantwire.TodoReasonStoppedUnfinished:
			return at(triageWaiting, ruleAgentAsks)
		default:
			return at(triageWaiting, ruleOwnerDecides)
		}
	case v.Section == assistantwire.TodoListSectionCanWait:
		// Deferred for the briefing until CanWaitSLAHours expires; not actively stuck or blocking.
		return at(triageWorking, ruleRest)
	case v.Section == assistantwire.TodoListSectionWorking || v.Phase == assistantwire.TodoPhaseWorking:
		return at(triageWorking, ruleAgentRunning)
	case v.Section == assistantwire.TodoListSectionWaiting || v.Phase == assistantwire.TodoPhaseWaiting:
		if v.Reason == assistantwire.TodoReasonPrOpen {
			return at(triagePR, rulePROpen)
		}
		// Parked, active persistent blocker, usage limit, or waiting on someone else:
		// explicitly waiting on a named condition rather than stopped unfinished.
		return at(triageWorking, ruleAgentRunning)
	case v.Section == assistantwire.TodoListSectionJustFinished:
		if v.Line.HasKey(assistantwire.TodoLineKeyAccepted) {
			return at(triageJustDone, ruleAccepted)
		}
		return at(triageJustDone, ruleFinishedUnseen)
	case v.Section == assistantwire.TodoListSectionSomeday || v.Phase == assistantwire.TodoPhaseSomeday:
		return at(triageShelved, ruleStale)
	default:
		if v.Reason == assistantwire.TodoReasonFinishedSeen {
			if v.Line.HasKey(assistantwire.TodoLineKeyAccepted) {
				return at(triageDone, ruleAccepted)
			}
			if !v.Inactive.IsZero() {
				return at(triageShelved, ruleStale)
			}
			// a finished turn the owner has seen, still open: Check and close, never Done (#19378)
			return at(triageCheck, ruleSeen)
		}
		if !v.Inactive.IsZero() {
			return at(triageShelved, ruleStale)
		}
		return at(triageOther, ruleRest)
	}
}

// populateTodoChildSummaries computes read-only direct-child rollups from already-projected views
// and attaches ChildSummary only to parents with at least one direct child.
func populateTodoChildSummaries(list []listedTodo, views []assistantwire.TodoSummary) {
	if len(list) == 0 || len(views) == 0 {
		return
	}
	byParent := make(map[string]*assistantwire.TodoChildSummary)
	for i := range list {
		if i >= len(views) {
			break
		}
		parentID := strings.TrimSpace(list[i].PartOf)
		if parentID == "" || parentID == list[i].ID {
			continue
		}
		sum := byParent[parentID]
		if sum == nil {
			sum = &assistantwire.TodoChildSummary{}
			byParent[parentID] = sum
		}
		sum.Total++
		v := views[i]
		if projectionViewIsClosed(v) {
			sum.Done++
			continue
		}
		if !projectionViewCountsAsOpen(v) {
			continue
		}
		sum.Open++
		switch {
		case projectionViewNeedsYou(v, list[i].Quiet):
			sum.NeedsYou++
		case v.Section == assistantwire.TodoListSectionWorking || v.Phase == assistantwire.TodoPhaseWorking:
			sum.Working++
		}
	}
	for i := range list {
		if sum := byParent[list[i].ID]; sum != nil && sum.Total > 0 {
			list[i].ChildSummary = sum
		}
	}
}

// populateTodoParentTitles resolves direct parents before pagination can remove their rows. Callers provide the
// complete device list so the title comes from the same rows as the board and counts.
func populateTodoParentTitles(list []listedTodo) {
	titles := make(map[string]string, len(list))
	for i := range list {
		titles[list[i].ID] = list[i].Title
	}
	for i := range list {
		row := &list[i]
		if parentID := strings.TrimSpace(row.PartOf); parentID != "" && parentID != row.ID {
			row.ParentTitle = strings.TrimSpace(titles[parentID])
		}
		if coverID := strings.TrimSpace(row.CoveredBy); coverID != "" && coverID != row.ID {
			row.CoveredByTitle = strings.TrimSpace(titles[coverID])
		}
	}
}
