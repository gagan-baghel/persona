package taskapp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/inboxfollow"
	"github.com/nwverse/persona/server/internal/assistant/inboxfollow/inboxfollowadapt"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	taskprojection "github.com/nwverse/persona/server/internal/assistant/task/projection"
	wire "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// HandoffTaskRef carries the minimal task snapshot needed for deterministic single-task handoff resolution.
// Fields remain unexported so application packages do not declare exported data records.
type HandoffTaskRef struct {
	id         string
	title      string
	open       bool
	eligible   bool
	origin     string
	supervisor string
}

// NewHandoffTaskRef builds a HandoffTaskRef from raw task fields.
func NewHandoffTaskRef(id, title string, open, eligible bool, origin, supervisor string) HandoffTaskRef {
	return HandoffTaskRef{
		id:         strings.TrimSpace(id),
		title:      strings.TrimSpace(title),
		open:       open,
		eligible:   eligible,
		origin:     strings.TrimSpace(origin),
		supervisor: strings.TrimSpace(supervisor),
	}
}

// ResolveHandoffTaskID deterministically resolves the unique open non-personal/non-concern task for a handoff target.
// Shared/multi-task sessions (main, background supervisor, direction leaders, or space conversations) always return
// ("", ""). Assistant conversations matching 0 or >=2 open tasks also return ("", "") — never creating a task.
func ResolveHandoffTaskID(
	hintedTodoID string,
	isAgent bool,
	sessionID string,
	isSharedSession bool,
	lookupTask func(id string) (HandoffTaskRef, bool),
	lookupAgentTask func() (HandoffTaskRef, bool),
	allTasks []HandoffTaskRef,
) (todoID, title string) {
	if isSharedSession {
		return "", ""
	}
	if hinted := strings.TrimSpace(hintedTodoID); hinted != "" {
		if lookupTask != nil {
			if ref, ok := lookupTask(hinted); ok && ref.id != "" && ref.open && ref.eligible {
				return ref.id, ref.title
			}
		}
		return "", ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", ""
	}
	if isAgent {
		if lookupAgentTask != nil {
			if ref, ok := lookupAgentTask(); ok && ref.id != "" && ref.open && ref.eligible {
				return ref.id, ref.title
			}
		}
		return "", ""
	}
	var matched HandoffTaskRef
	seen := map[string]bool{}
	for _, ref := range allTasks {
		if ref.id == "" || !ref.open || !ref.eligible || seen[ref.id] {
			continue
		}
		if ref.origin != sid && ref.supervisor != sid {
			continue
		}
		seen[ref.id] = true
		if matched.id != "" {
			return "", ""
		}
		matched = ref
	}
	return matched.id, matched.title
}

// ResolveAndPersistHandoffTask resolves the single open eligible task for a handoff target and atomically
// writes a confirmed handoff task_links row (explicit authority, overriding prior tombstones).
func ResolveAndPersistHandoffTask(
	ctx context.Context,
	store platform.Store,
	logf func(string, ...any),
	itemID, hintedTodoID string,
	isAgent bool,
	sessionID string,
	isSharedSession bool,
	lookupTask func(id string) (HandoffTaskRef, bool),
	lookupAgentTask func() (HandoffTaskRef, bool),
	allTasks []HandoffTaskRef,
	checkLiveShared func() bool,
	source, title, rawURL string,
	provider wire.ExternalProvider,
	now time.Time,
) (todoID, taskTitle string) {
	todoID, taskTitle = ResolveHandoffTaskID(hintedTodoID, isAgent, sessionID, isSharedSession, lookupTask, lookupAgentTask, allTasks)
	if todoID == "" {
		return "", ""
	}
	if checkLiveShared != nil && checkLiveShared() {
		return "", ""
	}
	applied, _, _, err := PersistGovernedInboxLink(ctx, store, todoID, itemID, source, title, rawURL, provider,
		links.SourceKindHandoff(), links.AuthorityExplicit(), links.ConfidenceNone(), now)
	if err != nil {
		if logf != nil {
			logf("inbox: persist handoff task link %s -> %s: %v", itemID, todoID, err)
		}
		return "", ""
	}
	if !applied {
		return "", ""
	}
	return todoID, taskTitle
}

