package inboxfollow

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const (
	followMinMinutes          = 30
	followMaxMinutes          = 14 * 24 * 60
	followCounterpartyMinutes = 24 * 60
	followTaskMinutes         = 72 * 60
	labelTextMaxRunes         = 80
	sanitizedTitleMaxRunes    = 120
	sanitizedSummaryMaxRunes  = 300
	identifierMaxBytes        = 256
)

// TargetKind identifies what an Inbox follow-up wait subscribes to: the counterparty's reply,
// a confirmed open task's terminal transition, or an external entity. The zero TargetKind is
// invalid and every method raises a defect on it.
type TargetKind struct{ targetKind uint8 }

const (
	targetKindCounterparty uint8 = iota + 1
	targetKindTask
	targetKindExternalEntity
)

// TargetKindCounterparty waits on the other party's reply or movement.
func TargetKindCounterparty() TargetKind { return TargetKind{targetKind: targetKindCounterparty} }

// TargetKindTask subscribes to a confirmed open task's terminal transition.
func TargetKindTask() TargetKind { return TargetKind{targetKind: targetKindTask} }

// TargetKindExternalEntity waits on an external entity reference.
func TargetKindExternalEntity() TargetKind { return TargetKind{targetKind: targetKindExternalEntity} }

// ParseTargetKind decodes a persisted or wire target kind; empty normalizes to counterparty.
func ParseTargetKind(raw string) (out outcome.Of[TargetKind, Fail]) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "counterparty":
		return out.Ok(TargetKindCounterparty())
	case "task":
		return out.Ok(TargetKindTask())
	case "external_entity":
		return out.Ok(TargetKindExternalEntity())
	default:
		return out.Err(invalidValue("inboxfollow.target.invalid_kind", "targetKind"))
	}
}

// TargetKindVisitor receives each follow target kind.
type TargetKindVisitor interface {
	VisitCounterparty()
	VisitTask()
	VisitExternalEntity()
}

// Accept visits the target kind.
func (k TargetKind) Accept(v TargetKindVisitor) {
	switch k.targetKind {
	case targetKindCounterparty:
		v.VisitCounterparty()
	case targetKindTask:
		v.VisitTask()
	case targetKindExternalEntity:
		v.VisitExternalEntity()
	default:
		defect.Raise("inboxfollow.TargetKind.Accept", "the zero TargetKind")
	}
}

// IsCounterparty reports whether k waits on the counterparty.
func (k TargetKind) IsCounterparty() bool {
	if k.targetKind == 0 {
		defect.Raise("inboxfollow.TargetKind.IsCounterparty", "the zero TargetKind")
	}
	return k.targetKind == targetKindCounterparty
}

// IsTask reports whether k subscribes to a confirmed task.
func (k TargetKind) IsTask() bool {
	if k.targetKind == 0 {
		defect.Raise("inboxfollow.TargetKind.IsTask", "the zero TargetKind")
	}
	return k.targetKind == targetKindTask
}

// IsExternalEntity reports whether k waits on an external entity.
func (k TargetKind) IsExternalEntity() bool {
	if k.targetKind == 0 {
		defect.Raise("inboxfollow.TargetKind.IsExternalEntity", "the zero TargetKind")
	}
	return k.targetKind == targetKindExternalEntity
}

// DefaultSafetyWindow returns the default fallback check window for kind: 72h for task waits
// (which are event-driven on task terminal state) and 24h for counterparty or external-entity waits.
func DefaultSafetyWindow(kind TargetKind) instant.Span {
	if kind.targetKind == 0 {
		defect.Raise("inboxfollow.DefaultSafetyWindow", "the zero TargetKind")
	}
	if kind.targetKind == targetKindTask {
		return instant.ParseMinutes(followTaskMinutes)
	}
	return instant.ParseMinutes(followCounterpartyMinutes)
}

// FollowTaskID identifies a task referenced by a follow subscription or terminal event.
// The zero FollowTaskID is empty and invalid; ParseFollowTaskID produces only non-empty bounded identifiers.
type FollowTaskID struct{ followTaskID string }

// ParseFollowTaskID validates and constructs a FollowTaskID.
func ParseFollowTaskID(raw string) (out outcome.Of[FollowTaskID, Fail]) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > identifierMaxBytes || strings.ContainsFunc(s, isUnsafeIdentifierRune) {
		return out.Err(invalidValue("inboxfollow.task.invalid", "task"))
	}
	return out.Ok(FollowTaskID{followTaskID: s})
}

