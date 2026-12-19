package journey

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
)

type synthesized struct {
	legacy   TraceEvent
	params   w.TodoJourneyEventParams
	deepLink string
}

// BuildTrace preserves the original six causal event classes and their exact English summaries.
func BuildTrace(in Input) []TraceEvent {
	events := legacyEvents(in)
	out := make([]TraceEvent, len(events))
	for i, event := range events {
		out[i] = event.legacy
	}
	return out
}

func legacyEvents(in Input) []synthesized {
	events := make([]synthesized, 0, 16)
	events = appendLifecycle(events, in.Todo)
	events = appendQueue(events, in)
	events = appendBlockers(events, in.Blockers)
	events = appendRecovery(events, in.Recovery)
	events = appendSupervision(events, in)
	events = appendPRs(events, in.Todo)
	sortEvents(events)
	return events
}

func sortEvents(events []synthesized) {
	slices.SortFunc(events, func(a, b synthesized) int {
		return cmp.Or(a.legacy.At.Compare(b.legacy.At), strings.Compare(string(a.legacy.ID), string(b.legacy.ID)))
	})
}

func event(id string, at time.Time, category w.TodoJourneyEventCategory, code w.TodoJourneyEventCode, summary string, params w.TodoJourneyEventParams) synthesized {
	return synthesized{legacy: TraceEvent{ID: w.TodoJourneyEventID(id), At: at.UTC(), Category: category, Kind: code, Summary: summary}, params: params}
}

func appendLifecycle(events []synthesized, todo Todo) []synthesized {
	if !todo.CreatedAt.IsZero() {
		events = append(events, event("lifecycle:created", todo.CreatedAt, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventCreated, "To-do created", w.TodoJourneyEventParams{}))
	}
	if !todo.ReopenedAt.IsZero() {
		events = append(events, event("lifecycle:reopened", todo.ReopenedAt, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventReopened, "To-do reopened", w.TodoJourneyEventParams{}))
	}
	if !todo.SeenAt.IsZero() {
		events = append(events, event("lifecycle:seen", todo.SeenAt, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventSeen, "Marked as seen", w.TodoJourneyEventParams{}))
	}
	if errMsg := strings.TrimSpace(string(todo.StartError)); errMsg != "" {
		at := todo.UpdatedAt
		if !todo.DoneAt.IsZero() {
			at = todo.DoneAt
		} else if at.IsZero() {
			at = todo.CreatedAt
		}
		if !at.IsZero() {
			events = append(events, event("lifecycle:start_error", at, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventStartError, "Start error: "+errMsg, w.TodoJourneyEventParams{Error: w.TodoJourneyError(errMsg)}))
		}
	}
	if !todo.CancelledAt.IsZero() {
		reason := strings.TrimSpace(todo.CancelledReason)
		summary := "To-do cancelled"
		if reason != "" {
			summary = "Cancelled: " + reason
		}
		events = append(events, event("lifecycle:cancelled", todo.CancelledAt, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventCancelled, summary, w.TodoJourneyEventParams{Reason: reason}))
	}
	if !todo.DoneAt.IsZero() && todo.CancelledAt.IsZero() && strings.TrimSpace(todo.DoneBy) != "cancelled" {
		doneBy, doneReason := strings.TrimSpace(todo.DoneBy), strings.TrimSpace(todo.DoneReason)
		summary := "To-do completed"
		switch {
		case doneBy != "" && doneReason != "":
			summary = fmt.Sprintf("Completed (%s): %s", doneBy, doneReason)
		case doneBy != "":
			summary = fmt.Sprintf("Completed (%s)", doneBy)
		case doneReason != "":
			summary = "Completed: " + doneReason
		}
		e := event("lifecycle:completed", todo.DoneAt, w.TodoJourneyCategoryLifecycle, w.TodoJourneyEventCompleted, summary, w.TodoJourneyEventParams{DoneBy: doneBy, DoneReason: doneReason})
		e.legacy.Ref = doneBy
		events = append(events, e)
	}
	return events
}