// CheckHandoffSessionReason validates a resolved session against handoff target eligibility rules,
// returning a user-facing rejection message (without the fallback suffix) or "" when valid.
func CheckHandoffSessionReason(machineID, sessionID, selfSid string, found, deleted, archived, eligible bool) string {
	switch {
	case !found:
		return fmt.Sprintf("conversation %s on %s was not found on this manager: choose an eligible conversation listed in the prompt", sessionID, machineID)
	case deleted:
		return fmt.Sprintf("conversation %s on %s is deleted: choose another eligible conversation", sessionID, machineID)
	case archived:
		return fmt.Sprintf("conversation %s on %s is archived: choose an active eligible conversation", sessionID, machineID)
	case selfSid != "" && sessionID == selfSid:
		return "cannot hand off an item to its own Inbox processing conversation: choose main, a leader, or the linked task's conversation,"
	case !eligible:
		return fmt.Sprintf("conversation %s on %s is not an eligible assistant conversation on this manager: choose main, a leader, or the linked task's conversation,", sessionID, machineID)
	default:
		return ""
	}
}

// SupervisionProgressKind classifies a task supervision state into a non-terminal progress signal kind.
// High-frequency states (pending_review, rework, empty) and terminal states return ok=false.
func SupervisionProgressKind(state string) (inboxfollow.TaskProgressKind, bool) {
	switch strings.TrimSpace(state) {
	case "parked", "timed_out", "timeout_closing":
		return inboxfollow.TaskProgressKindBlocked(), true
	case "needs_user", "user_check":
		return inboxfollow.TaskProgressKindNeedsOwner(), true
	default:
		var zero inboxfollow.TaskProgressKind
		return zero, false
	}
}

// SupervisionProgressSummary picks the cleanest single-line summary for a supervision progress state.
func SupervisionProgressSummary(state, parkedReason, reviewHeadline, reviewReason, reviewNote, reviewLink string) string {
	switch strings.TrimSpace(state) {
	case "parked":
		return textfmt.FirstNonEmpty(parkedReason, reviewReason, reviewNote)
	case "needs_user":
		return textfmt.FirstNonEmpty(reviewHeadline, reviewReason, reviewNote)
	case "user_check":
		return textfmt.FirstNonEmpty(reviewNote, reviewReason, reviewLink)
	default:
		return textfmt.FirstNonEmpty(reviewReason, reviewNote)
	}
}

func isTerminalSupervisionState(state string) bool {
	switch strings.TrimSpace(state) {
	case "accepted", "cancelled":
		return true
	default:
		return false
	}
}

func runtimeStateUnhealthy(hasBlock bool, waitOn wire.WaitKind, observed bool) bool {
	if waitOn == wire.WaitUser || waitOn == wire.WaitDependency {
		return true
	}
	if waitOn == wire.WaitExternal {
		return !observed
	}
	return hasBlock
}

// SupervisionProgressEvent constructs an edge-triggered non-terminal progress event when a task enters
// a blocked/parked/timed-out or needs_user/user_check supervision state from a different progress class,
// or a recovery event when it leaves such a state into a healthy non-terminal state.
func SupervisionProgressEvent(
	taskID, title, legacyInboxItem string,
	beforeState, afterState, summary string,
	updatedAt time.Time,
) TerminalEvent {
	at := updatedAt.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	afterKind, afterOK := SupervisionProgressKind(afterState)
	if !afterOK {
		if _, beforeOK := SupervisionProgressKind(beforeState); beforeOK && !isTerminalSupervisionState(afterState) {
			return NewRecoveryEvent(taskID, title, legacyInboxItem, at)
		}
		return TerminalEvent{}
	}
	beforeKind, beforeOK := SupervisionProgressKind(beforeState)
	if beforeOK && beforeKind == afterKind {
		return TerminalEvent{}
	}
	key := "sup:" + strings.TrimSpace(afterState) + ":" + strconv.FormatInt(at.UnixNano(), 10)
	return NewProgressEvent(taskID, title, summary, legacyInboxItem, key, at, afterKind)
}