// Wire returns the raw task identifier for adapters.
func (t FollowTaskID) Wire() string { return t.followTaskID }

// Equal reports whether t and other name the same task.
func (t FollowTaskID) Equal(other FollowTaskID) bool {
	if t.followTaskID == "" || other.followTaskID == "" {
		defect.Raise("inboxfollow.FollowTaskID.Equal", "the zero FollowTaskID")
	}
	return t.followTaskID == other.followTaskID
}

// ExternalRef identifies an external entity reference awaited by an external-entity follow.
// The zero ExternalRef is empty and invalid; ParseExternalRef produces only valid bounded values.
type ExternalRef struct{ externalRef string }

// ParseExternalRef validates and constructs an ExternalRef.
func ParseExternalRef(raw string) (out outcome.Of[ExternalRef, Fail]) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > identifierMaxBytes || strings.ContainsFunc(s, isControlOrLineSep) {
		return out.Err(invalidValue("inboxfollow.external_ref.invalid", "externalRef"))
	}
	return out.Ok(ExternalRef{externalRef: s})
}

// Wire returns the raw external entity reference for adapters.
func (r ExternalRef) Wire() string { return r.externalRef }

// LabelText holds a single-line bounded follow-up display label (such as who or next).
// The zero LabelText is empty and represents an omitted label.
type LabelText struct{ labelText string }

// ParseLabelText collapses whitespace and control characters to one line and clips to 80 runes with an ellipsis.
func ParseLabelText(raw string) LabelText {
	return LabelText{labelText: clipRunesEllipsis(collapseSingleLine(raw), labelTextMaxRunes)}
}

// Wire returns the normalized single-line text for adapters.
func (l LabelText) Wire() string { return l.labelText }

// Empty reports whether l carries no text.
func (l LabelText) Empty() bool { return l.labelText == "" }

// SanitizedText holds prompt-injection-hardened single-line text extracted from untrusted task
// titles or conclusions. The zero SanitizedText is empty.
type SanitizedText struct{ sanitizedText string }

// ParseSanitizedTitle strips control characters and persona delimiter tags, folds to one line,
// and clips to 120 runes.
func ParseSanitizedTitle(raw string) SanitizedText {
	return SanitizedText{sanitizedText: sanitizeContextText(raw, sanitizedTitleMaxRunes)}
}

// ParseSanitizedSummary strips control characters and persona delimiter tags, folds to one line,
// and clips to 300 runes.
func ParseSanitizedSummary(raw string) SanitizedText {
	return SanitizedText{sanitizedText: sanitizeContextText(raw, sanitizedSummaryMaxRunes)}
}

// Wire returns the sanitized text for adapters.
func (s SanitizedText) Wire() string { return s.sanitizedText }

// Empty reports whether s carries no text.
func (s SanitizedText) Empty() bool { return s.sanitizedText == "" }

// TaskEventKind identifies the terminal outcome of a linked task.
// The zero TaskEventKind is invalid and every method raises a defect on it.
type TaskEventKind struct{ taskEventKind uint8 }

const (
	taskEventDone uint8 = iota + 1
	taskEventCancelled
	taskEventFailedStart
)

// TaskEventKindDone marks normal task completion (DoneAt != nil, not cancelled, no start error).
func TaskEventKindDone() TaskEventKind { return TaskEventKind{taskEventKind: taskEventDone} }

// TaskEventKindCancelled marks an explicitly cancelled task.
func TaskEventKindCancelled() TaskEventKind { return TaskEventKind{taskEventKind: taskEventCancelled} }

// TaskEventKindFailedStart marks a task whose execution failed to start.
func TaskEventKindFailedStart() TaskEventKind {
	return TaskEventKind{taskEventKind: taskEventFailedStart}
}

// ParseTaskEventKind decodes a terminal event kind token.
func ParseTaskEventKind(raw string) (out outcome.Of[TaskEventKind, Fail]) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done":
		return out.Ok(TaskEventKindDone())
	case "cancelled":
		return out.Ok(TaskEventKindCancelled())
	case "failed_start":
		return out.Ok(TaskEventKindFailedStart())
	default:
		return out.Err(invalidValue("inboxfollow.event.invalid_kind", "event"))
	}
}