func appendQueue(events []synthesized, in Input) []synthesized {
	for _, item := range in.Queue {
		q := item.Queue
		if item.TodoID != in.Todo.ID || q == nil {
			continue
		}
		at := cmp.Or(q.QueuedAt, item.PlanUpdatedAt, in.Todo.UpdatedAt)
		if at.IsZero() {
			continue
		}
		code := queueCode(q.Key)
		reason := strings.TrimSpace(q.Reason)
		summary := reason
		if summary == "" {
			if key := strings.TrimSpace(q.Key); key != "" {
				summary = fmt.Sprintf("Queued (%s)", key)
			} else {
				summary = "Queued for execution"
			}
		}
		e := event(fmt.Sprintf("queue:%s:%d:%s", item.PlanID, item.TaskIndex, code), at, w.TodoJourneyCategoryQueue, code, summary, w.TodoJourneyEventParams{QueueKey: strings.TrimSpace(q.Key), QueueReason: reason})
		e.legacy.Ref = cmp.Or(strings.TrimSpace(string(item.PlanID)), strings.TrimSpace(q.Key))
		if len(q.Blockers) == 1 {
			e.legacy.URL = safeURL(q.Blockers[0])
		}
		events = append(events, e)
	}
	return events
}

func queueCode(key string) w.TodoJourneyEventCode {
	switch strings.TrimSpace(key) {
	case "todo_blockers":
		return w.TodoJourneyEventQueuedBlocker
	case "pending_placement":
		return w.TodoJourneyEventQueuedPlacement
	case "workspace_occupied":
		return w.TodoJourneyEventQueuedWorkspace
	case "request_gate":
		return w.TodoJourneyEventQueuedRequestGate
	case "":
		return w.TodoJourneyEventQueued
	default:
		return w.TodoJourneyEventCode("queued_" + strings.TrimSpace(key))
	}
}

func appendBlockers(events []synthesized, rows []Blocker) []synthesized {
	for _, b := range rows {
		link := safeURL(b.TargetRef)
		addedAt := cmp.Or(b.CreatedAt, b.UpdatedAt)
		params := w.TodoJourneyEventParams{BlockerKind: b.Kind, TargetRef: b.TargetRef, Attempts: b.Attempts}
		if !addedAt.IsZero() {
			summary := fmt.Sprintf("Blocker added (%s): %s", b.Kind, b.TargetRef)
			if b.Attempts > 0 {
				summary = fmt.Sprintf("%s (attempts: %d)", summary, b.Attempts)
			}
			e := event("blocker:added:"+string(b.ID), addedAt, w.TodoJourneyCategoryBlocker, w.TodoJourneyEventBlockerAdded, summary, params)
			e.legacy.Ref, e.legacy.URL = string(b.ID), link
			events = append(events, e)
		}
		if !b.ResolvedAt.IsZero() {
			code, verb := w.TodoJourneyEventBlockerResolved, "resolved"
			if b.State == "cancelled" {
				code, verb = w.TodoJourneyEventBlockerCancelled, "cancelled"
			}
			e := event(fmt.Sprintf("blocker:%s:%s", verb, string(b.ID)), b.ResolvedAt, w.TodoJourneyCategoryBlocker, code, fmt.Sprintf("Blocker %s (%s): %s", verb, b.Kind, b.TargetRef), params)
			e.legacy.Ref, e.legacy.URL = string(b.ID), link
			events = append(events, e)
		}
	}
	return events
}