// RuntimeProgressEvent constructs an edge-triggered non-terminal progress event from a task runtime transition:
//   - WaitUser edge -> needs_owner
//   - Unobserved BlockedReport first appearance or reason change -> blocked
//   - Unobserved WaitExternal / WaitDependency edge -> blocked
//   - Transition from any unhealthy runtime state to a healthy state -> recovery
//
// Observed PR CI / deployment waits and repeated identical reports emit nothing.
func RuntimeProgressEvent(
	taskID, title, legacyInboxItem string,
	beforeHasBlock bool, beforeBlockReason string, beforeWaitOn wire.WaitKind, beforeWaitReason string, beforeObserved bool,
	afterHasBlock bool, afterBlockReason string, afterBlockSince time.Time,
	afterWaitOn wire.WaitKind, afterWaitReason string, afterObserved bool,
	afterAt time.Time,
) TerminalEvent {
	at := afterAt.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if afterWaitOn == wire.WaitUser {
		if beforeWaitOn == wire.WaitUser {
			return TerminalEvent{}
		}
		summary := textfmt.FirstNonEmpty(strings.TrimSpace(afterWaitReason), strings.TrimSpace(afterBlockReason))
		key := "wait:user:" + runtimeStamp(at) + ":" + shortSummaryHash(summary)
		return NewProgressEvent(taskID, title, summary, legacyInboxItem, key, at, inboxfollow.TaskProgressKindNeedsOwner())
	}
	if afterHasBlock && !afterObserved {
		beforeSummary := textfmt.FirstNonEmpty(strings.TrimSpace(beforeBlockReason), strings.TrimSpace(beforeWaitReason))
		beforeNorm := textfmt.OneLine(beforeSummary)
		afterSummary := textfmt.FirstNonEmpty(strings.TrimSpace(afterBlockReason), strings.TrimSpace(afterWaitReason))
		afterNorm := textfmt.OneLine(afterSummary)
		if beforeHasBlock && !beforeObserved && beforeNorm == afterNorm {
			return TerminalEvent{}
		}
		stampAt := afterBlockSince.UTC()
		if stampAt.IsZero() {
			stampAt = at
		}
		key := "block:" + runtimeStamp(stampAt) + ":" + shortSummaryHash(afterNorm)
		return NewProgressEvent(taskID, title, afterSummary, legacyInboxItem, key, at, inboxfollow.TaskProgressKindBlocked())
	}
	if !afterObserved && (afterWaitOn == wire.WaitExternal || afterWaitOn == wire.WaitDependency) {
		beforeBlocked := !beforeObserved && (beforeHasBlock || beforeWaitOn == wire.WaitExternal || beforeWaitOn == wire.WaitDependency)
		if beforeBlocked {
			return TerminalEvent{}
		}
		summary := strings.TrimSpace(afterWaitReason)
		key := "wait:" + string(afterWaitOn) + ":" + runtimeStamp(at) + ":" + shortSummaryHash(summary)
		return NewProgressEvent(taskID, title, summary, legacyInboxItem, key, at, inboxfollow.TaskProgressKindBlocked())
	}
	if !runtimeStateUnhealthy(afterHasBlock, afterWaitOn, afterObserved) && runtimeStateUnhealthy(beforeHasBlock, beforeWaitOn, beforeObserved) {
		return NewRecoveryEvent(taskID, title, legacyInboxItem, at)
	}
	return TerminalEvent{}
}

// TaskIsHealthyForFollow reports whether an open eligible task is currently free of blockers and owner waits
// so an expired follow_up_ask Inbox card targeting it may safely resume waiting.
func TaskIsHealthyForFollow(
	open, eligible bool,
	startError string,
	supState string,
	hasOwnerWait bool,
	hasRuntimeBlock bool,
	waitingKind string,
	waitOn wire.WaitKind,
	observedWait bool,
) bool {
	if !open || !eligible || strings.TrimSpace(startError) != "" || hasOwnerWait {
		return false
	}
	if _, blockedOrNeedsOwner := SupervisionProgressKind(supState); blockedOrNeedsOwner {
		return false
	}
	switch strings.TrimSpace(waitingKind) {
	case db.WaitingKindOwnerDecision, db.WaitingKindOwnerAction:
		return false
	}
	if runtimeStateUnhealthy(hasRuntimeBlock, waitOn, observedWait) {
		return false
	}
	return waitOn == "" || waitOn == wire.WaitDate || (waitOn == wire.WaitExternal && observedWait)
}

