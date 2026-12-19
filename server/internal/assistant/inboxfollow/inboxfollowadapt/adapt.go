package inboxfollowadapt

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/inboxfollow"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const (
	followMaxDuration           = 14 * 24 * time.Hour
	progressWakeCooldownMinutes = 30
	doneTitleMaxRunes           = 60
	chainDetailMax              = 160
)

// Record is the storage and projection shape owned by this adapter for InboxFollow persistence
// and sanitized task-terminal event metadata.
type Record struct {
	Who         string
	Next        string
	CheckAt     time.Time
	TargetKind  assistantwire.InboxFollowTargetKind
	TaskID      assistantwire.TaskID
	ExternalRef assistantwire.InboxFollowExternalRef
	EventKind   string
	DedupKey    string
	Title       string
	Summary     string
	ChainDetail string
	ChainKey    string
	NowKey      string
}

// ParseFollowInput validates and normalizes an inbox_suggest follow payload against now.
// Legacy inputs omitting target_kind, task_id, and external_ref keep TargetKind empty so N-1 wire
// payloads stay byte-identical while normalizing to counterparty semantics.
func ParseFollowInput(in assistantwire.TwinFollowInput, now instant.Instant) (Record, error) {
	nowUTC := time.Unix(0, now.Wire()).UTC()
	rawKind := strings.TrimSpace(string(in.TargetKind))
	rawTask := strings.TrimSpace(string(in.TaskID))
	rawRef := strings.TrimSpace(string(in.ExternalRef))

	var kindOpt opt.Option[inboxfollow.TargetKind]
	if rawKind != "" {
		k, fail := outcome.Unpack(inboxfollow.ParseTargetKind(rawKind))
		if fail != nil {
			return Record{}, fmt.Errorf("follow.target_kind %q: one of counterparty, task, external_entity", rawKind)
		}
		kindOpt = opt.Some(k)
	}
	var taskOpt opt.Option[inboxfollow.FollowTaskID]
	if rawTask != "" {
		id, fail := outcome.Unpack(inboxfollow.ParseFollowTaskID(rawTask))
		if fail != nil {
			return Record{}, fmt.Errorf("follow.task_id %q: must be a valid task id without whitespace or control characters", rawTask)
		}
		taskOpt = opt.Some(id)
	}
	var refOpt opt.Option[inboxfollow.ExternalRef]
	if rawRef != "" {
		ref, fail := outcome.Unpack(inboxfollow.ParseExternalRef(rawRef))
		if fail != nil {
			return Record{}, fmt.Errorf("follow.external_ref %q: must be a valid single-line reference without control characters", rawRef)
		}
		refOpt = opt.Some(ref)
	}
	target, targetFail := outcome.Unpack(inboxfollow.NewTarget(kindOpt, taskOpt, refOpt))
	if targetFail != nil {
		return Record{}, describeTargetError(rawKind, rawTask, rawRef)
	}

	var candidate opt.Option[instant.Instant]
	if raw := strings.TrimSpace(in.CheckAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return Record{}, fmt.Errorf("follow.check_at %q: use an RFC 3339 time with a time zone", raw)
		}
		candidate = opt.Some(safeInstant(parsed.UTC(), nowUTC))
	} else if raw := strings.TrimSpace(in.CheckIn); raw != "" {
		delay, ok := parseFollowDelay(raw)
		if !ok {
			return Record{}, fmt.Errorf("follow.check_in %q: use a duration such as 30m, 4h or 2d", raw)
		}
		candidate = opt.Some(safeInstant(nowUTC.Add(delay), nowUTC))
	}

	clamped := inboxfollow.ClampCheckAt(instant.At(nowUTC), candidate, target)
	plan := inboxfollow.NewFollowPlan(
		inboxfollow.ParseLabelText(in.Who),
		inboxfollow.ParseLabelText(in.Next),
		target,
		clamped,
	)
	var out recordWriter
	plan.Accept(&out)
	// Preserve omitted TargetKind on wire when the caller did not specify a target kind or entity/task reference.
	if rawKind == "" && out.record.TargetKind == assistantwire.FollowTargetCounterparty {
		out.record.TargetKind = ""
	}
	return out.record, nil
}

// DefaultFollow returns the default CheckAt Record for kind from now (72h for task, 24h otherwise).
func DefaultFollow(kind assistantwire.InboxFollowTargetKind, now instant.Instant) Record {
	k, fail := outcome.Unpack(inboxfollow.ParseTargetKind(string(kind)))
	if fail != nil {
		k = inboxfollow.TargetKindCounterparty()
	}
	at := now.After(inboxfollow.DefaultSafetyWindow(k))
	return Record{CheckAt: time.Unix(0, at.Wire()).UTC()}
}

