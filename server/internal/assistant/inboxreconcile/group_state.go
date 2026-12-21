package inboxreconcile

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisepure"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

// GroupReadAction is the outcome of a read-only source state report on an open grouped Inbox item.
type GroupReadAction struct{ kind uint8 }

const (
	groupReadRecordOnly uint8 = iota + 1
	groupReadWake
	groupReadFile
)

// GroupReadRecordOnly records Read without waking the handling conversation or filing the item.
func GroupReadRecordOnly() GroupReadAction { return GroupReadAction{kind: groupReadRecordOnly} }

// GroupReadWake queues a waking self_read note on the item's handling conversation.
func GroupReadWake() GroupReadAction { return GroupReadAction{kind: groupReadWake} }

// GroupReadFile archives the item with done_by=read and closes handling.
func GroupReadFile() GroupReadAction { return GroupReadAction{kind: groupReadFile} }

func (a GroupReadAction) String() string {
	switch a.kind {
	case groupReadRecordOnly:
		return "record_only"
	case groupReadWake:
		return "wake"
	case groupReadFile:
		return "file"
	default:
		return "invalid"
	}
}

// DecideGroupReadAction selects the state transition for a read-only source state report on an open
// grouped Inbox item (when the report is not a reply and the item is not yet marked Read).
//
// Priority order:
//  1. Persona's own send or a reply already recorded at this position -> record Read only.
//  2. Pending suggestion (any kind, including a legacy draft or an FYI conclusion) -> record Read
//     only so reading the source never wakes or archives a ready decision.
//  3. Active handling (looking, waiting, agent, an active running slot, or a legacy running agent)
//     -> record Read only so an in-flight or waiting turn is neither woken again nor archived mid-flight.
//  4. Non-active FYI or noise without a follow-up or pending wake -> file with done_by=read
//     whether or not a handling conversation exists or the AI twin is enabled.
//  5. Non-active open Action or untriaged item with a handling conversation and the AI twin on ->
//     queue a waking self_read note.
//  6. Otherwise -> record Read only.
func DecideGroupReadAction(ownOrSelfReplied, hasSuggestion, handlingActive, hasConversation, twinEnabled, hasFollow, hasPendingWake bool, tier string) GroupReadAction {
	switch {
	case ownOrSelfReplied:
		return GroupReadRecordOnly()
	case hasSuggestion:
		return GroupReadRecordOnly()
	case handlingActive:
		return GroupReadRecordOnly()
	case (tier == "fyi" || tier == "noise") && !hasFollow && !hasPendingWake:
		return GroupReadFile()
	case hasConversation && twinEnabled && (tier == "action" || tier == ""):
		return GroupReadWake()
	default:
		return GroupReadRecordOnly()
	}
}

// GroupRepliedAction describes how a source self_replied report updates an open grouped Inbox item.
type GroupRepliedAction struct {
	clearSuggestion  bool
	synthesizeFollow bool
	setWaiting       bool
	keepAgent        bool
	disarmAutoStart  bool
}

// ClearSuggestion reports whether the owner's source reply supersedes any pending suggestion or legacy draft.
func (a GroupRepliedAction) ClearSuggestion() bool { return a.clearSuggestion }

// SynthesizeFollow reports whether the reply should synthesize a default counterparty follow-up.
func (a GroupRepliedAction) SynthesizeFollow() bool { return a.synthesizeFollow }

// SetWaiting reports whether handling should transition to HandlingWaiting before any wake admission.
func (a GroupRepliedAction) SetWaiting() bool { return a.setWaiting }

// KeepAgent reports whether HandlingAgent should be preserved across the source reply.
func (a GroupRepliedAction) KeepAgent() bool { return a.keepAgent }

// DisarmAutoStart reports whether a preserved SuggestAgent auto-start timer must be disarmed to manual.
func (a GroupRepliedAction) DisarmAutoStart() bool { return a.disarmAutoStart }