// TaskRecoverySnapshot carries the read-only task and live-agent facts needed to evaluate
// periodic follow_up_ask catch-up recovery. Fields remain unexported so application packages
// do not declare exported data records.
type TaskRecoverySnapshot struct {
	open            bool
	eligible        bool
	startError      string
	supState        string
	hasOwnerWait    bool
	hasRuntimeBlock bool
	waitingKind     string
	phase           wire.TaskPhase
	waitOn          wire.WaitKind
	observedWait    bool
	runtimeAt       time.Time
	reopenedAt      *time.Time
	restoredAt      *time.Time
	deliveryAt      time.Time
	externalRunAt   time.Time
	supPendingSince *time.Time
	supFollowedUpAt *time.Time
	supProgressAt   time.Time
	reviewTimes     []time.Time
	agentLinkedAt   []time.Time
	agents          []proto.Session
	agentReadFailed bool
	stallLimit      time.Duration
}

// MaxTime returns the later of a and b (zero when both are zero).
func MaxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// AgentsHealthyForRecovery verifies live bound-agent sessions for real-time recovery events:
// any non-archived/non-deleted session in StateNeedsYou or with PendingInteractions > 0 fails closed,
// and an unreadable agent machine fails closed unless the task is in a verifiable healthy wait.
func AgentsHealthyForRecovery(agents []proto.Session, agentReadFailed bool, waitOn wire.WaitKind, observedWait bool) bool {
	for _, c := range agents {
		if c.Archived || c.IsDeleted() {
			continue
		}
		if c.State == proto.StateNeedsYou || c.PendingInteractions > 0 {
			return false
		}
	}
	healthyWait := waitOn == wire.WaitDate || (waitOn == wire.WaitExternal && observedWait)
	return !agentReadFailed || healthyWait
}

// NewTaskRecoverySnapshot builds the base task health snapshot for follow_up_ask recovery checks.
func NewTaskRecoverySnapshot(open, eligible bool, startError, waitingKind string) TaskRecoverySnapshot {
	return TaskRecoverySnapshot{
		open:        open,
		eligible:    eligible,
		startError:  startError,
		waitingKind: waitingKind,
	}
}

// WithRuntime attaches structured task runtime phase, wait state, block flag, and runtime timestamp.
func (s TaskRecoverySnapshot) WithRuntime(phase wire.TaskPhase, waitOn wire.WaitKind, observedWait, hasRuntimeBlock bool, runtimeAt time.Time) TaskRecoverySnapshot {
	s.phase = phase
	s.waitOn = waitOn
	s.observedWait = observedWait
	s.hasRuntimeBlock = hasRuntimeBlock
	s.runtimeAt = runtimeAt
	return s
}

// WithSupervision attaches supervision state, owner-wait presence, and durable supervision progress timestamps
// (excluding housekeeping Supervision.UpdatedAt such as CardlessToldAt).
func (s TaskRecoverySnapshot) WithSupervision(state string, hasOwnerWait bool, pendingSince, followedUpAt *time.Time, progressAt time.Time, reviewTimes []time.Time) TaskRecoverySnapshot {
	s.supState = state
	s.hasOwnerWait = hasOwnerWait
	s.supPendingSince = pendingSince
	s.supFollowedUpAt = followedUpAt
	s.supProgressAt = progressAt
	s.reviewTimes = reviewTimes
	return s
}