// TaskFollowPlan builds a normalized follow(target_kind="task") Record with the 72h default safety window.
func TaskFollowPlan(taskID assistantwire.TaskID, who, next string, now instant.Instant) (Record, error) {
	id, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(string(taskID)))
	if idFail != nil {
		return Record{}, fmt.Errorf("follow.task_id %q: must be a valid task id", taskID)
	}
	target, targetFail := outcome.Unpack(inboxfollow.NewTarget(
		opt.Some(inboxfollow.TargetKindTask()),
		opt.Some(id),
		opt.None[inboxfollow.ExternalRef](),
	))
	if targetFail != nil {
		return Record{}, fmt.Errorf("invalid task follow target %q", taskID)
	}
	clamped := inboxfollow.ClampCheckAt(now, opt.None[instant.Instant](), target)
	plan := inboxfollow.NewFollowPlan(
		inboxfollow.ParseLabelText(who),
		inboxfollow.ParseLabelText(next),
		target,
		clamped,
	)
	var out recordWriter
	plan.Accept(&out)
	return out.record, nil
}

// SanitizeTaskProgress prepares the idempotency dedup key, prompt-safe title/summary, and chain text
// metadata for a non-terminal task progress event.
func SanitizeTaskProgress(taskID assistantwire.TaskID, kind inboxfollow.TaskProgressKind, transitionKey, title, summary string) Record {
	id, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(string(taskID)))
	if idFail != nil {
		return Record{}
	}
	var kw progressKindWriter
	kind.Accept(&kw)
	dedup := inboxfollow.NewTaskProgressDedupKey(id, kind, inboxfollow.ParseEventStamp(transitionKey))
	cleanTitle := inboxfollow.ParseSanitizedTitle(title).Wire()
	cleanSummary := inboxfollow.ParseSanitizedSummary(summary).Wire()
	detail := clipRunes(cleanTitle, doneTitleMaxRunes)
	if cleanSummary != "" {
		if cleanTitle != "" {
			detail = clipRunes(cleanTitle+" · "+cleanSummary, chainDetailMax)
		} else {
			detail = clipRunes(cleanSummary, chainDetailMax)
		}
	}
	return Record{
		Who:         inboxfollow.ParseLabelText(cleanTitle).Wire(),
		TaskID:      assistantwire.TaskID(id.Wire()),
		EventKind:   kw.token,
		DedupKey:    dedup.Wire(),
		Title:       cleanTitle,
		Summary:     cleanSummary,
		ChainDetail: detail,
		ChainKey:    kw.chainKey,
	}
}

// TaskProgressCheck collects item and task progress facts from the application layer and delegates
// re-evaluation to inboxfollow.DecideTaskProgressSignal.
type TaskProgressCheck struct {
	kind               inboxfollow.TaskProgressKind
	taskID             string
	transitionKey      string
	open               bool
	visibilityExcluded bool
	externallyRouted   bool
	waiting            bool
	hasSuggestion      bool
	inFlight           bool
	canReply           bool
	followTargetKind   assistantwire.InboxFollowTargetKind
	followTaskID       assistantwire.TaskID
	followNext         string
	followChecks       int
	hasTwinSession     bool
	twinReady          bool
	twinPending        bool
	lastTaskEventKey   string
	lastWakeAt         instant.Instant
	now                instant.Instant
	hasDeferred        bool
}

// Event records the non-terminal task progress signal being evaluated.
func (c *TaskProgressCheck) Event(kind inboxfollow.TaskProgressKind, taskID assistantwire.TaskID, transitionKey string) {
	c.kind = kind
	c.taskID = strings.TrimSpace(string(taskID))
	c.transitionKey = strings.TrimSpace(transitionKey)
}

// Item records the strict subscription guards for the Inbox item.
func (c *TaskProgressCheck) Item(open, visibilityExcluded, externallyRouted, waiting, hasSuggestion, inFlight, canReply bool) {
	c.open = open
	c.visibilityExcluded = visibilityExcluded
	c.externallyRouted = externallyRouted
	c.waiting = waiting
	c.hasSuggestion = hasSuggestion
	c.inFlight = inFlight
	c.canReply = canReply
}

// Follow records the item's current InboxFollow subscription and check counter.
func (c *TaskProgressCheck) Follow(targetKind assistantwire.InboxFollowTargetKind, taskID assistantwire.TaskID, next string, checks int) {
	c.followTargetKind = targetKind
	c.followTaskID = taskID
	c.followNext = strings.TrimSpace(next)
	c.followChecks = checks
}

