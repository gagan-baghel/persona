package assistant

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The To-dos SOP on the hub (docs/assistant/todo-status-sop.md, #3483): where each to-do shows, by the same decision
// table as the clients' copies (web/src/lib/todo-triage.ts, apple/Shared/TodoTriage.swift, Android's TodoTriage.kt).
// The hub needs the sections to tell when a leader's task is stuck (leader_reports.go). It is one more copy, not a
// second definition: it reads the to-dos and sessions as the apps get them (GET /api/v1/todos, the decorated session
// lists) and passes the clients' shared cases (spec/fixtures/triage, todo_triage_test.go).

// The SOP's sections, in the page's order: what the owner has to act on, the unfinished work, what just finished, what
// finished and was seen but nobody closed (Check and close, #19378), then the folded ones, Done last (#5707).
const (
	triageWaiting   = "waiting"
	triageWorking   = "working"
	triageJustDone  = "just_done"
	triageCheck     = "check"
	triagePR        = "pr"
	triageOther     = "other"
	triageShelved   = "shelved"
	triageDone      = "done"
	triageCancelled = "cancelled"
)

var triageSections = []string{triageWaiting, triageWorking, triagePR, triageOther, triageJustDone, triageCheck, triageShelved, triageDone, triageCancelled}

// The SOP's rules, by name.
const (
	ruleFailedStart    = "failed_start"
	ruleCancelled      = "cancelled"
	ruleSuperseded     = "superseded"
	ruleAgentAsks      = "agent_asks"
	ruleOwnerDecides   = "owner_decides"
	ruleAgentRunning   = "agent_running"
	ruleParked         = "parked"
	ruleClosed         = "closed"
	ruleAccepted       = "accepted"
	ruleDeployed       = "deployed"
	ruleFinishedUnseen = "finished_unseen"
	ruleSeen           = "seen"
	rulePROpen         = "pr_open"
	ruleStale          = "stale"
	ruleRest           = "rest"
)

const (
	// triageShelveAfter: no activity for this long, nothing of it running: shelved.
	triageShelveAfter = 48 * time.Hour
	// triageJustDoneFor: a concern's fresh report is Just finished for this long unless seen; earlier, Done.
	triageJustDoneFor = 24 * time.Hour
	// triageLimitGrace: how long past its reset a usage-limit wait still counts (limitResumeGrace, the web's GRACE_MS).
	triageLimitGrace = 10 * time.Minute
)

// todoTriage is where a to-do shows: its section, the rule that put it there, and the last moment anything of it moved
// (zero when nothing says).
type todoTriage struct {
	Section string
	Rule    string
	Last    time.Time
}

// triageLookup finds a session as the apps get it (its state worked out); false when the hub does not list it.
type triageLookup func(machine, session string) (proto.Session, bool)

// triageAgents are the agents the apps see on a to-do: dismissed ones are not sent (formatTodo).
func triageAgents(t Todo) []TodoAgent {
	out := make([]TodoAgent, 0, len(t.Agents))
	for _, a := range t.Agents {
		if a.DismissedAt == nil {
			out = append(out, a)
		}
	}
	return out
}

// triageStateOf is a session's state as the apps read it (the web's stateOf).
func triageStateOf(s proto.Session) string {
	switch {
	case s.State != "":
		return s.State
	case s.Status == proto.StatusOffline:
		return "offline"
	case s.Status == proto.StatusWorking:
		return proto.StateWorking
	case s.Status == proto.StatusBlocked || s.PendingInteractions > 0:
		return proto.StateNeedsYou
	}
	return proto.StateIdle
}

// triageStopped: stopped the way an interrupted turn is, unread or idle (the web's usage-limit.ts stopped).
func triageStopped(s proto.Session) bool {
	if s.State == proto.StateUnread || s.State == proto.StateIdle {
		return true
	}
	if s.State != "" {
		return false
	}
	return s.Status != proto.StatusWorking && s.Status != proto.StatusOffline && s.Status != proto.StatusBlocked && s.PendingInteractions == 0
}

// triageUsageLimit: stopped on a usage limit whose reset is ahead or not known (the web's usageLimitAgent).
func triageUsageLimit(s proto.Session, now time.Time) bool {
	if s.TurnError == "" || s.TurnErrorKind != proto.TurnErrorUsageLimit || !triageStopped(s) {
		return false
	}
	reset := s.TurnErrorResetsAt
	if reset == nil && s.Work != nil && !s.Work.ResetsAt.IsZero() {
		workReset := s.Work.ResetsAt
		reset = &workReset
	}
	return reset == nil || !now.After(reset.Add(triageLimitGrace))
}

// triageInterrupted: cut off by a model error, not a usage limit (the web's interruptedAgent).
func triageInterrupted(s proto.Session, now time.Time) bool {
	if s.TurnError == "" || (s.Work != nil && s.Work.Deferred) || triageUsageLimit(s, now) {
		return false
	}
	st := triageStateOf(s)
	return st == proto.StateUnread || st == proto.StateIdle
}

// triageAgentWaits: its turn ended and something brings it back (the web's agentWaits, the hub's agentWaits with the
// apps' reading of the state).
func triageAgentWaits(s proto.Session) bool {
	st := triageStateOf(s)
	if st == proto.StateWorking {
		return s.BackgroundWorking
	}
	w := s.Work
	return st != proto.StateNeedsYou && st != proto.StateUnread && w != nil && w.Phase == proto.WorkBlocked &&
		(w.On == proto.WaitAgent || w.On == proto.WaitExternal || w.On == proto.WaitTransient)
}

// triageStatus is the to-do's status as the apps work it out (the web's todoStatus): failed, done, needs_you,
// interrupted, usage_limit, unread, working, waiting, follow_up, not_started.
func triageStatus(t Todo, look triageLookup, now time.Time) string {
	if t.StartError != "" {
		return "failed"
	}
	if t.DoneAt != nil {
		return "done"
	}
	var active []TodoAgent
	for _, a := range triageAgents(t) {
		if a.ReleasedAt == nil {
			active = append(active, a)
		}
	}
	if len(active) == 0 {
		if t.Responsible != nil {
			return "follow_up"
		}
		return "not_started"
	}
	var interrupted, limited, unread, working, waiting bool
	for _, a := range active {
		if a.StartError != "" {
			continue // a failed start counts as stopped
		}
		var s proto.Session
		found := false
		if look != nil {
			s, found = look(a.MachineID, a.SessionID)
		}
		st := "offline"
		if found {
			st = triageStateOf(s)
		}
		if st == proto.StateNeedsYou {
			return "needs_you"
		}
		switch {
		case found && triageUsageLimit(s, now):
			limited = true
		case found && triageInterrupted(s, now) && (proto.UnrecoverableTurnErrorCode(s.TurnError) != "" ||
			s.TurnErrorKind == proto.TurnErrorUnrecoverable || s.TurnErrorCode == proto.TurnErrorCompactionSealed):
			interrupted = true
		case len(active) > 1 && st != proto.StateWorking && found && triageAgentWaits(s):
			waiting = true
		case found && triageInterrupted(s, now):
			interrupted = true
		case st == proto.StateUnread:
			unread = true
		case found && triageAgentWaits(s):
			waiting = true
		case st == proto.StateWorking || found && s.Starting:
			working = true
		}
	}
	switch {
	case interrupted && !working && !waiting && (t.Supervision == nil || t.Supervision.State != "parked"):
		return "interrupted"
	case limited:
		return "usage_limit"
	case unread:
		return "unread"
	case working:
		return "working"
	case waiting:
		return "waiting"
	}
	return "follow_up"
}

// triageLatestReview is the latest review, if any.
func triageLatestReview(v *Supervision) *TaskReview {
	if v == nil || len(v.Reviews) == 0 {
		return nil
	}
	return &v.Reviews[len(v.Reviews)-1]
}

// acceptanceStands: the latest review accepted it and none came since, even when the hub reopened it (the web's
// acceptanceStands, the SOP's "Accepted tasks").
func acceptanceStands(t Todo) bool {
	r := triageLatestReview(t.Supervision)
	return t.Supervision != nil && t.Supervision.State == reviewAccepted && r != nil && r.Verdict == reviewAccepted
}

// triageReviewState is the current review for the task list. A decision from before reopening stays in history;
// an accepted task stays accepted while its acceptance stands.
func triageReviewState(t Todo) string {
	if t.Supervision == nil {
		return ""
	}
	if ownerDecisionReturned(t.Supervision) {
		return ""
	}
	st := t.Supervision.State
	if st == reviewNeedsUser && t.ReopenedAt != nil {
		if r := triageLatestReview(t.Supervision); r == nil || r.At.Before(*t.ReopenedAt) {
			return "" // the previous round's decision stays in review history
		}
	}
	if st == reviewUserCheck && t.DoneAt != nil {
		return reviewAccepted
	}
	if t.DoneAt == nil && (st == reviewAccepted && !acceptanceStands(t) || st == reviewCancelled) {
		return ""
	}
	return st
}

// triageOpenAsk is the ask the to-do waits on, when a whole one is there (the web's openAsk).
func triageOpenAsk(a *todoAsk) *todoAsk {
	if a == nil || a.Verdict == "" || a.AskedAt.IsZero() {
		return nil
	}
	return a
}

func later(a time.Time, b *time.Time) time.Time {
	if b != nil && b.After(a) {
		return *b
	}
	return a
}

// triageLastActivity is the last moment the to-do or any of its agents moved (the web's lastActivity); a restore from
// Shelved counts as one.
func triageLastActivity(t listedTodo, look triageLookup, restoredAt time.Time, includeExternal bool) time.Time {
	last := later(t.UpdatedAt, &t.CreatedAt)
	last = later(last, t.ReopenedAt)
	last = later(last, t.DoneAt)
	if v := t.Supervision; v != nil {
		last = later(last, &v.UpdatedAt)
		if v.Progress != nil {
			last = later(last, &v.Progress.At)
		}
		if r := triageLatestReview(v); r != nil {
			last = later(last, &r.At)
		}
	}
	if t.Delivery != nil {
		last = later(last, &t.Delivery.At)
	}
	if t.Ask != nil {
		last = later(last, &t.Ask.AskedAt)
	}
	if includeExternal && t.ExternalRun != nil {
		last = later(last, &t.ExternalRun.UpdatedAt)
	}
	last = later(last, &restoredAt)
	for _, a := range triageAgents(t.Todo) {
		if a.ReleasedAt != nil || look == nil {
			continue
		}
		if s, ok := look(a.MachineID, a.SessionID); ok {
			last = later(last, &s.UpdatedAt)
			last = later(last, &s.StateSince)
		}
	}
	return last
}

const triagePRStatusFreshFor = 15 * time.Minute

func triageNormalizePRURL(raw string) string { return taskapp.NormalizePRURL(raw) }

// triageOpenPRs are t's PRs with a fresh observation saying open and non-draft: its current PR first, then its earlier
// ones newest first (#7935). Stale, absent or mismatched facts count for nothing.
func triageOpenPRs(t Todo, now time.Time) []TodoPRStatus {
	fresh := func(f TodoPRStatus) bool {
		age := now.Sub(f.CheckedAt)
		return f.State == "open" && !f.Draft && !f.CheckedAt.IsZero() && age >= 0 && age <= triagePRStatusFreshFor
	}
	var out []TodoPRStatus
	if f := t.PRStatus; f != nil && t.PRURL != "" && triageNormalizePRURL(t.PRURL) == triageNormalizePRURL(f.URL) && fresh(*f) {
		out = append(out, *f)
	}
	for _, f := range t.OtherPRs {
		if triageNormalizePRURL(f.URL) != triageNormalizePRURL(t.PRURL) && fresh(f) {
			out = append(out, f)
		}
	}
	return out
}

// openPRSnapshotState maps fresh open non-draft PR facts (or a non-draft target repo gate) to a snapshot status key.
// Empty when no open non-draft PR applies.
func openPRSnapshotState(prs []TodoPRStatus, gate *assistantwire.RepoGate) string {
	if len(prs) > 0 {
		for _, p := range prs {
			if p.Conflicts {
				return "pr_conflicts"
			}
		}
		for _, p := range prs {
			if p.Review == "changes_requested" {
				return "pr_changes_requested"
			}
		}
		for _, p := range prs {
			if p.Checks == "failure" || p.Checks == "failing" {
				return "pr_checks_failed"
			}
		}
		for _, p := range prs {
			if p.Review == "required" || p.Review == "review_required" {
				return "pr_in_review"
			}
		}
		for _, p := range prs {
			if p.Checks == "pending" {
				return "pr_checks_pending"
			}
		}
		return "pr_waiting_merge"
	}
	if !repoGateOpenNonDraftPR(gate) {
		return ""
	}
	switch gate.State {
	case repoGateBlockedConflict:
		return "pr_conflicts"
	case repoGateBlockedChanges:
		return "pr_changes_requested"
	case repoGateBlockedCI:
		return "pr_checks_failed"
	case repoGateAwaitingReview:
		return "pr_in_review"
	case repoGateChecksPending:
		if strings.EqualFold(strings.TrimSpace(gate.Reason), "checks_pending") {
			return "pr_checks_pending"
		}
		return "pr_waiting_merge"
	default:
		return ""
	}
}

// triageWaitingForMerge requires a fresh observation of an open, non-draft PR of the task, its current one or an
// earlier one still open (#7935). PR facts are display signals on the existing todo lifecycle: active Agents and
// genuine owner decisions retain priority, while stale or legacy delivery/stage hints cannot claim that a PR is
// waiting for merge.
func triageWaitingForMerge(t listedTodo, status string, now time.Time) bool {
	if t.DoneAt != nil || len(triageOpenPRs(t.Todo, now)) == 0 {
		return false
	}
	if status == "failed" || status == "needs_you" || status == "interrupted" || status == "working" || status == "waiting" {
		return false
	}
	if !t.decisionHidden() && (triageReviewState(t.Todo) == reviewNeedsUser || triageReviewState(t.Todo) == reviewUserCheck || t.Ask != nil && (t.Ask.Outcome == outcomeDecide || t.Ask.Outcome == outcomeCannot)) {
		return false
	}
	return true
}

// triageDueBy is the moment a to-do is due by: its due_at, or the end of its due day in loc; false without either.
func triageDueBy(t Todo, loc *time.Location) (time.Time, bool) {
	if t.DueAt != nil {
		return *t.DueAt, true
	}
	if loc == nil {
		loc = time.UTC
	}
	day, err := time.ParseInLocation("2006-01-02", t.DueDate, loc)
	if err != nil {
		return time.Time{}, false
	}
	return day.AddDate(0, 0, 1).Add(-time.Second), true
}

// triageShelvable: a task (an agent was linked, or a conversation handed it out) with no due date ahead. An open concern
// never is (docs/assistant/todos.md "Concerns", #3582): it waits for the secretary's report, however long, and sits in
// Working while an agent of it runs, else in Other open (triageTodo keeps it out of Done too). The web has the same rule
// and shared fixtures; iOS and Android follow in their own PRs. triageRelatedRoots also keeps an open concern in a row
// of its own; a closed concern groups like any closed to-do.
func triageShelvable(t Todo, now time.Time, loc *time.Location) bool {
	if t.Kind == db.KindConcern {
		return false
	}
	if due, ok := triageDueBy(t, loc); ok && !due.Before(now) {
		return false
	}
	return len(triageAgents(t)) > 0 || t.Origin != ""
}

// triageTodo places one to-do by the SOP's decision table, first match wins (docs/assistant/todo-status-sop.md). Seen
// can file an unsupervised finished turn (#5707), in Check and close and still open, never in Done (#19378); a supervised
// or unaccepted delivery stays awaiting review (#5732).
// restoredAt is a restore from Shelved (zero on the hub: restores are kept on each device); loc is the user's zone, for
// a due day; superseded: a failed start whose row's work really finished (triageSupersededFailedStarts, #3713).
func triageExecuting(t Todo, look triageLookup) bool {
	if look == nil {
		return false
	}
	for _, a := range t.Agents {
		if a.ReleasedAt != nil || a.StartError != "" {
			continue
		}
		if s, ok := look(a.MachineID, a.SessionID); ok && todoruntime.SessionActive(s) {
			return true
		}
	}
	return false
}

func triageTodo(t listedTodo, look triageLookup, now, restoredAt time.Time, loc *time.Location, superseded bool) todoTriage {
	last := triageLastActivity(t, look, restoredAt, false)
	status := triageStatus(t.Todo, look, now)
	// Seen files an unsupervised finished turn (#5707), never a task that still needs its supervisor's acceptance (#5732).
	// Explicit closure and acceptance are already Done; Seen does not move them through awaiting review.
	seen := func(at time.Time) bool { return t.SeenAt != nil && !t.SeenAt.Before(at) }
	fresh := func(at time.Time) bool { return now.Sub(at) < triageJustDoneFor && !seen(at) }
	ask := triageOpenAsk(t.Ask)
	at := func(section, rule string) todoTriage { return todoTriage{Section: section, Rule: rule, Last: last} }
	review := triageReviewState(t.Todo)
	// An open concern closes only with the secretary's report: nothing else files it with the finished ones.
	concern := t.Kind == db.KindConcern && t.DoneAt == nil
	// rule 8's signals: a turn nobody has seen, a review not done yet, an ask that says done / please verify
	finished := status == "unread" || review == reviewPending || ask != nil && (ask.Outcome == "" || ask.Outcome == outcomeDone)
	acceptanceRequired := review == reviewPending || t.Supervision != nil && t.Supervision.Supervisor != ""
	// accepted or delivered work keeps its finished semantics whatever its PR facts say (#7614, #5732)
	settled := !concern && (acceptanceStands(t.Todo) || t.Delivery != nil && t.Delivery.State == deliveryLive)

	switch {
	case t.Cancelled():
		return at(triageCancelled, ruleCancelled)
	case status == "failed":
		if superseded { // the same piece of work finished in a related to-do: history, nothing left to retry
			return at(triageDone, ruleSuperseded)
		}
		if now.Sub(last) < triageShelveAfter {
			return at(triageWaiting, ruleFailedStart)
		}
		if concern {
			return at(triageOther, ruleRest)
		}
		return at(triageDone, ruleFailedStart)
	case status == "needs_you" || status == "interrupted":
		return at(triageWaiting, ruleAgentAsks)
	case t.DoneAt == nil && (t.Delivery.waitsForOwner() ||
		!t.decisionHidden() && (review == reviewUserCheck || review == reviewNeedsUser || ask != nil && (ask.Outcome == outcomeDecide || ask.Outcome == outcomeCannot))):
		return at(triageWaiting, ruleOwnerDecides)
	case t.DoneAt == nil && review == reviewParked && triageExecuting(t.Todo, look):
		return at(triageWorking, ruleAgentRunning)
	case !settled && !(finished && (!seen(last) || acceptanceRequired) && review != reviewParked) && triageWaitingForMerge(t, status, now):
		// rule 9 after rule 8: a turn or review nobody has looked at stays Just finished even with its PR open. A parked
		// hold is its supervisor's reading of the latest turn, so an agent session left unread does not hide its PR.
		return at(triagePR, rulePROpen)
	case t.DoneAt == nil && review == reviewParked:
		// Generic external waiting is not execution and cannot hide an explicit supervisor hold.
		return at(triagePR, ruleParked)
	case status == "working" || status == "waiting":
		return at(triageWorking, ruleAgentRunning)
	case t.DoneAt != nil:
		// Ordinary explicit completion is Done; a concern's report stays fresh for a day (#3582, #5732).
		return at(cond(t.Kind == db.KindConcern && fresh(*t.DoneAt), triageJustDone, triageDone), ruleClosed)
	case !concern && acceptanceStands(t.Todo):
		return at(triageDone, ruleAccepted)
	case !concern && t.Delivery != nil && t.Delivery.State == deliveryLive:
		// Live is delivery, not acceptance. Until a review or the owner closes it, it stays open and awaiting review (#5732).
		return at(triageJustDone, ruleFinishedUnseen)
	case finished && (!seen(last) || acceptanceRequired):
		return at(triageJustDone, ruleFinishedUnseen)
	case triageShelvable(t.Todo, now, loc) && now.Sub(last) >= triageShelveAfter:
		// rule 10 before 9a: a seen finished turn nobody closed shelves after 48 h without a move, as any task does
		return at(triageShelved, ruleStale)
	case finished && !concern:
		// rule 9a: seen since it last moved, no PR waits on the owner, and nobody closed it, so it stays open for the
		// owner to check and tick (#19378); an open concern waits for its report in Other open instead
		return at(triageCheck, ruleSeen)
	}
	return at(triageOther, ruleRest)
}

func cond[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}

// triageCountsAsOpen: the header's open count takes it (the web's countsAsOpen): not closed, not accepted or deployed,
// not shelved; a failed start counts while it waits on the owner.
func triageCountsAsOpen(t Todo, tr todoTriage) bool {
	if tr.Rule == ruleFailedStart {
		return tr.Section == triageWaiting
	}
	if t.DoneAt != nil || tr.Section == triageShelved || tr.Section == triageDone {
		return false
	}
	return tr.Rule != ruleAccepted && tr.Rule != ruleDeployed
}

// ---- related to-dos ----

// triageRelatedKeys are the keys that make two to-dos the same piece of work (delegated to projection.RelatedKeys).
func triageRelatedKeys(t Todo) []string {
	return projection.RelatedKeys(projection.Facts{Title: t.Title, PlanID: t.PlanID, PRURL: t.PRURL})
}

// triageGroup is one row: related to-dos led by the most urgent.
type triageGroup struct {
	Section string
	Lead    listedTodo
	Members []listedTodo // the lead first, then by section and recency
	Last    time.Time
	Triage  map[string]todoTriage
}

// triageResult is every to-do placed: rows by section, and the header's counts.
type triageResult struct {
	Sections                           map[string][]triageGroup
	Open, Shelved, Finished, Cancelled int
}

// triageRelatedRoots is the row each to-do is in (the web's relatedRoots): open, completed and cancelled to-dos are
// three separate sides, so cancellation never disappears into a completed row (#5732). An open concern never joins
// another row or has another to-do joined to it; a closed concern groups like any closed to-do.
func triageRelatedRoots(list []listedTodo) func(string) string {
	parent := map[string]string{}
	for _, t := range list {
		parent[t.ID] = t.ID
	}
	var find func(string) string
	find = func(id string) string {
		r := id
		for parent[r] != r {
			r = parent[r]
		}
		parent[id] = r
		return r
	}
	owner := map[string]string{}
	for _, t := range list {
		if t.DoneAt == nil && t.Kind == db.KindConcern {
			continue
		}
		side := cond(t.DoneAt != nil, "c", "o")
		if t.Cancelled() {
			side = "x"
		}
		for _, k := range triageRelatedKeys(t.Todo) {
			key := side + "|" + k
			if other, ok := owner[key]; ok {
				parent[find(t.ID)] = find(other)
			} else {
				owner[key] = t.ID
			}
		}
	}
	return find
}

func supersededFacts(t Todo) projection.Facts {
	return projection.Facts{
		ID: t.ID, Title: t.Title, PRURL: t.PRURL, PlanID: t.PlanID, Kind: t.Kind,
		DoneAt: t.DoneAt, UpdatedAt: t.UpdatedAt, StartError: t.StartError, SomedayUntil: t.SomedayUntil,
		CancelledAt: t.CancelledAt, DoneBy: cond(t.Cancelled(), db.DoneByCancelled, t.DoneBy),
	}
}

// triageSupersededFailedStarts delegates to projection.SupersededAt (#3713, #21809).
func triageSupersededFailedStarts(list []listedTodo, now time.Time) map[string]bool {
	facts := make([]projection.Facts, len(list))
	for i, t := range list {
		facts[i] = supersededFacts(t.Todo)
	}
	return projection.SupersededAt(facts, now)
}

// triagePlace places each to-do of list by id, as triageTodos does (a failed start superseded by its row's finished
// work included); the direction tree reads the same places (direction_tree.go).
func triagePlace(list []listedTodo, look triageLookup, now time.Time, loc *time.Location) map[string]todoTriage {
	superseded := triageSupersededFailedStarts(list, now)
	placed := make(map[string]todoTriage, len(list))
	for _, t := range list {
		placed[t.ID] = triageTodo(t, look, now, time.Time{}, loc, superseded[t.ID])
	}
	return placed
}

// triageTodos places every to-do and merges related ones into rows (the web's triageTodos): closed and open to-dos never
// share a row, and an open concern always has a row of its own; a row takes its lead's section (a superseded failed start
// never leads); rows go most recently active first. includeQuiet false leaves quiet tasks out, as the sidebar's badge does.
func triageTodos(list []listedTodo, look triageLookup, now time.Time, loc *time.Location, includeQuiet bool) triageResult {
	if !includeQuiet {
		list = slices.DeleteFunc(slices.Clone(list), func(t listedTodo) bool { return t.Quiet })
	}
	placed := triagePlace(list, look, now, loc)
	find := triageRelatedRoots(list)
	var roots []string
	byRoot := map[string][]listedTodo{}
	for _, t := range list {
		r := find(t.ID)
		if _, ok := byRoot[r]; !ok {
			roots = append(roots, r)
		}
		byRoot[r] = append(byRoot[r], t)
	}
	res := triageResult{Sections: map[string][]triageGroup{}}
	for _, t := range list {
		tr := placed[t.ID]
		if triageCountsAsOpen(t.Todo, tr) {
			res.Open++
		}
		if tr.Section == triageShelved {
			res.Shelved++
		}
		if tr.Section == triageCancelled {
			res.Cancelled++
		}
	}
	res.Finished = len(list) - res.Open - res.Shelved - res.Cancelled
	order := func(s string) int { return slices.Index(triageSections, s) }
	for _, r := range roots {
		members := byRoot[r]
		slices.SortStableFunc(members, func(a, b listedTodo) int {
			ta, tb := placed[a.ID], placed[b.ID]
			behind := func(t todoTriage) int { return cond(t.Rule == ruleSuperseded, 1, 0) }
			return cmp.Or(cmp.Compare(order(ta.Section), order(tb.Section)), cmp.Compare(behind(ta), behind(tb)),
				tb.Last.Compare(ta.Last), strings.Compare(a.ID, b.ID))
		})
		g := triageGroup{Lead: members[0], Members: members, Section: placed[members[0].ID].Section, Triage: map[string]todoTriage{}}
		for _, m := range members {
			g.Triage[m.ID] = placed[m.ID]
			last := placed[m.ID].Last
			g.Last = later(g.Last, &last)
		}
		res.Sections[g.Section] = append(res.Sections[g.Section], g)
	}
	for s, gs := range res.Sections {
		slices.SortStableFunc(gs, func(a, b triageGroup) int {
			return cmp.Or(b.Last.Compare(a.Last), strings.Compare(a.Lead.ID, b.Lead.ID))
		})
		res.Sections[s] = gs
	}
	return res
}