func appendRecovery(events []synthesized, rec *Recovery) []synthesized {
	if rec == nil {
		return events
	}
	ref := agentRef(string(rec.MachineID), string(rec.SessionID))
	params := w.TodoJourneyEventParams{MachineID: rec.MachineID, SessionID: rec.SessionID, BootEpoch: rec.LastActiveBootEpoch, Attempts: rec.RecoveryAttempts}
	if !rec.UpdatedAt.IsZero() {
		summary := "Restart recovery checkpoint recorded"
		if rec.MachineID != "" && rec.LastActiveBootEpoch != "" {
			summary = fmt.Sprintf("Active run checkpoint recorded on %s (epoch %s)", rec.MachineID, rec.LastActiveBootEpoch)
		} else if rec.MachineID != "" {
			summary = fmt.Sprintf("Active run checkpoint recorded on %s", rec.MachineID)
		}
		e := event("recovery:checkpoint", rec.UpdatedAt, w.TodoJourneyCategoryRecovery, w.TodoJourneyEventRecoveryCheckpoint, summary, params)
		e.legacy.Ref = ref
		events = append(events, e)
	}
	if rec.RecoveryAttempts > 0 || !rec.LastRecoveredAt.IsZero() {
		at := rec.UpdatedAt
		if !rec.LastRecoveredAt.IsZero() {
			at = rec.LastRecoveredAt
		}
		if !at.IsZero() {
			summary := fmt.Sprintf("Restart recovery attempted (%d)", rec.RecoveryAttempts)
			if rec.MachineID != "" {
				summary = fmt.Sprintf("Restart recovery attempted (%d) on %s", rec.RecoveryAttempts, rec.MachineID)
			}
			e := event(fmt.Sprintf("recovery:attempted:%d", rec.RecoveryAttempts), at, w.TodoJourneyCategoryRecovery, w.TodoJourneyEventRecoveryAttempted, summary, params)
			e.legacy.Ref = ref
			events = append(events, e)
		}
	}
	return events
}

func appendSupervision(events []synthesized, in Input) []synthesized {
	hasParkedReview := false
	if sv := in.Todo.Supervision; sv != nil {
		for idx, rev := range sv.Reviews {
			if rev.At.IsZero() {
				continue
			}
			code, summary := reviewEvent(rev)
			if code == w.TodoJourneyEventParked {
				hasParkedReview = true
			}
			params := w.TodoJourneyEventParams{Verdict: rev.Verdict, Note: strings.TrimSpace(rev.Note), Reason: strings.TrimSpace(rev.Reason), WaitingOn: strings.TrimSpace(rev.WaitingOn), Round: rev.Round, UserCheck: rev.UserCheck}
			e := event(fmt.Sprintf("supervision:review:%d:%s", idx, code), rev.At, w.TodoJourneyCategorySupervision, code, summary, params)
			e.legacy.Ref = cmp.Or(strings.TrimSpace(rev.By), strings.TrimSpace(rev.Decided))
			e.legacy.URL = safeURL(rev.Link)
			events = append(events, e)
		}
		if !hasParkedReview && sv.Parked != nil && !sv.UpdatedAt.IsZero() {
			reason, waiting := strings.TrimSpace(sv.Parked.Reason), strings.TrimSpace(sv.Parked.WaitingOn)
			summary := "Task parked"
			if reason != "" {
				summary = "Task parked: " + reason
			} else if waiting != "" {
				summary = "Task parked waiting on " + waiting
			}
			events = append(events, event("supervision:parked", sv.UpdatedAt, w.TodoJourneyCategorySupervision, w.TodoJourneyEventParked, summary, w.TodoJourneyEventParams{Reason: reason, WaitingOn: waiting}))
		}
	}
	for _, d := range in.Decisions {
		if d.CreatedAt.IsZero() {
			continue
		}
		source := cmp.Or(strings.TrimSpace(d.Source), "manual")
		summary := fmt.Sprintf("Decision recorded (%s): %s -> %s", source, strings.TrimSpace(d.Question), strings.TrimSpace(d.Choice))
		e := event("supervision:decision:"+string(d.ID), d.CreatedAt, w.TodoJourneyCategorySupervision, w.TodoJourneyEventDecisionRecorded, summary, w.TodoJourneyEventParams{Source: source, Question: strings.TrimSpace(d.Question), Choice: strings.TrimSpace(d.Choice)})
		e.legacy.Ref = string(d.ID)
		events = append(events, e)
	}
	return events
}