// Twin records whether a processing conversation exists, whether waking it is currently allowed,
// and whether a transient/pending authorization check should defer.
func (c *TaskProgressCheck) Twin(hasSession, ready, pending bool) {
	c.hasTwinSession = hasSession
	c.twinReady = ready
	c.twinPending = pending
}

// Dedup records the item's persisted per-task event mark for taskID.
func (c *TaskProgressCheck) Dedup(lastTaskEventKey string) {
	c.lastTaskEventKey = strings.TrimSpace(lastTaskEventKey)
}

// Cooldown records the last admitted progress wake timestamp for taskID, the current clock, and
// whether a deferred task event is already queued to coalesce (bypassing cooldown so coalescing stays live).
func (c *TaskProgressCheck) Cooldown(lastWakeAt, now instant.Instant, hasDeferred bool) {
	c.lastWakeAt = lastWakeAt
	c.now = now
	c.hasDeferred = hasDeferred
}

// Decide evaluates the collected facts via inboxfollow.DecideTaskProgressSignal.
func (c *TaskProgressCheck) Decide() inboxfollow.ProgressDecision {
	var zeroKind inboxfollow.TaskProgressKind
	taskID, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(c.taskID))
	if idFail != nil || c.kind == zeroKind {
		return inboxfollow.ProgressDecisionNoop()
	}

	eligibility := inboxfollow.ItemEligibilityEligible()
	switch {
	case !c.open || c.visibilityExcluded || c.externallyRouted || !c.waiting || c.hasSuggestion:
		eligibility = inboxfollow.ItemEligibilityBlocked()
	case c.inFlight:
		eligibility = inboxfollow.ItemEligibilityInFlight()
	}

	explicitTaskWait := c.followTargetKind == assistantwire.FollowTargetTask && strings.TrimSpace(string(c.followTaskID)) == taskID.Wire()
	waitLink := inboxfollow.TaskWaitLinkImplicit()
	if explicitTaskWait {
		waitLink = inboxfollow.TaskWaitLinkExplicit()
	}

	budget := inboxfollow.FollowBudgetAvailable()
	if c.followChecks >= 3 {
		budget = inboxfollow.FollowBudgetExhausted()
	}

	syncNeed := inboxfollow.ExternalSyncNeedNone()
	if explicitTaskWait && c.followNext != "" && c.canReply {
		syncNeed = inboxfollow.ExternalSyncNeedWanted()
	}

	twinState := inboxfollow.TwinStateAbsent()
	if c.hasTwinSession {
		switch {
		case c.twinPending:
			twinState = inboxfollow.TwinStatePending()
		case c.twinReady:
			twinState = inboxfollow.TwinStateReady()
		default:
			twinState = inboxfollow.TwinStateSessionUnavailable()
		}
	}

	dedup := inboxfollow.NewTaskProgressDedupKey(taskID, c.kind, inboxfollow.ParseEventStamp(c.transitionKey))
	settlement := inboxfollow.SettlementStateFresh()
	if inboxfollow.ParseDedupKey(c.lastTaskEventKey).Equal(dedup) {
		settlement = inboxfollow.SettlementStateDuplicateEvent()
	}

	cooldown := inboxfollow.ProgressWakeCooldownReady()
	if !c.hasDeferred && c.lastWakeAt.Known() && c.now.Known() &&
		!c.now.Before(c.lastWakeAt) && c.now.Before(c.lastWakeAt.After(instant.ParseMinutes(progressWakeCooldownMinutes))) {
		cooldown = inboxfollow.ProgressWakeCooldownCoolingDown()
	}

	ctxVal, ctxFail := outcome.Unpack(
		inboxfollow.NewProgressContextBuilder(c.kind, eligibility, settlement).
			Follow(waitLink, budget, syncNeed).
			Twin(twinState, cooldown).
			Build(),
	)
	if ctxFail != nil {
		return inboxfollow.ProgressDecisionNoop()
	}
	return inboxfollow.DecideTaskProgressSignal(ctxVal)
}

// SanitizeTaskRecovery prepares prompt-safe title and chain copy metadata for a follow_up_ask self-heal entry.
func SanitizeTaskRecovery(taskID assistantwire.TaskID, title string) Record {
	id, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(string(taskID)))
	if idFail != nil {
		return Record{}
	}
	cleanTitle := inboxfollow.ParseSanitizedTitle(title).Wire()
	return Record{
		Who:         inboxfollow.ParseLabelText(cleanTitle).Wire(),
		TaskID:      assistantwire.TaskID(id.Wire()),
		Title:       cleanTitle,
		ChainDetail: clipRunes(cleanTitle, doneTitleMaxRunes),
		ChainKey:    "assistant-inbox_chain.task_event_resumed",
	}
}

