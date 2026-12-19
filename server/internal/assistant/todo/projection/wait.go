package projection

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Wait is the strongly-typed waiting reason of to-do f at now (#16168): non-nil exactly when the projection places f
// in TodoPhaseWaiting, and nil otherwise. Clients render it directly without deriving waiting state themselves.
func Wait(f Facts, now time.Time) *assistantwire.TodoWait {
	return cloneWait(place(&f, now).wait)
}

func cloneWait(w *assistantwire.TodoWait) *assistantwire.TodoWait {
	if w == nil {
		return nil
	}
	out := *w
	if w.Watch != nil {
		watch := *w.Watch
		if watch.Observation != nil {
			observation := *watch.Observation
			if observation.Result != nil {
				result := *observation.Result
				observation.Result = &result
			}
			if observation.Failure != nil {
				failure := *observation.Failure
				observation.Failure = &failure
			}
			watch.Observation = &observation
		}
		out.Watch = &watch
	}
	if w.Contact != nil {
		c := *w.Contact
		out.Contact = &c
	}
	if len(w.PrBlockers) > 0 {
		out.PrBlockers = append([]assistantwire.TodoWaitPRBlocker(nil), w.PrBlockers...)
	}
	return &out
}

func buildParkedWait(sv *Supervision) *assistantwire.TodoWait {
	pk := sv.Parked
	if pk == nil {
		return nil
	}
	w := &assistantwire.TodoWait{
		Kind:   parkedWaitKind(pk),
		Reason: strings.TrimSpace(pk.Reason),
		Until:  utc(pk.Until),
	}
	if w.Kind == assistantwire.TodoWaitKindDate && !pk.Until.IsZero() {
		w.WakeAt = utc(pk.Until)
	}
	if pk.Handoff != nil {
		w.WaitingOn = strings.TrimSpace(pk.Handoff.Title)
		w.WakeCondition = strings.TrimSpace(pk.Handoff.Check)
		if id := strings.TrimSpace(pk.Handoff.TodoID.String()); id != "" {
			w.HandoffTodoID = pk.Handoff.TodoID
		}
	} else if ev := pk.Evidence; ev != nil {
		w.WaitingOn = strings.TrimSpace(ev.Target)
		w.WakeCondition = strings.TrimSpace(ev.Wake)
		w.URL = strings.TrimSpace(ev.URL)
		if ev.Kind == "watch" && ev.Watch != nil {
			watch := *ev.Watch
			watch.Observation = pk.WatchObservation
			watch.Stopped = pk.WatchStopped
			if rv := latestReview(sv); rv != nil {
				watch.ParkAt = utc(rv.At)
			}
			w.Watch = &watch
		}
		if c := ev.Contact; c != nil {
			channel := strings.TrimSpace(c.Channel)
			if channel != "" {
				w.Contact = &assistantwire.TodoWaitContact{
					Channel: channel,
					Sender:  strings.TrimSpace(c.Sender),
					SentAt:  utc(c.SentAt),
					URL:     strings.TrimSpace(c.URL),
					Request: strings.TrimSpace(c.Request),
				}
				if w.URL == "" {
					w.URL = w.Contact.URL
				}
				if !c.SentAt.IsZero() {
					w.Since = utc(c.SentAt)
				}
			}
		}
	}
	if w.Since.IsZero() {
		if rv := latestReview(sv); rv != nil && rv.Verdict == reviewParked && !rv.At.IsZero() {
			w.Since = utc(rv.At)
		}
	}
	if target := pk.TargetTodo; target != nil &&
		(w.Kind == assistantwire.TodoWaitKindExternalEvent || w.Kind == assistantwire.TodoWaitKindParked) {
		prerequisite := PrerequisiteWait(*target)
		w.Kind, w.WaitingOn, w.HandoffTodoID = prerequisite.Kind, prerequisite.WaitingOn, prerequisite.HandoffTodoID
		w.Reason = ""
		if strings.Contains(w.WakeCondition, target.ID.String()) {
			w.WakeCondition = ""
		}
	}
	return w
}

func parkedWaitKind(pk *Parked) assistantwire.TodoWaitKind {
	if pk.Handoff != nil || pk.WaitingOn == parkTodoHandoff {
		return assistantwire.TodoWaitKindTodoHandoff
	}
	if pk.Evidence != nil {
		switch pk.Evidence.Kind {
		case "watch":
			return assistantwire.TodoWaitKindExternalEvent
		case parkEvidencePersonReply:
			return assistantwire.TodoWaitKindPersonReply
		case parkEvidenceMergeReview:
			return assistantwire.TodoWaitKindMergeReview
		case parkEvidenceExternalEvent:
			return assistantwire.TodoWaitKindExternalEvent
		case parkEvidenceDate:
			return assistantwire.TodoWaitKindDate
		}
	}
	switch pk.WaitingOn {
	case parkSomeoneElse:
		return assistantwire.TodoWaitKindPersonReply
	case parkExternalEvent:
		return assistantwire.TodoWaitKindExternalEvent
	case parkDate:
		return assistantwire.TodoWaitKindDate
	default:
		return assistantwire.TodoWaitKindParked
	}
}

// runtimeWait reads the structured wait of an open task.
func (r *reading) runtimeWait() *assistantwire.TaskWaitState {
	f, w := r.f, r.f.WaitState
	if f.Phase != assistantwire.TaskPhaseWaiting || w == nil || !w.WaitingOn.Valid() ||
		acceptanceStands(f) || reviewState(f) == reviewPending || reviewState(f) == reviewUserCheck {
		return nil
	}
	if f.ObservedDeploymentWait && !f.RequiresDeployment {
		return nil
	}
	return w
}

func buildRuntimeWait(w *assistantwire.TaskWaitState, at time.Time, blockers []assistantwire.TodoActiveBlocker) *assistantwire.TodoWait {
	ref := strings.TrimSpace(w.Target.Ref)
	if w.WaitingOn == assistantwire.WaitDependency || w.WaitingOn == assistantwire.WaitExternal {
		for _, b := range blockers {
			if b.TargetTitle != "" && strings.TrimSpace(b.TargetRef) == ref {
				out := PrerequisiteWait(BlockerTodo{ID: wireids.TodoID(ref), Title: b.TargetTitle, Status: b.TargetStatus})
				out.Until, out.Since = utc(w.Until), utc(at)
				return &out
			}
		}
	}
	out := &assistantwire.TodoWait{
		Kind:      assistantwire.TodoWaitKindExternalEvent,
		WaitingOn: cmp.Or(firstLine(w.Target.Summary), ref),
		Reason:    firstLine(w.Reason),
		Until:     utc(w.Until),
		Since:     utc(at),
	}
	switch w.WaitingOn {
	case assistantwire.WaitUser:
		out.Kind = assistantwire.TodoWaitKindPersonReply
	case assistantwire.WaitDate:
		out.Kind = assistantwire.TodoWaitKindDate
		out.WakeAt = out.Until
	case assistantwire.WaitDependency:
		if w.Target.Kind == assistantwire.WaitTargetTodo {
			out.Kind = assistantwire.TodoWaitKindTodoHandoff
			out.HandoffTodoID = wireids.TodoID(ref)
			out.WaitingOn = firstLine(w.Target.Summary)
		}
	}
	switch w.Target.Kind {
	case assistantwire.WaitTargetPR, assistantwire.WaitTargetIssue, assistantwire.WaitTargetChat, assistantwire.WaitTargetURL:
		if u, err := url.Parse(ref); err == nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") {
			out.URL = ref
		}
	}
	if w.Target.Kind == assistantwire.WaitTargetPR {
		out.WaitingOn = cmp.Or(firstLine(w.Target.Summary), shortPRLabel(out.URL), ref)
	}
	return out
}

