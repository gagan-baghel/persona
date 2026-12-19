package projection

import (
	"cmp"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The section table already ran in state. This table translates the canonical sections to the existing list
// vocabulary, which has no separate pending-review or cancelled section. The board uses the canonical section.
var canonicalListSections = map[string]struct {
	phase   assistantwire.TodoPhase
	section assistantwire.TodoListSection
	reason  assistantwire.TodoReason
}{
	"todo":           {assistantwire.TodoPhaseTodo, assistantwire.TodoListSectionTodo, assistantwire.TodoReasonRest},
	"working":        {assistantwire.TodoPhaseWorking, assistantwire.TodoListSectionWorking, assistantwire.TodoReasonAgentRunning},
	"needs_you":      {assistantwire.TodoPhaseNeedsYou, assistantwire.TodoListSectionNeedsYou, assistantwire.TodoReasonOwnerDecides},
	"can_wait":       {assistantwire.TodoPhaseNeedsYou, assistantwire.TodoListSectionNeedsYou, assistantwire.TodoReasonCanWait},
	"waiting":        {assistantwire.TodoPhaseWaiting, assistantwire.TodoListSectionWaiting, assistantwire.TodoReasonParked},
	"pending_review": {assistantwire.TodoPhaseWorking, assistantwire.TodoListSectionWorking, assistantwire.TodoReasonPersonaWorking},
	"someday":        {assistantwire.TodoPhaseSomeday, assistantwire.TodoListSectionSomeday, assistantwire.TodoReasonDeferred},
	"done":           {assistantwire.TodoPhaseDone, assistantwire.TodoListSectionDone, assistantwire.TodoReasonCompleted},
	"cancelled":      {assistantwire.TodoPhaseDone, assistantwire.TodoListSectionDone, assistantwire.TodoReasonCanceled},
}

// unsettledStop reads an open to-do recorded as running once every linked run has stopped: unsupervised to-dos
// (#27083), and any open to-do whose linked agents the orphan watch confirmed closed/gone (`OrphanReason` "closed"
// or "error") while no run is live again. Linking an Agent records the run as started whether or not it works, and
// normally only a supervisor's judgment of a stop moves the record back to idle (settleSupervisedExecution). When every
// linked agent is orphaned closed, no stop judgment is coming, so keeping it as running would spin forever. Its runs
// then say how it stands: stop is the leading stopped run (nil for supervised or orphaned-closed unlisted/error runs,
// which read as idle in To do); ok is false while any run works, starts, asks, waits or (when not orphaned) was cut off
// or unlisted, for a to-do bound to an external run (#16160), or for one no Agent was ever linked to.
func (r *reading) unsettledStop() (stop *run, unread, ok bool) {
	f, state := r.f, r.f.Canonical
	orphaned := f.OrphanReason == "closed" || f.OrphanReason == "error"
	if state.Lifecycle != "open" || state.ExecutionState != "running" || f.ExternalRun != nil || len(f.Agents) == 0 ||
		(r.supervised() && !orphaned) {
		return nil, false, false
	}
	recordStop := !r.supervised() && f.OrphanReason != "error"
	for i := range r.runs {
		rn := &r.runs[i]
		if !rn.found {
			if orphaned {
				continue
			}
			return nil, false, false
		}
		switch runReading(*rn, r.now) {
		case runUnread:
			if recordStop && !unread {
				stop, unread = rn, true
			}
		case runIdle:
			if recordStop && !unread && (stop == nil || rn.since().After(stop.since())) {
				stop = rn
			}
		case runInterrupted:
			if !orphaned {
				return nil, false, false
			}
		default:
			return nil, false, false
		}
	}
	return stop, unread, true
}

// awaitsUserCheck reads an open to-do held for review (needs_review) whose supervisor accepted it and left it to the
// owner to verify (user_check), with none of its own runs or its bound external run live now. The state table puts it
// in pending_review, which the list otherwise reads as Persona working; nothing works on it, so it reads as finished
// work the way a stopped or finished external run does, calm and out of Needs you (#15680, #29491). at is when it was
// accepted. Later work on it that is live again (a run that works, starts, runs in the background or asks) keeps the
// working reading. Canonical runs carry no kind, so each is read off its session here, as unsettledStop does.
func (r *reading) awaitsUserCheck() (at time.Time, ok bool) {
	f, state := r.f, r.f.Canonical
	review := latestReview(f.Supervision)
	if state.Lifecycle != "open" || state.Section != "pending_review" || reviewState(f) != reviewUserCheck ||
		review == nil || review.Verdict != reviewAccepted || externalRunActive(f) {
		return time.Time{}, false
	}
	for _, rn := range r.runs {
		switch runReading(rn, r.now) {
		case runRunning, runPersona, runStarting, runBackground, runAsks:
			return time.Time{}, false
		}
	}
	return cmp.Or(review.At, f.Supervision.UpdatedAt), true
}

func (r *reading) canonicalPlace() placement {
	f, state := r.f, r.f.Canonical
	section := string(state.Section)
	blocker := -1
	var ledger *assistantwire.TodoWait // the to-do's own external wait, when only it puts the row in Waiting
	// Generic bindings record their run status separately from local execution. Only an open, idle local
	// axis can read from that binding. A persisted local review, wait or close keeps its canonical section.
	external := f.ExternalRun != nil && state.Lifecycle == "open" && state.ExecutionState == "idle"
	externalDone := external && f.ExternalRun.Status == assistantwire.TodoExternalRunStatusDone
	externalSeen := externalDone && r.seenSince(f.ExternalRun.UpdatedAt)
	stop, stopUnread, stopped := r.unsettledStop()
	stopSeen := stop != nil && r.seenSince(stop.since())
	checkAt, userCheck := r.awaitsUserCheck()
	checkSeen := userCheck && r.seenSince(checkAt)
	switch {
	case state.Lifecycle == "open" && r.blockedAsk() != nil: // its answer refused: the owner's again, whatever state says (#25490)
		section = "needs_you"
		if r.canWaitAsk(r.blockedAsk()) {
			section = "can_wait"
		}
	case external && externalRunWaits(f):
		section = "needs_you"
	case external && externalRunActive(f):
		section = "working"
	case externalDone:
		if !externalSeen || r.now.Before(f.SeenAt.Add(justFinishedFor)) {
			section = "pending_review"
		}
	case userCheck: // accepted, left to the owner to verify: finished work, never Persona working (#29491)
		section = "todo"
		if !checkSeen || r.now.Before(f.SeenAt.Add(justFinishedFor)) {
			section = "pending_review"
		}
	case stopped: // read as its runs, the way a finished external run is (#27083)
		section = "todo"
		if stopUnread && (!stopSeen || r.now.Before(f.SeenAt.Add(justFinishedFor))) {
			section = "pending_review"
		}
	case state.Lifecycle == "open" && (state.ExecutionState == "idle" || state.ExecutionState == "queued"):
		blocker = slices.IndexFunc(f.ActiveBlockers, func(b assistantwire.TodoActiveBlocker) bool {
			return b.State == assistantwire.TodoBlockerStateActive
		})
		switch {
		case blocker >= 0 || f.BlockerReadFailed:
			section = "waiting"
		case section == "todo" && state.ExecutionState == "idle" && f.StartQueuedAt.IsZero() && f.ledgerWait() != nil:
			section, ledger = "waiting", f.ledgerWait()
		}
	}
	display := canonicalListSections[section]
	if (externalDone || stopped || userCheck) && section == "pending_review" {
		display.phase, display.section, display.reason = assistantwire.TodoPhaseReady,
			assistantwire.TodoListSectionJustFinished, assistantwire.TodoReasonFinishedUnseen
	}
	p := r.at(display.phase, display.section, display.reason)
	p.boardSection = section
	if section == "can_wait" {
		// Deferring notification does not defer visibility of an owner decision.
		p.CanWait = true
		p.boardSection = "needs_you"
	}
	if len(f.Steps) > 0 {
		p.Steps = &assistantwire.TodoStepCount{Total: len(f.Steps)}
		for i := range f.Steps {
			if f.Steps[i].closed() {
				p.Steps.Done++
			}
		}
	}
	if state.ExecutionState == "start_failed" && (f.Superseded || f.cancelledStart()) && section != "cancelled" {
		at := r.completionTime()
		p.Phase = assistantwire.TodoPhaseDone
		p.Section = assistantwire.TodoListSectionDone
		p.boardSection = "done"
		p.Reason = assistantwire.TodoReasonSuperseded
		p.Line = line(assistantwire.TodoLineKeySuperseded, "todo_id", f.SupersededBy, "todo_title", f.SupersededByTitle)
		if f.cancelledStart() { // its supervisor's cancellation wins over a covering to-do, as in outcome (#24264)
			p.boardSection, p.Reason = "cancelled", assistantwire.TodoReasonCanceled
			p.Line = line(assistantwire.TodoLineKeyCanceled, "reason", cancelNote(f))
		}
		p.Since = utc(at)
		p.Seen = r.seenSince(at)
		p.Asks = nil
		return p
	}
	switch section {
	case "waiting":
		switch {
		case blocker >= 0:
			p.blocker = &f.ActiveBlockers[blocker]
			p.wait = copyWait(BlockerWait(*p.blocker))
		case ledger != nil:
			p.wait = ledger
		case state.Section != "waiting":
			// The stored blocker graph was unavailable. Keep the established read-error affordance.
			p.wait = copyWait(f.BlockerWaits[0])
		default:
			p.wait, p.blocker = canonicalExternalWait(f)
		}
		p.Line = line(assistantwire.TodoLineKeyParked, assistantwire.TodoLineArgReason, cmp.Or(p.wait.Reason, p.wait.WaitingOn),
			assistantwire.TodoLineArgUntil, stamp(p.wait.Until))
		if p.wait.Kind == assistantwire.TodoWaitKindPrMerge {
			p.Reason, p.Line = assistantwire.TodoReasonPrOpen, line(assistantwire.TodoLineKeyPrOpen)
		}
		p.Since, p.wake = p.wait.Since, p.wait.WakeAt
	case "needs_you", "can_wait":
		if external && externalRunWaits(f) {
			r.externalRunAsk(&p)
		} else {
			r.canonicalAttention(&p)
		}
	case "working":
		r.canonicalWork(&p)
	case "pending_review":
		switch {
		case externalDone:
			p.Line, p.Since = line(assistantwire.TodoLineKeyFinished, "run", f.ExternalRun.Source), utc(f.ExternalRun.UpdatedAt)
			p.Seen = externalSeen
			if externalSeen {
				p.Reason = assistantwire.TodoReasonFinishedRecent
				p.NextChangeAt = utc(f.SeenAt.Add(justFinishedFor))
			}
		case stopped:
			p.Line, p.Since = line(assistantwire.TodoLineKeyFinished, "run", stop.title()), utc(stop.since())
			p.Seen = stopSeen
			if stopSeen {
				p.Reason = assistantwire.TodoReasonFinishedRecent
				p.NextChangeAt = utc(f.SeenAt.Add(justFinishedFor))
			}
			r.canonicalStepRollup(&p, false) // a step that works or waits still leads it
		case userCheck:
			p.Line, p.Since, p.Seen = line(assistantwire.TodoLineKeyAccepted), utc(checkAt), checkSeen
			if checkSeen {
				p.Reason = assistantwire.TodoReasonFinishedRecent
				p.NextChangeAt = utc(f.SeenAt.Add(justFinishedFor))
			}
			r.canonicalStepRollup(&p, false)
		default:
			p.Line, p.Since = line(assistantwire.TodoLineKeyPersonaWorking), utc(pendingReviewSince(f))
		}
	case "done", "cancelled":
		p.Since = utc(r.completionTime())
		p.Seen = r.seenSince(p.Since)
		switch {
		case section == "cancelled":
			p.Line = line(assistantwire.TodoLineKeyCanceled, "reason", cancelNote(f))
		case state.CloseReason == "concern_reported":
			p.Reason, p.Line = assistantwire.TodoReasonReported, line(assistantwire.TodoLineKeyReported)
		default:
			p.Line = line(assistantwire.TodoLineKeyCompleted, "by", f.DoneBy)
		}
		// An unseen delivery reads as closed and unseen (row 6) for its first 24 hours. Then, or once seen, it is Done.
		if state.Lifecycle == "delivered" && !p.Seen && r.now.Before(p.Since.Add(justFinishedFor)) {
			p.Section, p.Reason = assistantwire.TodoListSectionJustFinished, assistantwire.TodoReasonClosedUnseen
			p.NextChangeAt = p.Since.Add(justFinishedFor)
		}
	case "someday":
		p.Line = line(assistantwire.TodoLineKeySomeday)
		if until := f.SomedayUntil; until != nil && until.Before(somedayNoDate) {
			p.Line, p.back = line(assistantwire.TodoLineKeySomeday, assistantwire.TodoLineArgUntil, stamp(*until)), *until
			p.NextChangeAt = utc(p.back)
		}
	case "todo":
		if state.ExecutionState == "queued" || !f.StartQueuedAt.IsZero() {
			return r.queued(p)
		}
		if r.canonicalStepRollup(&p, true) {
			return p
		}
		r.markInactive(&p)
		switch {
		case externalDone:
			p.Reason, p.Since, p.Seen = assistantwire.TodoReasonFinishedSeen, utc(f.ExternalRun.UpdatedAt), true
			p.Line = line(assistantwire.TodoLineKeyFinishedSeen, assistantwire.TodoLineArgAt, stamp(p.Since))
		case external:
			r.externalRunEndLine(&p)
		case stop != nil:
			p.Reason, p.Since, p.Seen = assistantwire.TodoReasonFinishedSeen, utc(stop.since()), true
			p.Line = line(assistantwire.TodoLineKeyFinishedSeen, assistantwire.TodoLineArgAt, stamp(p.Since))
		case userCheck:
			p.Reason, p.Since, p.Seen = assistantwire.TodoReasonFinishedSeen, utc(checkAt), true
			p.Line = line(assistantwire.TodoLineKeyFinishedSeen, assistantwire.TodoLineArgAt, stamp(p.Since))
		}
	}
	return p
}

// canonicalStepRollup lifts an open canonical parent whose subtasks are actively working or waiting, so a parent goal
// does not read as "Not started" while its carried subtasks run. With finished, a parent in To do is also lifted by a
// subtask whose finished work is still to look at (Just finished, an open step on the board's pending review), when no
// subtask works or waits: a folded parent shows that something inside is ready, as the board ranks pending review
// ahead of To do (#27083). Needs-you and can-wait steps are not absorbed here: under canonical projection they surface
// on their own rows without overwriting the parent's canonical state.
func (r *reading) canonicalStepRollup(p *placement, finished bool) bool {
	f := r.f
	if len(f.Steps) == 0 || f.closed() {
		return false
	}
	var lead *part
	leadRank := 3 // 0 = working, 1 = waiting, 2 = finished work to look at
	for i := range f.Steps {
		if f.Steps[i].closed() {
			continue
		}
		step := f.stepWithSLA(i)
		sr := read(step, r.now)
		sp := sr.place()
		rank := 3
		switch {
		case sp.Section == assistantwire.TodoListSectionWorking:
			rank = 0
		case sp.Section == assistantwire.TodoListSectionWaiting:
			rank = 1
		case finished && sp.Section == assistantwire.TodoListSectionJustFinished &&
			sp.boardSection == string(assistantwire.TodoBoardSectionKeyPendingReview):
			rank = 2
		}
		if rank < leadRank {
			leadRank = rank
			pt := part{placement: sp, step: step, last: sr.last}
			lead = &pt
		}
	}
	if lead == nil {
		return false
	}
	p.Phase = lead.Phase
	p.Section = lead.Section
	p.Reason = lead.Reason
	p.boardSection = string(lead.Section)
	if leadRank == 2 {
		p.boardSection = lead.boardSection
	}
	p.Line = withArg(lead.Line, "step", lead.step.Title)
	p.Since = lead.Since
	p.Seen = r.seenSince(latest(r.last, lead.last))
	p.Inactive = time.Time{}
	p.NextChangeAt = lead.NextChangeAt
	if lead.wait != nil {
		p.wait = cloneWait(lead.wait)
		p.wait.Step = lead.step.Title
		p.wake = lead.wake
	}
	return true
}

func (r *reading) completionTime() time.Time {
	if r.f.DoneAt != nil {
		return *r.f.DoneAt
	}
	return r.f.UpdatedAt
}

func (r *reading) canonicalAttention(p *placement) {
	f, state := r.f, r.f.Canonical
	switch {
	case r.blockedAsk() != nil:
		ask, src := r.ownAsk()
		ask.CanWait = p.CanWait
		p.addAsk(ask, src)
		p.Line, p.Since = line(assistantwire.TodoLineKeyDecision, "text", ask.Text, "recommend", ask.Recommend), utc(src.AskedAt)
	case state.ExecutionState == "start_failed":
		at := r.completionTime()
		if !r.now.Before(at.Add(failedStartFor)) {
			var expired placement
			if sp, ok := r.someday(); ok {
				expired = sp
				expired.boardSection = "someday"
				if !expired.back.IsZero() {
					expired.NextChangeAt = utc(expired.back)
				}
			} else {
				expired = r.rest()
				expired.boardSection = "todo"
			}
			expired.Steps = p.Steps
			*p = expired
			return
		}
		if r.supervised() {
			p.Phase = assistantwire.TodoPhaseWorking
			p.Section = assistantwire.TodoListSectionWorking
			p.boardSection = "working"
			p.Reason = assistantwire.TodoReasonPersonaWorking
			p.Line, p.Since = line(assistantwire.TodoLineKeyFailedStart, "error", f.StartError), utc(at)
			p.NextChangeAt = utc(at.Add(failedStartFor))
			p.Asks = nil
			return
		}
		p.Reason = assistantwire.TodoReasonFailedStart
		p.Line, p.Since = line(assistantwire.TodoLineKeyFailedStart, "error", f.StartError), utc(at)
		p.NextChangeAt = utc(at.Add(failedStartFor))
		if f.Origin != "" {
			p.Asks = []assistantwire.OwnerAsk{withRisk(assistantwire.OwnerAsk{ID: "todo:retry@" + listed(at),
				Kind: assistantwire.OwnerAskKindRetry, Home: assistantwire.OwnerAskHomeTodo}, assistantwire.OwnerAskRiskSafe)}
		}
	case state.ExecutionState == "waiting_agent_input":
		p.Reason = assistantwire.TodoReasonAgentAsks
		for _, rn := range r.runs {
			if rn.s == nil {
				continue
			}
			ask := runAsk(rn)
			if ask.ID == string(state.AskID) || ask.Interaction != "" && string(ask.Interaction) == string(state.AskID) {
				p.Asks = []assistantwire.OwnerAsk{ask}
				p.Line, p.Since = line(assistantwire.TodoLineKeyAgentAsks, "run", rn.title(), "text", ask.Text), utc(rn.since())
				break
			}
		}
	case state.ExecutionState == "waiting_owner":
		p.Line = line(assistantwire.TodoLineKeyDecision)
		if ask, src := r.ownAsk(); src != nil && DecisionAskID(src.AskedAt.UTC()) == string(state.AskID) {
			ask.ID, ask.CanWait = string(state.AskID), p.CanWait
			p.addAsk(ask, src)
			p.Line = line(assistantwire.TodoLineKeyDecision, "text", ask.Text, "recommend", ask.Recommend)
			p.Since = utc(src.AskedAt)
		}
	}
}

func (r *reading) canonicalWork(p *placement) {
	f, state := r.f, r.f.Canonical
	switch state.ExecutionState {
	case "waiting_agent_input":
		p.Reason, p.Line = assistantwire.TodoReasonPersonaWorking, line(assistantwire.TodoLineKeyPersonaWorking)
	case "idle", "running":
		if externalRunActive(f) {
			r.externalRunWorkLine(p)
		} else if i := slices.IndexFunc(r.runs, func(rn run) bool { return rn.found }); i >= 0 {
			rn := r.runs[i]
			p.Line = line(assistantwire.TodoLineKeyWorking, "run", rn.title(), "text", cmp.Or(rn.s.Activity, firstLine(rn.s.LastText)))
			p.Since = utc(rn.since())
		}
	}
}