// TaskRecoveryCheck collects item, follow, link, and task recovery facts from the application layer and
// delegates self-heal eligibility to inboxfollow.DecideTaskRecovery.
type TaskRecoveryCheck struct {
	taskID             string
	open               bool
	visibilityExcluded bool
	externallyRouted   bool
	tier               string
	hasSuggestion      bool
	handlingDone       bool
	handlingSince      instant.Instant
	inFlight           bool
	hasUnreadExternal  bool
	followTargetKind   assistantwire.InboxFollowTargetKind
	followTaskID       assistantwire.TaskID
	followChecks       int
	followHasCheckAt   bool
	linkConfirmed      bool
	taskHealthy        bool
	realtimeEdge       bool
	activelyAdvancing  bool
	progressAt         instant.Instant
}

// Task records the recovered task identifier, link confirmation state, and current task health.
func (c *TaskRecoveryCheck) Task(taskID assistantwire.TaskID, linkConfirmed, taskHealthy bool) {
	c.taskID = strings.TrimSpace(string(taskID))
	c.linkConfirmed = linkConfirmed
	c.taskHealthy = taskHealthy
}

// Item records the safety guards for the Inbox item in follow_up_ask.
func (c *TaskRecoveryCheck) Item(
	open, visibilityExcluded, externallyRouted bool,
	tier string,
	hasSuggestion, handlingDone, inFlight, hasUnreadExternal bool,
	handlingSince instant.Instant,
) {
	c.open = open
	c.visibilityExcluded = visibilityExcluded
	c.externallyRouted = externallyRouted
	c.tier = strings.TrimSpace(tier)
	c.hasSuggestion = hasSuggestion
	c.handlingDone = handlingDone
	c.inFlight = inFlight
	c.hasUnreadExternal = hasUnreadExternal
	c.handlingSince = handlingSince
}

// Follow records the item's current InboxFollow subscription state.
func (c *TaskRecoveryCheck) Follow(targetKind assistantwire.InboxFollowTargetKind, taskID assistantwire.TaskID, checks int, hasCheckAt bool) {
	c.followTargetKind = targetKind
	c.followTaskID = taskID
	c.followChecks = checks
	c.followHasCheckAt = hasCheckAt
}

// RealtimeRecovery records a real-time task recovery transition edge at recoveredAt.
func (c *TaskRecoveryCheck) RealtimeRecovery(recoveredAt instant.Instant) {
	c.realtimeEdge = true
	c.activelyAdvancing = false
	c.progressAt = recoveredAt
}

// PeriodicProgress records a periodic reconciliation pass's active-progress flag and durable progress timestamp.
func (c *TaskRecoveryCheck) PeriodicProgress(activelyAdvancing bool, progressAt instant.Instant) {
	c.realtimeEdge = false
	c.activelyAdvancing = activelyAdvancing
	c.progressAt = progressAt
}

// Decide evaluates the collected facts via inboxfollow.DecideTaskRecovery.
func (c *TaskRecoveryCheck) Decide() inboxfollow.RecoveryDecision {
	taskID, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(c.taskID))
	if idFail != nil {
		return inboxfollow.RecoveryDecisionNoop()
	}

	eligibility := inboxfollow.ItemEligibilityEligible()
	switch {
	case !c.open || c.visibilityExcluded || c.externallyRouted || c.tier == "noise" ||
		c.hasSuggestion || !c.handlingDone || c.hasUnreadExternal:
		eligibility = inboxfollow.ItemEligibilityBlocked()
	case c.inFlight:
		eligibility = inboxfollow.ItemEligibilityInFlight()
	}

	waitLink := inboxfollow.TaskWaitLinkImplicit()
	if c.followTargetKind == assistantwire.FollowTargetTask &&
		strings.TrimSpace(string(c.followTaskID)) == taskID.Wire() &&
		!c.followHasCheckAt {
		waitLink = inboxfollow.TaskWaitLinkExplicit()
	}

	budget := inboxfollow.FollowBudgetAvailable()
	if c.followChecks >= 3 {
		budget = inboxfollow.FollowBudgetExhausted()
	}

	linkState := inboxfollow.RecoveryLinkStateUnconfirmed()
	if c.linkConfirmed {
		linkState = inboxfollow.RecoveryLinkStateConfirmed()
	}

	taskHealth := inboxfollow.RecoveryTaskHealthUnhealthy()
	if c.taskHealthy {
		taskHealth = inboxfollow.RecoveryTaskHealthHealthy()
	}

	progressProof := inboxfollow.RecoveryProgressProofUnproven()
	if c.realtimeEdge {
		if c.progressAt.Known() && (!c.handlingSince.Known() || !c.progressAt.Before(c.handlingSince)) {
			progressProof = inboxfollow.RecoveryProgressProofProven()
		}
	} else if c.activelyAdvancing && c.progressAt.Known() && c.handlingSince.Known() && c.handlingSince.Before(c.progressAt) {
		progressProof = inboxfollow.RecoveryProgressProofProven()
	}

	ctxVal, ctxFail := outcome.Unpack(
		inboxfollow.NewRecoveryContextBuilder(eligibility, waitLink, budget).
			Recovery(linkState, taskHealth, progressProof).
			Build(),
	)
	if ctxFail != nil {
		return inboxfollow.RecoveryDecisionNoop()
	}
	return inboxfollow.DecideTaskRecovery(ctxVal)
}