// RepoGateWait is Facts.RepoGate for the open delivery PR at prURL holding repository's gate, blocked by blocker ("" when
// it names none).
func RepoGateWait(repository, prURL string, blocker assistantwire.TodoWaitPRBlocker) *assistantwire.TodoWait {
	w := &assistantwire.TodoWait{
		Kind:      assistantwire.TodoWaitKindPrMerge,
		WaitingOn: cmp.Or(shortPRLabel(prURL), repository),
		URL:       prURL,
	}
	if blocker != "" {
		w.PrBlockers = []assistantwire.TodoWaitPRBlocker{blocker}
	}
	return w
}

// PrerequisiteWait uses the same linked to-do kind as a runtime WaitDependency on another to-do.
func PrerequisiteWait(target BlockerTodo) assistantwire.TodoWait {
	w := assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindTodoHandoff, WaitingOn: target.Title}
	if target.Status != "" {
		w.HandoffTodoID = target.ID
	}
	return w
}

// BlockerWait renders a persisted blocker edge.
func BlockerWait(b assistantwire.TodoActiveBlocker) assistantwire.TodoWait {
	if b.TargetTitle != "" {
		return PrerequisiteWait(BlockerTodo{ID: wireids.TodoID(b.TargetRef), Title: b.TargetTitle, Status: b.TargetStatus})
	}
	label, u := ExternalBlockerDisplay(b.TargetRef)
	kind := assistantwire.TodoWaitKindExternalEvent
	if b.Kind == assistantwire.TodoActiveBlockerKindExternalPr {
		kind = assistantwire.TodoWaitKindPrMerge
	}
	return assistantwire.TodoWait{Kind: kind, WaitingOn: label, URL: u}
}