// WithDurableTimes attaches optional non-supervision durable lifecycle timestamps (excluding generic metadata UpdatedAt).
func (s TaskRecoverySnapshot) WithDurableTimes(reopenedAt, restoredAt *time.Time, deliveryAt, externalRunAt time.Time) TaskRecoverySnapshot {
	s.reopenedAt = reopenedAt
	s.restoredAt = restoredAt
	s.deliveryAt = deliveryAt
	s.externalRunAt = externalRunAt
	return s
}

// WithAgents attaches active linked-agent link times, live sessions, machine readability, and the stall threshold.
func (s TaskRecoverySnapshot) WithAgents(agentLinkedAt []time.Time, agents []proto.Session, agentReadFailed bool, stallLimit time.Duration) TaskRecoverySnapshot {
	s.agentLinkedAt = agentLinkedAt
	s.agents = agents
	s.agentReadFailed = agentReadFailed
	s.stallLimit = stallLimit
	return s
}

// EvaluateTaskFollowRecovery reports whether the task is currently healthy, whether it is actively advancing
// or in a healthy wait (strictly excluding idle/not_started/stopped/errored/stalled tasks), and its latest durable
// progress timestamp (excluding volatile StateSince, polling CheckedAt, housekeeping UpdatedAt, and non-advancing sessions).
func EvaluateTaskFollowRecovery(s TaskRecoverySnapshot, now time.Time) (healthy, activelyAdvancing bool, progressAt time.Time) {
	if !TaskIsHealthyForFollow(s.open, s.eligible, s.startError, s.supState, s.hasOwnerWait, s.hasRuntimeBlock, s.waitingKind, s.waitOn, s.observedWait) {
		return false, false, time.Time{}
	}
	var best time.Time
	advance := func(at time.Time) {
		if !at.IsZero() && at.After(best) {
			best = at
		}
	}
	advancePtr := func(at *time.Time) {
		if at != nil {
			advance(*at)
		}
	}

	healthyWait := s.waitOn == wire.WaitDate || (s.waitOn == wire.WaitExternal && s.observedWait)
	hasActiveAgent := false
	hasErroredAgent := false
	liveAgents := 0
	for _, c := range s.agents {
		if c.Archived || c.IsDeleted() {
			continue
		}
		liveAgents++
		if c.State == proto.StateNeedsYou || c.PendingInteractions > 0 {
			return false, false, time.Time{}
		}
		if c.TurnError != "" {
			hasErroredAgent = true
			continue
		}
		working := c.State == proto.StateWorking || c.Status == proto.StatusWorking
		if !working || !taskprojection.ForegroundStallSince(&c, now).IsZero() {
			continue
		}
		alive := taskprojection.AliveBackgroundWork(c, now)
		moved := taskprojection.LastSessionProgress(c)
		if !alive && (moved.IsZero() || (s.stallLimit > 0 && now.Sub(moved) >= s.stallLimit)) {
			continue
		}
		hasActiveAgent = true
		advance(c.UpdatedAt)
		if c.ActivityAt != nil {
			advance(*c.ActivityAt)
		}
		if c.Work != nil {
			advance(c.Work.TurnAt)
		}
	}
	if s.agentReadFailed && !healthyWait {
		return false, false, time.Time{}
	}
	if hasErroredAgent && !hasActiveAgent {
		return false, false, time.Time{}
	}

	advance(s.runtimeAt)
	advancePtr(s.reopenedAt)
	advancePtr(s.restoredAt)
	advance(s.deliveryAt)
	advance(s.externalRunAt)
	advancePtr(s.supPendingSince)
	advancePtr(s.supFollowedUpAt)
	advance(s.supProgressAt)
	for _, at := range s.reviewTimes {
		advance(at)
	}
	for _, at := range s.agentLinkedAt {
		advance(at)
	}

	activePhase := s.phase == wire.TaskPhaseWorking || s.phase == wire.TaskPhasePreparing || s.phase == wire.TaskPhaseReviewing
	sup := strings.TrimSpace(s.supState)
	if liveAgents > 0 && !hasActiveAgent {
		// When bound live agents are present but none are actively advancing (e.g. stopped or stalled),
		// do not let stale TaskPhaseWorking/Reviewing or Supervision "rework" fake active progress.
		activelyAdvancing = healthyWait || sup == "pending_review"
	} else {
		activelyAdvancing = hasActiveAgent || activePhase || sup == "rework" || sup == "pending_review" || healthyWait
	}
	if !best.IsZero() {
		best = best.UTC()
	}
	return true, activelyAdvancing, best
}