// SanitizeTaskTerminal prepares the idempotency dedup key, prompt-safe title/summary, and chain text
// metadata for a task terminal event.
func SanitizeTaskTerminal(taskID assistantwire.TaskID, kind inboxfollow.TaskEventKind, eventAt instant.Instant, title, summary string) Record {
	id, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(string(taskID)))
	if idFail != nil {
		return Record{}
	}
	var kw eventKindWriter
	kind.Accept(&kw)
	dedup := inboxfollow.NewTaskEventDedupKey(id, kind, inboxfollow.ParseEventStamp(strconv.FormatInt(eventAt.Wire(), 10)))
	cleanTitle := inboxfollow.ParseSanitizedTitle(title).Wire()
	cleanSummary := inboxfollow.ParseSanitizedSummary(summary).Wire()
	detail := clipRunes(cleanTitle, doneTitleMaxRunes)
	if cleanSummary != "" {
		if cleanTitle != "" {
			detail = clipRunes(cleanTitle+" · "+cleanSummary, chainDetailMax)
		} else {
			detail = clipRunes(cleanSummary, chainDetailMax)
		}
	}
	return Record{
		Who:         inboxfollow.ParseLabelText(cleanTitle).Wire(),
		TaskID:      assistantwire.TaskID(id.Wire()),
		EventKind:   kw.token,
		DedupKey:    dedup.Wire(),
		Title:       cleanTitle,
		Summary:     cleanSummary,
		ChainDetail: detail,
		ChainKey:    kw.chainKey,
	}
}

// TaskEventKindOf converts task completion flags into the closed core TaskEventKind.
func TaskEventKindOf(cancelled bool, startError string) inboxfollow.TaskEventKind {
	if cancelled {
		return inboxfollow.TaskEventKindCancelled()
	}
	if strings.TrimSpace(startError) != "" {
		return inboxfollow.TaskEventKindFailedStart()
	}
	return inboxfollow.TaskEventKindDone()
}

// TaskTerminalCheck collects item and task facts from the application layer and delegates
// re-evaluation to inboxfollow.DecideTaskTerminalOutcome.
type TaskTerminalCheck struct {
	eventKind          inboxfollow.TaskEventKind
	taskID             string
	eventAt            instant.Instant
	open               bool
	visibilityExcluded bool
	externallyRouted   bool
	hasSuggestion      bool
	hasOtherOpenTask   bool
	acceptedPRFeedback bool
	inFlight           bool
	canReply           bool
	itemKind           string
	itemSource         string
	tier               string
	atMe               bool
	alreadyReplied     bool
	followTargetKind   assistantwire.InboxFollowTargetKind
	followTaskID       assistantwire.TaskID
	followNext         string
	hasTwinSession     bool
	twinReady          bool
	twinPending        bool
	settledOf          string
	lastTaskEventKey   string
	personalTask       bool
	itemUpdatedAt      instant.Instant
}

// Event records the terminal task transition being evaluated.
func (c *TaskTerminalCheck) Event(kind inboxfollow.TaskEventKind, taskID assistantwire.TaskID, eventAt instant.Instant) {
	c.eventKind = kind
	c.taskID = strings.TrimSpace(string(taskID))
	c.eventAt = eventAt
}

// Item records the base eligibility guards for the Inbox item.
func (c *TaskTerminalCheck) Item(open, visibilityExcluded, externallyRouted, hasSuggestion, hasOtherOpenTask, acceptedPRFeedback, inFlight bool) {
	c.open = open
	c.visibilityExcluded = visibilityExcluded
	c.externallyRouted = externallyRouted
	c.hasSuggestion = hasSuggestion
	c.hasOtherOpenTask = hasOtherOpenTask
	c.acceptedPRFeedback = acceptedPRFeedback
	c.inFlight = inFlight
}

// Reply records whether the item can receive a reply, its kind/source/tier, and whether the owner already replied.
func (c *TaskTerminalCheck) Reply(canReply bool, itemKind, itemSource, tier string, atMe, alreadyReplied bool) {
	c.canReply = canReply
	c.itemKind = itemKind
	c.itemSource = itemSource
	c.tier = tier
	c.atMe = atMe
	c.alreadyReplied = alreadyReplied
}