// WaitTodoTarget returns the to-do identity carried by a stored external wait.
func WaitTodoTarget(state assistantwire.TodoDisplayState) wireids.TodoID {
	switch state.WaitSource {
	case "todo", "todo_done", "todo_stage", "todo_handoff":
		return wireids.TodoID(state.WaitReference)
	}
	return ""
}

func canonicalExternalWait(f *Facts) (*assistantwire.TodoWait, *assistantwire.TodoActiveBlocker) {
	wait, blocker := canonicalWaitEvidence(f)
	wait.WakeAt = f.Canonical.WakeAt
	if !wait.WakeAt.IsZero() {
		wait.Until = wait.WakeAt
	}
	return wait, blocker
}

func canonicalWaitEvidence(f *Facts) (*assistantwire.TodoWait, *assistantwire.TodoActiveBlocker) {
	state := f.Canonical
	ref := state.WaitReference
	if i := slices.IndexFunc(f.ActiveBlockers, func(b assistantwire.TodoActiveBlocker) bool {
		return b.State == assistantwire.TodoBlockerStateActive && b.TargetRef == ref
	}); i >= 0 {
		blocker := &f.ActiveBlockers[i]
		return copyWait(BlockerWait(*blocker)), blocker
	}
	if f.CanonicalWaitTodo != nil {
		return copyWait(PrerequisiteWait(*f.CanonicalWaitTodo)), nil
	}
	if sv := f.Supervision; sv != nil && sv.Parked != nil {
		evidence := sv.Parked.Evidence
		if state.WaitSource == "legacy_supervision" || evidence != nil && (evidence.Target == ref || evidence.URL == ref) {
			return buildParkedWait(sv), nil
		}
	}
	if w := f.WaitState; w != nil && w.Target.Ref == ref {
		return buildRuntimeWait(w, f.RuntimeAt, f.ActiveBlockers), nil
	}
	label, url := ExternalBlockerDisplay(ref)
	w := &assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindExternalEvent, WaitingOn: label, URL: url}
	switch state.WaitSource {
	case "pull_request", "pr", "pr_merged", "merge_review":
		w.Kind = assistantwire.TodoWaitKindPrMerge
	case "person_reply":
		w.Kind = assistantwire.TodoWaitKindPersonReply
	case "date":
		w.Kind = assistantwire.TodoWaitKindDate
	}
	return w, nil
}

// copyWait is a row's own copy of a wait the facts carry, so the row never shares the facts' value.
// ledgerWait is the external wait recorded on open to-do f itself (Facts.WaitingKind), nil when there is none. A wait
// on the owner (owner_decision, owner_action) is not one: it reaches the owner as an ask, never as Waiting. The text
// recorded with it is the wait's reason, what the to-do waits for in the words it was saved with ("the deploy"); the
// moment the wait began is not recorded, so it has no since.
func (f *Facts) ledgerWait() *assistantwire.TodoWait {
	if f.WaitingKind != string(assistantwire.TodoJourneyWaitingExternal) || f.closed() {
		return nil
	}
	return &assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindExternalEvent, Reason: firstLine(f.WaitingOn)}
}

func copyWait(w assistantwire.TodoWait) *assistantwire.TodoWait {
	w.PrBlockers = slices.Clone(w.PrBlockers)
	return &w
}