// TaskEventKindVisitor receives each task terminal event kind.
type TaskEventKindVisitor interface {
	VisitDone()
	VisitCancelled()
	VisitFailedStart()
}

// Accept visits the terminal event kind.
func (k TaskEventKind) Accept(v TaskEventKindVisitor) {
	switch k.taskEventKind {
	case taskEventDone:
		v.VisitDone()
	case taskEventCancelled:
		v.VisitCancelled()
	case taskEventFailedStart:
		v.VisitFailedStart()
	default:
		defect.Raise("inboxfollow.TaskEventKind.Accept", "the zero TaskEventKind")
	}
}

// IsDone reports whether k is normal completion.
func (k TaskEventKind) IsDone() bool {
	if k.taskEventKind == 0 {
		defect.Raise("inboxfollow.TaskEventKind.IsDone", "the zero TaskEventKind")
	}
	return k.taskEventKind == taskEventDone
}

// IsCancelled reports whether k is cancellation.
func (k TaskEventKind) IsCancelled() bool {
	if k.taskEventKind == 0 {
		defect.Raise("inboxfollow.TaskEventKind.IsCancelled", "the zero TaskEventKind")
	}
	return k.taskEventKind == taskEventCancelled
}

// IsFailedStart reports whether k is a failed start.
func (k TaskEventKind) IsFailedStart() bool {
	if k.taskEventKind == 0 {
		defect.Raise("inboxfollow.TaskEventKind.IsFailedStart", "the zero TaskEventKind")
	}
	return k.taskEventKind == taskEventFailedStart
}

// EventStamp identifies the timestamp token of a task terminal transition (e.g. UTC unix nanoseconds, or "0" when unknown).
// The zero EventStamp is empty and formats as "0" when building a dedup key.
type EventStamp struct{ eventStamp string }

// ParseEventStamp normalizes a timestamp token for deterministic dedup key construction.
func ParseEventStamp(raw string) EventStamp {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 64 || strings.ContainsFunc(s, isUnsafeIdentifierRune) {
		return EventStamp{eventStamp: "0"}
	}
	return EventStamp{eventStamp: s}
}

// DedupKey is the deterministic idempotency stamp for one task terminal event evaluated on an Inbox item.
// The zero DedupKey is empty and represents no previously recorded terminal event.
type DedupKey struct{ dedupKey string }

// NewTaskEventDedupKey builds a collision-free idempotency key for (taskID, kind, stamp).
func NewTaskEventDedupKey(taskID FollowTaskID, kind TaskEventKind, stamp EventStamp) DedupKey {
	if taskID.followTaskID == "" {
		defect.Raise("inboxfollow.NewTaskEventDedupKey", "the zero FollowTaskID")
	}
	kindToken := ""
	switch kind.taskEventKind {
	case taskEventDone:
		kindToken = "done"
	case taskEventCancelled:
		kindToken = "cancelled"
	case taskEventFailedStart:
		kindToken = "failed_start"
	default:
		defect.Raise("inboxfollow.NewTaskEventDedupKey", "the zero TaskEventKind")
	}
	token := stamp.eventStamp
	if token == "" {
		token = "0"
	}
	return DedupKey{
		dedupKey: "task:" + strconv.Itoa(len(taskID.followTaskID)) + ":" + taskID.followTaskID + ":" + kindToken + ":" + token,
	}
}

// ParseDedupKey wraps a persisted dedup stamp.
func ParseDedupKey(raw string) DedupKey {
	return DedupKey{dedupKey: strings.TrimSpace(raw)}
}

// Wire returns the persisted dedup key for adapters.
func (d DedupKey) Wire() string { return d.dedupKey }

// Empty reports whether d has no stamp.
func (d DedupKey) Empty() bool { return d.dedupKey == "" }

// Equal reports whether d and other carry the same non-empty dedup stamp.
func (d DedupKey) Equal(other DedupKey) bool {
	return d.dedupKey != "" && d.dedupKey == other.dedupKey
}

// Target is a validated follow-up subscription target combining kind with its required reference.
// The zero Target is invalid and every method raises a defect on it.
type Target struct {
	kind        TargetKind
	taskID      opt.Option[FollowTaskID]
	externalRef opt.Option[ExternalRef]
}