// DecideGroupRepliedAction selects the state transition for a source self_replied report on an open
// grouped Inbox item.
//
// Case A: no suggestion, a replaceable reply draft, a non-handback FYI conclusion, or a legacy draft
// -> supersede the suggestion/draft, synthesize a default counterparty follow-up (when handled), and
// move to Waiting (unless an Agent is running).
// Case B: any actionable non-replaceable pending suggestion (todo, handoff, agent, handback, or an
// in-flight/failed-publication reply) -> preserve the suggestion, disarm SuggestAgent auto-start, do
// not synthesize a follow-up, and do not overwrite Handling to Waiting.
func DecideGroupRepliedAction(hasSuggestion, replaceableReply, isFYIConclusion, isLegacyDraft, wasAgent bool) GroupRepliedAction {
	fact := supervisepure.NewSendFactView(true, connectorwire.OutboundIdentityUser, true, "", 0, time.Time{}, "", "", 0, true)
	item := supervisepure.NewInboxSettlementView(
		"", true, "", hasSuggestion, "", 0,
		replaceableReply, false, isFYIConclusion, isLegacyDraft,
		0, false, wasAgent, true, false, false, false, nil,
	)
	dec := supervisepure.SendSettlesItem(fact, item)
	return GroupRepliedAction{
		clearSuggestion:  dec.ClearDraft(),
		synthesizeFollow: dec.SynthesizeFollow(),
		setWaiting:       dec.AdvanceState(),
		keepAgent:        dec.KeepAgent(),
		disarmAutoStart:  dec.DisarmAutoStart(),
	}
}

// ShouldClearFollowOnSuggest reports whether submitting a new suggestion clears an existing Follow.
// A done conclusion always clears any Follow (even from a handed-off conversation, since it closes
// the item). For non-done suggestions from a handed-off conversation (isManagerTurn == false), Follow
// is preserved because HandlingWaiting is not cleared. For the item's own processing conversation
// (isManagerTurn == true), conclusions clear any Follow, non-handback actionable suggestions clear
// default/counterparty follows while preserving structured task and external-entity subscriptions,
// and handback or empty kinds preserve any existing Follow.
func ShouldClearFollowOnSuggest(isManagerTurn bool, kind, outcome string, handback bool, targetKind assistantwire.InboxFollowTargetKind) bool {
	if kind == "conclusion" && outcome == "done" {
		return true
	}
	if !isManagerTurn {
		return false
	}
	if kind == "conclusion" {
		return true
	}
	if kind == "" || handback {
		return false
	}
	return targetKind == "" || targetKind == assistantwire.FollowTargetCounterparty
}

// ShouldClearSuggestionOnFollow reports whether submitting a follow-only update (kind == "")
// from the item's own processing conversation clears an existing pending suggestion.
// Non-reply, non-handback suggestions (todo, handoff, agent, conclusion) are superseded when the
// processing conversation transitions the matter to waiting; reply drafts and handback cards remain
// alongside an explicit follow.
func ShouldClearSuggestionOnFollow(kind string, handback bool) bool {
	return kind != "" && kind != "reply" && !handback
}

// ResolveRecapOnlyBackState resolves the handling state restored after a recap-only inbox_suggest
// turn when no new suggestion or follow-up is submitted.
func ResolveRecapOnlyBackState(back string, hasSuggestion bool, looking, failed, done string) string {
	if hasSuggestion || back == "" || back == looking || back == failed {
		return done
	}
	return back
}

// SuggestHasWrite reports whether an inbox_suggest request carries any item write beyond task_link.
func SuggestHasWrite(kind string, hasFollow, hasReported bool, recap, title, summary string, relatedCount int) bool {
	return kind != "" || hasFollow || hasReported ||
		strings.TrimSpace(recap) != "" || strings.TrimSpace(title) != "" ||
		strings.TrimSpace(summary) != "" || relatedCount > 0
}

// PartitionGroupStates splits a connector batch into ordinary things and source-only group state reports.
func PartitionGroupStates[T any](items []T, isState func(T) bool) (rest, states []T) {
	rest = items[:0:0]
	for _, item := range items {
		if isState(item) {
			states = append(states, item)
		} else {
			rest = append(rest, item)
		}
	}
	return rest, states
}

// GroupStateReplyStamp formats a source reply timestamp in loc, falling back to now when at is zero
// and to time.UTC when loc is nil.
func GroupStateReplyStamp(at, now time.Time, loc *time.Location) string {
	if at.IsZero() {
		at = now
	}
	if loc == nil {
		loc = time.UTC
	}
	return at.In(loc).Format("2006-01-02 15:04")
}

// GroupStateHasSelfReply reports whether last already has a settlement or self-reply idempotency marker.
func GroupStateHasSelfReply[T any](settledOf, repliedOf, last string, chain []T, posAfter func(a, b string) bool, hasChainSelfReply func(T) bool) bool {
	if posAfter(settledOf, "-1") && !posAfter(last, settledOf) {
		return true
	}
	if repliedOf != "" && repliedOf == last {
		return true
	}
	for _, e := range chain {
		if hasChainSelfReply(e) {
			return true
		}
	}
	return false
}
