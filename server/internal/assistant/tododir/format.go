package tododir

import (
	"fmt"
	"strings"
	"time"
)

// CompareByDue orders two to-dos as the tools list them: open first, then by due moment (none last), priority
// (high < normal < low), then newest creation time.
func CompareByDue(
	aDone, bDone bool,
	aDue, bDue time.Time,
	aHasDue, bHasDue bool,
	aPriority, bPriority string,
	aCreated, bCreated time.Time,
) int {
	return CompareByDueWithOwnerPriority(
		false,
		aDone, bDone,
		aDue, bDue,
		aHasDue, bHasDue,
		false, false, aPriority,
		false, false, bPriority,
		aCreated, bCreated,
	)
}

// CompareByDueWithOwnerPriority orders two to-dos with optional opt-in owner-request elevation:
// open first, then due moment (none last, honoring hard due constraints), then boosted owner-requested items
// ahead of non-owner items when boostEnabled is true, then manual priority (high < normal < low), then newest creation time.
func CompareByDueWithOwnerPriority(
	boostEnabled bool,
	aDone, bDone bool,
	aDue, bDue time.Time,
	aHasDue, bHasDue bool,
	aOwnerReq, aOverride bool, aPriority string,
	bOwnerReq, bOverride bool, bPriority string,
	aCreated, bCreated time.Time,
) int {
	if aDone != bDone {
		if !aDone {
			return -1
		}
		return 1
	}
	if aHasDue != bHasDue {
		if aHasDue {
			return -1
		}
		return 1
	}
	if c := aDue.Compare(bDue); aHasDue && c != 0 {
		return c
	}
	if boostEnabled {
		aBoost := aOwnerReq && !aOverride
		bBoost := bOwnerReq && !bOverride
		if aBoost != bBoost {
			if aBoost {
				return -1
			}
			return 1
		}
	}
	if c := priorityRank(aPriority) - priorityRank(bPriority); c != 0 {
		return c
	}
	return bCreated.Compare(aCreated)
}

func priorityRank(p string) int {
	switch p {
	case "high":
		return 0
	case "low":
		return 2
	default:
		return 1
	}
}

// LineInput holds the formatted fields needed to render one to-do summary line for the model.
type LineInput struct {
	id, title, priority, project                     string
	failedStart, done, concern, task                 bool
	pieceSuffix, dueSuffix, autoReviewSuffix         string
	remindAt                                         *time.Time
	reminded                                         bool
	activeAgents                                     int
	hasResponsible                                   bool
	responsibleKind, responsibleName, conversationID string
	waitingKind, waitingOn                           string
	hasExternalRun                                   bool
	externalSource, externalRunID, externalStatus    string
}

// NewLineInput constructs a LineInput for FormatLine.
func NewLineInput(
	id, title, priority, project string,
	failedStart, done, concern, task bool,
	pieceSuffix, dueSuffix, autoReviewSuffix string,
	remindAt *time.Time,
	reminded bool,
	activeAgents int,
	hasResponsible bool,
	responsibleKind, responsibleName, conversationID string,
	waitingKind, waitingOn string,
	hasExternalRun bool,
	externalSource, externalRunID, externalStatus string,
) LineInput {
	return LineInput{
		id: id, title: title, priority: priority, project: project,
		failedStart: failedStart, done: done, concern: concern, task: task,
		pieceSuffix: pieceSuffix, dueSuffix: dueSuffix, autoReviewSuffix: autoReviewSuffix,
		remindAt: remindAt, reminded: reminded, activeAgents: activeAgents,
		hasResponsible: hasResponsible, responsibleKind: responsibleKind, responsibleName: responsibleName,
		conversationID: conversationID, waitingKind: waitingKind, waitingOn: waitingOn,
		hasExternalRun: hasExternalRun, externalSource: externalSource, externalRunID: externalRunID,
		externalStatus: externalStatus,
	}
}

// FormatLine renders one to-do summary line for the model (id, title, state, priority, due, reminder, agents, status).
func FormatLine(in LineInput, loc *time.Location, timeLayout string, clipOneLine func(string, int) string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %q [", in.id, clipOneLine(in.title, 120))
	switch {
	case in.failedStart:
		b.WriteString("failed to start")
	case in.done:
		b.WriteString("done")
	default:
		b.WriteString("open")
	}
	if in.priority != "" {
		b.WriteString(", " + in.priority + " priority")
	}
	if in.concern {
		b.WriteString(", concern")
	} else if in.task {
		b.WriteString(", task")
	}
	b.WriteString("]")
	if in.project != "" {
		fmt.Fprintf(&b, " · project %s", in.project)
	}
	b.WriteString(in.pieceSuffix)
	b.WriteString(in.dueSuffix)
	if in.remindAt != nil {
		fmt.Fprintf(&b, " · remind %s", in.remindAt.In(loc).Format(timeLayout))
		if in.reminded {
			b.WriteString(" (pushed)")
		}
	}
	if in.activeAgents > 0 {
		fmt.Fprintf(&b, " · %d agent(s) on it", in.activeAgents)
	}
	if in.hasResponsible {
		fmt.Fprintf(&b, " · responsible %s: %s", in.responsibleKind, clipOneLine(in.responsibleName, 80))
	}
	if in.conversationID != "" {
		fmt.Fprintf(&b, " · conv %s", clipOneLine(in.conversationID, 80))
	}
	if in.waitingKind != "" {
		if in.waitingOn != "" {
			fmt.Fprintf(&b, " · waiting(%s): %s", in.waitingKind, clipOneLine(in.waitingOn, 80))
		} else {
			fmt.Fprintf(&b, " · waiting(%s)", in.waitingKind)
		}
	}
	if in.hasExternalRun {
		fmt.Fprintf(&b, " · external run %s/%s %s", in.externalSource, clipOneLine(in.externalRunID, 80), in.externalStatus)
	}
	b.WriteString(in.autoReviewSuffix)
	return b.String()
}