// TaskStillMatchesProgress verifies before asynchronous progress reconciliation that the live task is still
// open, eligible, and in a state matching kind (preventing stale wakes after quick recovery or closure).
func TaskStillMatchesProgress(
	kind inboxfollow.TaskProgressKind,
	open, eligible bool,
	supState string,
	hasBlock bool,
	waitOn wire.WaitKind,
	observed bool,
) bool {
	var zero inboxfollow.TaskProgressKind
	if !open || !eligible || kind == zero {
		return false
	}
	if supKind, ok := SupervisionProgressKind(supState); ok && supKind == kind {
		return true
	}
	if kind.IsNeedsOwner() {
		return waitOn == wire.WaitUser
	}
	if !observed && hasBlock && waitOn != wire.WaitUser {
		return true
	}
	return !observed && (waitOn == wire.WaitExternal || waitOn == wire.WaitDependency)
}

// KeepUndeliveredNotes removes delivered non-deferred notes in order from pending while preserving all
// deferred notes, concurrent duplicate arrivals, and queues head-trimmed under capacity.
func KeepUndeliveredNotes[T comparable](pending, delivered []T, isDeferred func(T) bool) []T {
	kept := pending[:0]
	next := 0
	for _, n := range pending {
		if isDeferred(n) {
			kept = append(kept, n)
			continue
		}
		if idx := slices.Index(delivered[next:], n); idx >= 0 {
			next += idx + 1
			continue
		}
		kept = append(kept, n)
	}
	return kept
}

func runtimeStamp(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.UTC().UnixNano(), 10)
}

func shortSummaryHash(s string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(textfmt.OneLine(s))))
	return hex.EncodeToString(sum[:4])
}

// ValidateHandoffRouteInput checks the HTTP body invariants for POST /api/v1/inbox/{id}/handoff.
func ValidateHandoffRouteInput(hasSession bool, machineID, sessionID, kind, text string, hasImages bool) error {
	if hasSession {
		switch {
		case strings.TrimSpace(machineID) == "" || strings.TrimSpace(sessionID) == "":
			return i18n.ErrEnglish("inbox-errors.session_ref_required")
		case kind != "agent" && kind != "conversation":
			return i18n.ErrEnglish("inbox-errors.handoff_kind")
		case strings.TrimSpace(text) != "":
			return i18n.ErrEnglish("inbox-errors.handoff_record_text")
		case hasImages:
			return i18n.ErrEnglish("inbox-errors.handoff_record_images")
		}
		return nil
	}
	if strings.TrimSpace(text) == "" && !hasImages {
		return i18n.ErrEnglish("inbox-errors.text_required")
	}
	return nil
}

// HandoffRecordChainCopy formats the chain copy for recordHandoff and reports whether kind is an Agent target.
func HandoffRecordChainCopy(lang i18n.Lang, kind, rawTitle string) (isAgent bool, text string) {
	namedKey, genericKey := "assistant-inbox_chain.handed_conversation", "assistant-inbox_chain.handed_conversation_generic"
	if kind == "agent" {
		isAgent = true
		namedKey, genericKey = "assistant-inbox_chain.handed_agent", "assistant-inbox_chain.handed_agent_generic"
	}
	if title := textfmt.Clip(textfmt.OneLine(rawTitle), 40); title != "" {
		return isAgent, i18n.T(lang, namedKey, i18n.Args{"title": title})
	}
	return isAgent, i18n.T(lang, genericKey)
}

// HandoffTargetChainText formats the chain copy for noteHandoffTarget.
func HandoffTargetChainText(lang i18n.Lang, isMain bool, rawTitle string) string {
	if isMain {
		return i18n.T(lang, "assistant-inbox_chain.handed_main")
	}
	if title := textfmt.Clip(textfmt.OneLine(rawTitle), 40); title != "" {
		return i18n.T(lang, "assistant-inbox_chain.handed_conversation", i18n.Args{"title": title})
	}
	return i18n.T(lang, "assistant-inbox_chain.handed_conversation_generic")
}