// NewTarget validates target kind and references, inferring task or external_entity when kind is omitted.
func NewTarget(kind opt.Option[TargetKind], taskID opt.Option[FollowTaskID], externalRef opt.Option[ExternalRef]) (out outcome.Of[Target, Fail]) {
	hasTask := opt.Fold(taskID, func(id FollowTaskID) bool {
		if id.followTaskID == "" {
			defect.Raise("inboxfollow.NewTarget", "the zero FollowTaskID")
		}
		return true
	}, func() bool { return false })
	hasRef := opt.Fold(externalRef, func(ref ExternalRef) bool {
		if ref.externalRef == "" {
			defect.Raise("inboxfollow.NewTarget", "the zero ExternalRef")
		}
		return true
	}, func() bool { return false })
	if hasTask && hasRef {
		return out.Err(invalidValue("inboxfollow.target.conflict", "target"))
	}
	resolved := opt.Fold(kind, func(k TargetKind) TargetKind {
		if k.targetKind == 0 {
			defect.Raise("inboxfollow.NewTarget", "the zero TargetKind")
		}
		return k
	}, func() TargetKind {
		if hasTask {
			return TargetKindTask()
		}
		if hasRef {
			return TargetKindExternalEntity()
		}
		return TargetKindCounterparty()
	})
	switch resolved.targetKind {
	case targetKindCounterparty:
		if hasTask || hasRef {
			return out.Err(invalidValue("inboxfollow.target.counterparty_conflict", "target"))
		}
	case targetKindTask:
		if !hasTask {
			return out.Err(invalidValue("inboxfollow.target.task_required", "task"))
		}
		if hasRef {
			return out.Err(invalidValue("inboxfollow.target.conflict", "externalRef"))
		}
	case targetKindExternalEntity:
		if !hasRef {
			return out.Err(invalidValue("inboxfollow.target.external_ref_required", "externalRef"))
		}
		if hasTask {
			return out.Err(invalidValue("inboxfollow.target.conflict", "task"))
		}
	default:
		defect.Raise("inboxfollow.NewTarget", "the zero TargetKind")
	}
	return out.Ok(Target{kind: resolved, taskID: taskID, externalRef: externalRef})
}

// TargetVisitor receives a Target's kind and optional reference.
type TargetVisitor interface {
	VisitTarget(kind TargetKind, taskID opt.Option[FollowTaskID], externalRef opt.Option[ExternalRef])
}

// Accept visits t's kind and reference.
func (t Target) Accept(v TargetVisitor) {
	if t.kind.targetKind == 0 {
		defect.Raise("inboxfollow.Target.Accept", "the zero Target")
	}
	v.VisitTarget(t.kind, t.taskID, t.externalRef)
}

// IsTask reports whether t subscribes to a confirmed task.
func (t Target) IsTask() bool {
	if t.kind.targetKind == 0 {
		defect.Raise("inboxfollow.Target.IsTask", "the zero Target")
	}
	return t.kind.IsTask()
}

// IsCounterparty reports whether t waits on the counterparty.
func (t Target) IsCounterparty() bool {
	if t.kind.targetKind == 0 {
		defect.Raise("inboxfollow.Target.IsCounterparty", "the zero Target")
	}
	return t.kind.IsCounterparty()
}

// IsExternalEntity reports whether t waits on an external entity.
func (t Target) IsExternalEntity() bool {
	if t.kind.targetKind == 0 {
		defect.Raise("inboxfollow.Target.IsExternalEntity", "the zero Target")
	}
	return t.kind.IsExternalEntity()
}

// MatchesTask reports whether t explicitly subscribes to taskID.
func (t Target) MatchesTask(taskID FollowTaskID) bool {
	if t.kind.targetKind == 0 {
		defect.Raise("inboxfollow.Target.MatchesTask", "the zero Target")
	}
	if taskID.followTaskID == "" {
		defect.Raise("inboxfollow.Target.MatchesTask", "the zero FollowTaskID")
	}
	if !t.kind.IsTask() {
		return false
	}
	return opt.Fold(t.taskID, func(id FollowTaskID) bool { return id.Equal(taskID) }, func() bool { return false })
}