// Follow records the item's current InboxFollow subscription (empty values when Follow is nil).
func (c *TaskTerminalCheck) Follow(targetKind assistantwire.InboxFollowTargetKind, taskID assistantwire.TaskID, next string) {
	c.followTargetKind = targetKind
	c.followTaskID = taskID
	c.followNext = strings.TrimSpace(next)
}

// Twin records whether a processing conversation exists, whether waking it is currently allowed,
// and whether a transient/pending authorization check (such as reply-policy classification) should defer.
func (c *TaskTerminalCheck) Twin(hasSession, ready, pending bool) {
	c.hasTwinSession = hasSession
	c.twinReady = ready
	c.twinPending = pending
}

// Settlement records the item's persisted SettledOf and LastTaskEventKey stamps.
func (c *TaskTerminalCheck) Settlement(settledOf, lastTaskEventKey string) {
	c.settledOf = strings.TrimSpace(settledOf)
	c.lastTaskEventKey = strings.TrimSpace(lastTaskEventKey)
}

// PersonalTask records whether the terminal task is an explicitly bound ItemTypePersonal todo and
// the Inbox item's latest activity timestamp so post-completion follow-ups are never archived.
func (c *TaskTerminalCheck) PersonalTask(personal bool, itemUpdatedAt instant.Instant) {
	c.personalTask = personal
	c.itemUpdatedAt = itemUpdatedAt
}

// Decide evaluates the collected facts via inboxfollow.DecideTaskTerminalOutcome.
func (c *TaskTerminalCheck) Decide() inboxfollow.TerminalDecision {
	var zeroKind inboxfollow.TaskEventKind
	taskID, idFail := outcome.Unpack(inboxfollow.ParseFollowTaskID(c.taskID))
	if idFail != nil || c.eventKind == zeroKind {
		return inboxfollow.TerminalDecisionNoop()
	}
	if c.personalTask {
		if !c.eventKind.IsDone() {
			return inboxfollow.TerminalDecisionNoop()
		}
		if c.itemUpdatedAt.Known() && c.eventAt.Before(c.itemUpdatedAt) {
			return inboxfollow.TerminalDecisionNoop()
		}
	}

	eligibility := inboxfollow.ItemEligibilityEligible()
	switch {
	case !c.open || c.visibilityExcluded || c.externallyRouted || c.hasSuggestion || c.acceptedPRFeedback:
		eligibility = inboxfollow.ItemEligibilityBlocked()
	case c.inFlight:
		eligibility = inboxfollow.ItemEligibilityInFlight()
	case c.hasOtherOpenTask:
		eligibility = inboxfollow.ItemEligibilityOtherOpenTask()
	}

	explicitTaskWait := c.followTargetKind == assistantwire.FollowTargetTask && strings.TrimSpace(string(c.followTaskID)) == taskID.Wire()
	waitLink := inboxfollow.TaskWaitLinkImplicit()
	if explicitTaskWait {
		waitLink = inboxfollow.TaskWaitLinkExplicit()
	}

	twinState := inboxfollow.TwinStateAbsent()
	if c.hasTwinSession {
		switch {
		case c.twinPending:
			twinState = inboxfollow.TwinStatePending()
		case c.twinReady:
			twinState = inboxfollow.TwinStateReady()
		default:
			twinState = inboxfollow.TwinStateSessionUnavailable()
		}
	}

	replyObligation := inboxfollow.ReplyObligationOwed()
	hasTaskFollowNext := explicitTaskWait && c.followNext != ""
	if !hasTaskFollowNext {
		switch {
		case !c.canReply:
			replyObligation = inboxfollow.ReplyObligationNone()
		case c.itemKind == "bot" || c.itemKind == "post" || c.itemKind == "assistant_post" || c.itemSource == "assistant":
			replyObligation = inboxfollow.ReplyObligationNone()
		case c.tier == "fyi" || c.tier == "noise":
			replyObligation = inboxfollow.ReplyObligationNone()
		case c.alreadyReplied:
			replyObligation = inboxfollow.ReplyObligationNone()
		case c.itemKind == "group" && c.tier == "" && !c.atMe && !c.hasTwinSession && !explicitTaskWait:
			replyObligation = inboxfollow.ReplyObligationNone()
		}
	}

	dedup := inboxfollow.NewTaskEventDedupKey(taskID, c.eventKind, inboxfollow.ParseEventStamp(strconv.FormatInt(c.eventAt.Wire(), 10)))
	lastKey := inboxfollow.ParseDedupKey(c.lastTaskEventKey)
	settlement := inboxfollow.SettlementStateFresh()
	switch {
	case lastKey.Equal(dedup):
		settlement = inboxfollow.SettlementStateDuplicateEvent()
	case c.settledOf == "todo:"+taskID.Wire():
		settlement = inboxfollow.SettlementStateAlreadySettled()
	}

	ctxVal, ctxFail := outcome.Unpack(
		inboxfollow.NewTerminalContextBuilder(c.eventKind, eligibility, settlement).
			Work(replyObligation, waitLink, twinState).
			Build(),
	)
	if ctxFail != nil {
		return inboxfollow.TerminalDecisionNoop()
	}
	dec := inboxfollow.DecideTaskTerminalOutcome(ctxVal)
	if c.personalTask && !dec.IsArchiveDeterministic() && !dec.IsDefer() {
		return inboxfollow.TerminalDecisionNoop()
	}
	return dec
}