// HandoffTargetTitle selects and clips the display title for a handoff candidate conversation.
func HandoffTargetTitle(isTask bool, candTitle, sessionTitle, shownTitle string) string {
	title := strings.TrimSpace(candTitle)
	if isTask {
		title = cmp.Or(sessionTitle, shownTitle, title)
	} else {
		title = cmp.Or(title, sessionTitle, shownTitle)
	}
	return textfmt.Clip(textfmt.OneLine(title), 80)
}

// HandoffTaskSessions extracts deduplicated eligible task conversation IDs (non-agent-leader supervisor, then origin).
func HandoffTaskSessions(supervisor string, isAgentLeader bool, origin string) []string {
	var out []string
	if supervisor != "" && !isAgentLeader {
		out = append(out, supervisor)
	}
	if origin != "" && !slices.Contains(out, origin) {
		out = append(out, origin)
	}
	return out
}

// HandoffTargetGone reports whether err proves the handoff destination conversation no longer exists.
func HandoffTargetGone(err error, code string, coded bool) bool {
	if errors.Is(err, db.ErrConversationDeleted) {
		return true
	}
	return coded && (code == proto.CodeNotFound || code == "conversation_deleted")
}

// SelectPrimaryActiveAgent picks the preferred active task agent (leader first, then newest LinkedAt, then SessionID).
func SelectPrimaryActiveAgent[T any](
	agents []T,
	inspect func(T) (ok, isLeader bool, linkedAt time.Time, machineID, sessionID string),
) (wireids.MachineID, wireids.SessionID) {
	var bestMachine, bestSession string
	var bestLeader bool
	var bestAt time.Time
	has := false
	for _, a := range agents {
		ok, leader, at, mid, sid := inspect(a)
		if !ok || mid == "" || sid == "" {
			continue
		}
		if !has || leader && !bestLeader || leader == bestLeader && (at.After(bestAt) || at.Equal(bestAt) && sid > bestSession) {
			bestMachine, bestSession, bestLeader, bestAt, has = mid, sid, leader, at, true
		}
	}
	return wireids.MachineID(bestMachine), wireids.SessionID(bestSession)
}

// BuildInboxBacklinks converts matching legacy todos.inbox_item pointers into confirmed InboxTodoLink rows.
func BuildInboxBacklinks[T any](ids []string, todos []T, fields func(T) (todoID, inboxItem string)) []db.InboxTodoLink {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var out []db.InboxTodoLink
	for _, t := range todos {
		todoID, itemID := fields(t)
		if wanted[itemID] {
			out = append(out, db.InboxTodoLink{
				InboxItem: itemID, Todo: todoID, Backlink: true,
				State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourcePlan,
			})
		}
	}
	return out
}

// HandoffTaskFollowPlan resolves the display labels and 72h follow plan for a confirmed task handoff,
// preserving existing who/next when the item already follows todoID.
func HandoffTaskFollowPlan(
	todoID, taskTitle string,
	sameExisting bool,
	existingWho, existingNext string,
	now time.Time,
) (inboxfollowadapt.Record, error) {
	who, next := taskTitle, ""
	if sameExisting {
		if who == "" {
			who = existingWho
		}
		next = existingNext
	}
	return inboxfollowadapt.TaskFollowPlan(wire.TaskID(todoID), who, next, instant.At(now))
}

// HandoffRecoverableNotTaken reports whether a failed handoff send definitely did not deliver and can safely retry.
func HandoffRecoverableNotTaken(err error, logicalNotTaken, isNoDevice, gone bool, code string, coded bool, delivered string) bool {
	if err == nil || gone {
		return false
	}
	if logicalNotTaken || errors.Is(err, rpc.ErrSuspended) || isNoDevice {
		return true
	}
	return coded && apierr.IsNodeBusyRefusal(code) && delivered != "unknown" && delivered != "yes"
}