// ClampCheckAt resolves and clamps a follow-up check time to [now+30m, now+14d],
// defaulting to now + DefaultSafetyWindow(target.kind) when candidate is absent.
func ClampCheckAt(now instant.Instant, candidate opt.Option[instant.Instant], target Target) instant.Instant {
	if !now.Known() {
		defect.Raise("inboxfollow.ClampCheckAt", "an unknown now")
	}
	if target.kind.targetKind == 0 {
		defect.Raise("inboxfollow.ClampCheckAt", "the zero Target")
	}
	at := opt.Fold(candidate, func(c instant.Instant) instant.Instant {
		if !c.Known() {
			return now
		}
		return c
	}, func() instant.Instant {
		return now.After(DefaultSafetyWindow(target.kind))
	})
	floor := now.After(instant.ParseMinutes(followMinMinutes))
	if at.Before(floor) {
		return floor
	}
	ceiling := now.After(instant.ParseMinutes(followMaxMinutes))
	if ceiling.Before(at) {
		return ceiling
	}
	return at
}

// FollowPlan is a normalized follow-up subscription ready for persistence.
// The zero FollowPlan is invalid and Accept raises a defect on it.
type FollowPlan struct {
	who     LabelText
	next    LabelText
	target  Target
	checkAt instant.Instant
}

// NewFollowPlan assembles a validated follow-up plan.
func NewFollowPlan(who, next LabelText, target Target, checkAt instant.Instant) FollowPlan {
	if target.kind.targetKind == 0 {
		defect.Raise("inboxfollow.NewFollowPlan", "the zero Target")
	}
	if !checkAt.Known() {
		defect.Raise("inboxfollow.NewFollowPlan", "an unknown checkAt")
	}
	return FollowPlan{who: who, next: next, target: target, checkAt: checkAt}
}

// FollowPlanVisitor receives all parts of a FollowPlan.
type FollowPlanVisitor interface {
	VisitFollowPlan(who, next LabelText, target Target, checkAt instant.Instant)
}

// Accept visits p's normalized fields.
func (p FollowPlan) Accept(v FollowPlanVisitor) {
	if p.target.kind.targetKind == 0 || !p.checkAt.Known() {
		defect.Raise("inboxfollow.FollowPlan.Accept", "the zero FollowPlan")
	}
	v.VisitFollowPlan(p.who, p.next, p.target, p.checkAt)
}

func isControlOrLineSep(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

func isUnsafeIdentifierRune(r rune) bool {
	return isControlOrLineSep(r) || unicode.IsSpace(r)
}

func collapseSingleLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range strings.TrimSpace(s) {
		if isControlOrLineSep(r) || unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func sanitizeContextText(raw string, maxRunes int) string {
	s := stripPersonaTags(raw)
	s = collapseSingleLine(s)
	return clipRunes(s, maxRunes)
}

// stripPersonaTags removes any <persona-...> or </persona-...> delimiter tags iteratively (ASCII case-insensitively)
// so nested/reconstructed tag injection payloads cannot survive sanitization. Every replacement strictly shortens s
// (removing at least 9 bytes), guaranteeing fixed-point termination without slicing by strings.ToLower offsets.
func stripPersonaTags(s string) string {
	for {
		next, changed := stripPersonaTagsOnce(s)
		if !changed {
			return next
		}
		s = next
	}
}

func hasASCIIPrefixFold(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func stripPersonaTagsOnce(s string) (string, bool) {
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	i := 0
	for i < len(s) {
		openIdx := strings.IndexByte(s[i:], '<')
		if openIdx < 0 {
			b.WriteString(s[i:])
			break
		}
		absOpen := i + openIdx
		rest := s[absOpen+1:]
		isClosing := hasASCIIPrefixFold(rest, "/persona-")
		if isClosing || hasASCIIPrefixFold(rest, "persona-") {
			b.WriteString(s[i:absOpen])
			changed = true
			closeIdx := strings.IndexByte(rest, '>')
			if closeIdx < 0 {
				// Unclosed delimiter tag: strip the prefix marker only and continue scanning.
				if isClosing {
					i = absOpen + 1 + len("/persona-")
				} else {
					i = absOpen + 1 + len("persona-")
				}
				continue
			}
			i = absOpen + 1 + closeIdx + 1
			b.WriteByte(' ')
			continue
		}
		b.WriteString(s[i : absOpen+1])
		i = absOpen + 1
	}
	return b.String(), changed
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

func clipRunesEllipsis(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for idx := range s {
		if n == maxRunes {
			return s[:idx] + "…"
		}
		n++
	}
	return s
}