// parseFollowDelay reads a duration that may count days ("2d", "2d12h"), which time.ParseDuration does not.
// Durations beyond the 14d ceiling saturate so ClampCheckAt clamps them cleanly.
func parseFollowDelay(raw string) (time.Duration, bool) {
	days, rest, hasDays := strings.Cut(raw, "d")
	if !hasDays {
		d, err := time.ParseDuration(raw)
		return d, err == nil
	}
	negative := strings.HasPrefix(days, "-")
	if negative {
		days = strings.TrimPrefix(days, "-")
	}
	n, err := strconv.Atoi(days)
	if err != nil || n < 0 {
		return 0, false
	}
	var more time.Duration
	if rest != "" {
		more, err = time.ParseDuration(rest)
		if err != nil || more < 0 {
			return 0, false
		}
	}
	d := followMaxDuration + time.Hour
	if n <= int(followMaxDuration/(24*time.Hour)) {
		d = time.Duration(n) * 24 * time.Hour
		if more <= followMaxDuration-d {
			d += more
		} else {
			d = followMaxDuration + time.Hour
		}
	}
	if negative {
		d = -d
	}
	return d, true
}

func safeInstant(t, now time.Time) instant.Instant {
	minAllowed := now.Add(30 * time.Minute)
	if t.Before(minAllowed) {
		return instant.At(minAllowed)
	}
	maxAllowed := now.Add(followMaxDuration)
	if t.After(maxAllowed) {
		return instant.At(maxAllowed)
	}
	return instant.At(t)
}

func describeTargetError(rawKind, rawTask, rawRef string) error {
	if rawTask != "" && rawRef != "" {
		return fmt.Errorf("follow cannot specify both task_id and external_ref")
	}
	switch strings.ToLower(rawKind) {
	case "counterparty":
		return fmt.Errorf("follow.target_kind \"counterparty\" cannot be combined with task_id or external_ref")
	case "task":
		if rawTask == "" {
			return fmt.Errorf("follow.task_id is required when follow.target_kind is \"task\"")
		}
		return fmt.Errorf("follow.target_kind \"task\" cannot be combined with external_ref")
	case "external_entity":
		if rawRef == "" {
			return fmt.Errorf("follow.external_ref is required when follow.target_kind is \"external_entity\"")
		}
		return fmt.Errorf("follow.target_kind \"external_entity\" cannot be combined with task_id")
	default:
		return fmt.Errorf("invalid follow target specification")
	}
}

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for idx := range s {
		if n == maxRunes {
			return strings.TrimSpace(s[:idx])
		}
		n++
	}
	return s
}

type recordWriter struct{ record Record }

func (w *recordWriter) VisitFollowPlan(who, next inboxfollow.LabelText, target inboxfollow.Target, checkAt instant.Instant) {
	w.record.Who = who.Wire()
	w.record.Next = next.Wire()
	w.record.CheckAt = time.Unix(0, checkAt.Wire()).UTC()
	target.Accept(w)
}

func (w *recordWriter) VisitTarget(kind inboxfollow.TargetKind, taskID opt.Option[inboxfollow.FollowTaskID], externalRef opt.Option[inboxfollow.ExternalRef]) {
	var kw wireTargetKindWriter
	kind.Accept(&kw)
	w.record.TargetKind = kw.value
	w.record.TaskID = opt.Fold(taskID, func(id inboxfollow.FollowTaskID) assistantwire.TaskID {
		return assistantwire.TaskID(id.Wire())
	}, func() assistantwire.TaskID { return "" })
	w.record.ExternalRef = opt.Fold(externalRef, func(ref inboxfollow.ExternalRef) assistantwire.InboxFollowExternalRef {
		return assistantwire.InboxFollowExternalRef(ref.Wire())
	}, func() assistantwire.InboxFollowExternalRef { return "" })
}