func buildPRWait(pr PRStatus) *assistantwire.TodoWait {
	target := shortPRLabel(pr.URL)
	title := strings.TrimSpace(pr.Title)
	reason := ""
	if target == "" {
		target = title
	} else if title != "" && title != target {
		reason = title
	}
	var blockers []assistantwire.TodoWaitPRBlocker
	if pr.Conflicts {
		blockers = append(blockers, assistantwire.TodoWaitPRBlockerConflicts)
	}
	switch pr.Review {
	case "changes_requested":
		blockers = append(blockers, assistantwire.TodoWaitPRBlockerChangesRequested)
	case "required", "review_required":
		blockers = append(blockers, assistantwire.TodoWaitPRBlockerReviewRequired)
	}
	switch pr.Checks {
	case "failure", "failing":
		blockers = append(blockers, assistantwire.TodoWaitPRBlockerChecksFailing)
	case "pending":
		blockers = append(blockers, assistantwire.TodoWaitPRBlockerChecksPending)
	}
	return &assistantwire.TodoWait{
		Kind:       assistantwire.TodoWaitKindPrMerge,
		WaitingOn:  target,
		Reason:     reason,
		URL:        strings.TrimSpace(pr.URL),
		PrBlockers: blockers,
	}
}

func shortPRLabel(raw string) string {
	clean := strings.TrimSpace(raw)
	if idx := strings.IndexAny(clean, "#?"); idx >= 0 {
		clean = clean[:idx]
	}
	sep := strings.Index(clean, "://")
	if sep < 0 {
		return ""
	}
	rest := clean[sep+3:]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return ""
	}
	path := strings.Trim(rest[slash:], "/")
	if path == "" {
		return ""
	}
	segs := strings.Split(path, "/")
	if len(segs) < 4 {
		return ""
	}
	n, err := strconv.Atoi(segs[len(segs)-1])
	if err != nil || n <= 0 {
		return ""
	}
	if segs[len(segs)-2] == "pull" {
		return fmt.Sprintf("PR #%d", n)
	}
	if len(segs) >= 5 && segs[len(segs)-3] == "-" && segs[len(segs)-2] == "merge_requests" {
		return fmt.Sprintf("MR !%d", n)
	}
	return ""
}

func buildUsageLimitWait(rn run) *assistantwire.TodoWait {
	w := &assistantwire.TodoWait{
		Kind:      assistantwire.TodoWaitKindUsageLimit,
		WaitingOn: strings.TrimSpace(rn.title()),
		Since:     utc(rn.since()),
	}
	if rn.s.Work != nil && !rn.s.Work.WakeAt.IsZero() {
		w.WakeAt = utc(rn.s.Work.WakeAt)
	} else if reset := usageLimitReset(*rn.s); reset != nil && !reset.IsZero() {
		w.WakeAt = utc(*reset)
	}
	return w
}

func buildRunWaitsWait(rn run) *assistantwire.TodoWait {
	on := waitsOn(*rn.s)
	work := rn.s.Work
	kind := assistantwire.TodoWaitKindExternalEvent
	if on == proto.WaitAgent {
		kind = assistantwire.TodoWaitKindAgent
	}
	w := &assistantwire.TodoWait{
		Kind:  kind,
		Since: utc(rn.since()),
	}
	if work != nil {
		if on == proto.WaitAgent && work.Agent != nil {
			w.WaitingOn = strings.TrimSpace(work.Agent.Label)
		}
		if w.WaitingOn == "" && work.CI != nil && work.CI.Number > 0 {
			w.WaitingOn = fmt.Sprintf("PR #%d", work.CI.Number)
		}
		w.Reason = strings.TrimSpace(work.Wait)
		if w.Reason == "" {
			w.Reason = strings.TrimSpace(work.Line)
		}
		w.WakeCondition = strings.TrimSpace(work.Then)
		if !work.WakeAt.IsZero() {
			w.WakeAt = utc(work.WakeAt)
		}
		if work.CI != nil {
			if !work.CI.FallbackAt.IsZero() {
				w.Until = utc(work.CI.FallbackAt)
			}
			if repo := strings.Trim(strings.TrimSpace(work.CI.Repo), "/"); repo != "" && work.CI.Number > 0 {
				w.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, work.CI.Number)
			}
		}
	}
	return w
}