func reviewEvent(rev Review) (w.TodoJourneyEventCode, string) {
	verdict, note := strings.TrimSpace(rev.Verdict), strings.TrimSpace(rev.Note)
	var code w.TodoJourneyEventCode
	var summary string
	switch verdict {
	case "accepted":
		code, summary = w.TodoJourneyEventReviewAccepted, "Supervisor accepted"
		if note != "" {
			summary += ": " + note
		}
	case "rework":
		code, summary = w.TodoJourneyEventReviewRework, "Supervisor requested rework"
		if rev.Round > 0 {
			summary = fmt.Sprintf("Supervisor requested rework (round %d)", rev.Round)
		}
		if note != "" {
			summary += ": " + note
		}
	case "parked":
		code, summary = w.TodoJourneyEventParked, "Task parked"
		if reason := strings.TrimSpace(rev.Reason); reason != "" {
			summary += ": " + reason
		} else if wait := strings.TrimSpace(rev.WaitingOn); wait != "" {
			summary += " waiting on " + wait
		} else if note != "" {
			summary += ": " + note
		}
	case "needs_user":
		code, summary = w.TodoJourneyEventNeedsUser, "Needs owner decision"
		if reason := strings.TrimSpace(rev.Reason); reason != "" {
			summary += ": " + reason
		} else if why := strings.TrimSpace(rev.WhyOwner); why != "" {
			summary += ": " + why
		} else if note != "" {
			summary += ": " + note
		}
	default:
		if verdict == "" {
			code, summary = w.TodoJourneyEventReview, "Supervision review"
		} else {
			code, summary = w.TodoJourneyEventCode("review_"+verdict), fmt.Sprintf("Supervision review (%s)", verdict)
		}
		if note != "" {
			summary += ": " + note
		}
	}
	return code, summary
}

func appendPRs(events []synthesized, todo Todo) []synthesized {
	var prs []PRStatus
	if todo.PRStatus != nil {
		prs = append(prs, *todo.PRStatus)
	}
	prs = append(prs, todo.OtherPRs...)
	seen := make(map[string]bool, len(prs))
	for i, pr := range prs {
		u := strings.TrimSpace(pr.URL)
		dedupeKey := strings.ToLower(u)
		if dedupeKey != "" {
			if seen[dedupeKey] {
				continue
			}
			seen[dedupeKey] = true
		}
		at := cmp.Or(pr.CheckedAt, todo.UpdatedAt)
		if at.IsZero() {
			continue
		}
		code, state := w.TodoJourneyEventPRObserved, strings.TrimSpace(string(pr.State))
		summary := ""
		switch {
		case strings.EqualFold(state, "merged"):
			code, summary = w.TodoJourneyEventPRMerged, "PR merged"
			if title := strings.TrimSpace(pr.Title); title != "" {
				summary += ": " + title
			}
		case pr.Conflicts:
			code, summary = w.TodoJourneyEventPRConflict, "PR has merge conflicts"
			if title := strings.TrimSpace(pr.Title); title != "" {
				summary += ": " + title
			}
		default:
			parts := make([]string, 0, 3)
			if state != "" {
				parts = append(parts, state)
			}
			if checks := strings.TrimSpace(pr.Checks); checks != "" {
				parts = append(parts, "checks="+checks)
			}
			if review := strings.TrimSpace(pr.Review); review != "" {
				parts = append(parts, "review="+review)
			}
			if len(parts) > 0 {
				summary = "PR observed (" + strings.Join(parts, ", ") + ")"
			} else {
				summary = "PR observed"
			}
		}
		idSuffix := cmp.Or(u, fmt.Sprintf("%d", i))
		e := event(fmt.Sprintf("pr:%s:%s", code, idSuffix), at, w.TodoJourneyCategoryPR, code, summary, w.TodoJourneyEventParams{PRTitle: strings.TrimSpace(pr.Title), PRState: w.TodoJourneyPRState(state), Checks: strings.TrimSpace(pr.Checks), Review: strings.TrimSpace(pr.Review)})
		e.legacy.Ref = cmp.Or(strings.TrimSpace(string(pr.HeadOID)), u)
		e.legacy.URL = safeURL(u)
		events = append(events, e)
	}
	return events
}

func safeURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return u
	}
	return ""
}

func agentRef(machineID, sessionID string) string {
	m, sid := strings.TrimSpace(machineID), strings.TrimSpace(sessionID)
	switch {
	case m != "" && sid != "":
		return m + "/" + sid
	case m != "":
		return m
	default:
		return sid
	}
}