type wireTargetKindWriter struct {
	value assistantwire.InboxFollowTargetKind
}

func (w *wireTargetKindWriter) VisitCounterparty() { w.value = assistantwire.FollowTargetCounterparty }
func (w *wireTargetKindWriter) VisitTask()         { w.value = assistantwire.FollowTargetTask }
func (w *wireTargetKindWriter) VisitExternalEntity() {
	w.value = assistantwire.FollowTargetExternalEntity
}

type eventKindWriter struct {
	token    string
	chainKey string
}

func (w *eventKindWriter) VisitDone() {
	w.token, w.chainKey = "done", "assistant-inbox_chain.task_event_done"
}
func (w *eventKindWriter) VisitCancelled() {
	w.token, w.chainKey = "cancelled", "assistant-inbox_chain.task_event_cancelled"
}
func (w *eventKindWriter) VisitFailedStart() {
	w.token, w.chainKey = "failed_start", "assistant-inbox_chain.task_event_failed_start"
}

type progressKindWriter struct {
	token    string
	chainKey string
}

func (w *progressKindWriter) VisitBlocked() {
	w.token, w.chainKey = "blocked", "assistant-inbox_chain.task_event_blocked"
}
func (w *progressKindWriter) VisitNeedsOwner() {
	w.token, w.chainKey = "needs_owner", "assistant-inbox_chain.task_event_needs_owner"
}

// NowState projects an Inbox item's state key ("now") from its fields alone.
type NowState struct {
	open               bool
	doneBy             string
	latestDoneBy       string
	tier               string
	hasSuggestion      bool
	suggestionKind     string
	suggestionHandback bool
	hasHandling        bool
	handlingState      string
	agentState         string
	agentSessionID     string
	hasFollow          bool
	followChecks       int
	followDue          bool
	agedOutReason      string
}

// Done records a closed item's DoneBy, latest ChainDone By, and aged-out reason constant.
func (n *NowState) Done(doneBy, latestDoneBy, agedOutReason string) {
	n.open = false
	n.doneBy = doneBy
	n.latestDoneBy = latestDoneBy
	n.agedOutReason = agedOutReason
}

// Open records an open item's tier.
func (n *NowState) Open(tier string) {
	n.open = true
	n.tier = tier
}

// Suggestion records the current suggestion's kind and handback flag.
func (n *NowState) Suggestion(kind string, handback bool) {
	n.hasSuggestion = true
	n.suggestionKind = kind
	n.suggestionHandback = handback
}

// Handling records the item's handling and agent states.
func (n *NowState) Handling(state, agentState, agentSessionID string) {
	n.hasHandling = true
	n.handlingState = state
	n.agentState = agentState
	n.agentSessionID = agentSessionID
}

// Follow records the item's follow check count and due flag.
func (n *NowState) Follow(checks int, due bool) {
	n.hasFollow = true
	n.followChecks = checks
	n.followDue = due
}

// Record returns a Record carrying the computed NowKey.
func (n *NowState) Record() Record {
	return Record{NowKey: n.key()}
}

func (n *NowState) key() string {
	if !n.open {
		if n.doneBy == "read" && n.latestDoneBy == "muted" {
			return "done_muted"
		}
		switch n.doneBy {
		case "replied":
			return "done_replied"
		case "manager":
			return "done_manager"
		case "user", "task":
			return "done_user"
		case "read":
			return "done_read"
		case "dismissed":
			return "done_dismissed"
		case "superseded":
			return "done_superseded"
		case n.agedOutReason:
			if n.agedOutReason != "" {
				return "done_aged_out"
			}
		}
		return ""
	}
	if n.tier == "noise" {
		return "folded"
	}
	if n.hasSuggestion && n.suggestionKind != "conclusion" {
		if n.suggestionHandback {
			return "decide"
		}
		switch n.suggestionKind {
		case "reply":
			return "confirm_reply"
		case "agent":
			return "confirm_agent"
		case "handoff":
			return "confirm_handoff"
		case "todo":
			return "confirm_todo"
		}
	}
	if !n.hasSuggestion && n.hasHandling {
		if n.agentState == "queued" && n.agentSessionID == "" && n.handlingState == "looking" {
			return "queued"
		}
		switch n.handlingState {
		case "looking":
			return "looking"
		case "agent":
			return "agent_working"
		case "waiting":
			return "waiting"
		case "failed":
			return "failed"
		}
	}
	if n.hasFollow {
		if n.followChecks >= 3 {
			return "follow_up_ask"
		}
		if n.followDue {
			return "check_due"
		}
	}
	if n.tier == "fyi" {
		return "fyi"
	}
	return "needs_you"
}
