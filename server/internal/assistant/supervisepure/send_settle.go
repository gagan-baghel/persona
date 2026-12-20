package supervisepure

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

// SendFactView is the pure snapshot of an outbound send fact or poll reply signal evaluated by
// SendSettlesItem. All fields stay unexported to satisfy library domain rules.
type SendFactView struct {
	delivered         bool
	identity          connectorwire.OutboundIdentity
	targetVerified    bool
	targetKind        connectorwire.TargetKind
	settledSeq        int64
	at                time.Time
	replyTo           string
	inboxItemID       string
	suggestionVersion int
	fromPoll          bool
}

// NewSendFactView constructs a SendFactView for SendSettlesItem.
func NewSendFactView(
	delivered bool,
	identity connectorwire.OutboundIdentity,
	targetVerified bool,
	targetKind connectorwire.TargetKind,
	settledSeq int64,
	at time.Time,
	replyTo string,
	inboxItemID string,
	suggestionVersion int,
	fromPoll bool,
) SendFactView {
	return SendFactView{
		delivered:         delivered,
		identity:          identity,
		targetVerified:    targetVerified,
		targetKind:        targetKind,
		settledSeq:        settledSeq,
		at:                at,
		replyTo:           strings.TrimSpace(replyTo),
		inboxItemID:       strings.TrimSpace(inboxItemID),
		suggestionVersion: suggestionVersion,
		fromPoll:          fromPoll,
	}
}

func (v SendFactView) Delivered() bool                          { return v.delivered }
func (v SendFactView) Identity() connectorwire.OutboundIdentity { return v.identity }
func (v SendFactView) TargetVerified() bool                     { return v.targetVerified }
func (v SendFactView) TargetKind() connectorwire.TargetKind     { return v.targetKind }
func (v SendFactView) SettledSeq() int64                        { return v.settledSeq }
func (v SendFactView) At() time.Time                            { return v.at }
func (v SendFactView) ReplyTo() string                          { return v.replyTo }
func (v SendFactView) InboxItemID() string                      { return v.inboxItemID }
func (v SendFactView) SuggestionVersion() int                   { return v.suggestionVersion }
func (v SendFactView) FromPoll() bool                           { return v.fromPoll }

// InboxSettlementView is the pure snapshot of an Inbox item and its pending suggestion evaluated by
// SendSettlesItem. All fields stay unexported to satisfy library domain rules.
type InboxSettlementView struct {
	itemID                string
	open                  bool
	targetKind            connectorwire.TargetKind
	hasSuggestion         bool
	suggestionKind        string
	suggestionVersion     int
	replaceableReplyDraft bool
	userEditedDraft       bool
	isFYIConclusion       bool
	isLegacyDraft         bool
	draftSeq              int64
	draftSeqKnown         bool
	draftAt               time.Time
	handlingAgent         bool
	waitingOnOwner        bool
	newerInboundAfterSend bool
	uniqueActiveDMItem    bool
	attributableToLast    bool
	itemMessageIDs        []string
}

// NewInboxSettlementView constructs an InboxSettlementView for SendSettlesItem.
func NewInboxSettlementView(
	itemID string,
	open bool,
	targetKind connectorwire.TargetKind,
	hasSuggestion bool,
	suggestionKind string,
	suggestionVersion int,
	replaceableReplyDraft bool,
	userEditedDraft bool,
	isFYIConclusion bool,
	isLegacyDraft bool,
	draftSeq int64,
	draftSeqKnown bool,
	handlingAgent bool,
	waitingOnOwner bool,
	newerInboundAfterSend bool,
	uniqueActiveDMItem bool,
	attributableToLast bool,
	itemMessageIDs []string,
) InboxSettlementView {
	ids := make([]string, 0, len(itemMessageIDs))
	for _, id := range itemMessageIDs {
		if s := strings.TrimSpace(id); s != "" && !slices.Contains(ids, s) {
			ids = append(ids, s)
		}
	}
	return InboxSettlementView{
		itemID:                strings.TrimSpace(itemID),
		open:                  open,
		targetKind:            targetKind,
		hasSuggestion:         hasSuggestion,
		suggestionKind:        strings.TrimSpace(suggestionKind),
		suggestionVersion:     suggestionVersion,
		replaceableReplyDraft: replaceableReplyDraft,
		userEditedDraft:       userEditedDraft,
		isFYIConclusion:       isFYIConclusion,
		isLegacyDraft:         isLegacyDraft,
		draftSeq:              draftSeq,
		draftSeqKnown:         draftSeqKnown,
		handlingAgent:         handlingAgent,
		waitingOnOwner:        waitingOnOwner,
		newerInboundAfterSend: newerInboundAfterSend,
		uniqueActiveDMItem:    uniqueActiveDMItem,
		attributableToLast:    attributableToLast,
		itemMessageIDs:        ids,
	}
}

// WithDraftAt records the suggestion creation timestamp used as a fallback recency guard
// for pre-watermark drafts whose draftSeq is 0.
func (v InboxSettlementView) WithDraftAt(at time.Time) InboxSettlementView {
	v.draftAt = at
	return v
}

func (v InboxSettlementView) ItemID() string                       { return v.itemID }
func (v InboxSettlementView) Open() bool                           { return v.open }
func (v InboxSettlementView) TargetKind() connectorwire.TargetKind { return v.targetKind }
func (v InboxSettlementView) HasSuggestion() bool                  { return v.hasSuggestion }
func (v InboxSettlementView) SuggestionKind() string               { return v.suggestionKind }
func (v InboxSettlementView) SuggestionVersion() int               { return v.suggestionVersion }
func (v InboxSettlementView) ReplaceableReplyDraft() bool          { return v.replaceableReplyDraft }
func (v InboxSettlementView) UserEditedDraft() bool                { return v.userEditedDraft }
func (v InboxSettlementView) IsFYIConclusion() bool                { return v.isFYIConclusion }
func (v InboxSettlementView) IsLegacyDraft() bool                  { return v.isLegacyDraft }
func (v InboxSettlementView) DraftSeq() int64                      { return v.draftSeq }
func (v InboxSettlementView) DraftSeqKnown() bool                  { return v.draftSeqKnown }
func (v InboxSettlementView) DraftAt() time.Time                   { return v.draftAt }
func (v InboxSettlementView) HandlingAgent() bool                  { return v.handlingAgent }
func (v InboxSettlementView) WaitingOnOwner() bool                 { return v.waitingOnOwner }
func (v InboxSettlementView) NewerInboundAfterSend() bool          { return v.newerInboundAfterSend }
func (v InboxSettlementView) UniqueActiveDMItem() bool             { return v.uniqueActiveDMItem }
func (v InboxSettlementView) AttributableToLast() bool             { return v.attributableToLast }
func (v InboxSettlementView) ItemMessageIDs() []string             { return slices.Clone(v.itemMessageIDs) }

// SendSettlementDecision is the pure D1 decision returned by SendSettlesItem.
// ClearDraft and AdvanceState are strictly decoupled: a send that supersedes a stale draft
// must never advance the item to HandlingWaiting when newer inbound messages arrived after
// the send, when an Agent is running, or when the item is not waiting on the owner.
type SendSettlementDecision struct {
	clearDraft       bool
	advanceState     bool
	synthesizeFollow bool
	keepAgent        bool
	disarmAutoStart  bool
	annotate         bool
}

func (d SendSettlementDecision) ClearDraft() bool       { return d.clearDraft }
func (d SendSettlementDecision) AdvanceState() bool     { return d.advanceState }
func (d SendSettlementDecision) SynthesizeFollow() bool { return d.synthesizeFollow }
func (d SendSettlementDecision) KeepAgent() bool        { return d.keepAgent }
func (d SendSettlementDecision) DisarmAutoStart() bool  { return d.disarmAutoStart }
func (d SendSettlementDecision) Annotate() bool         { return d.annotate }

// SendSettlesItem is the shared D1 pure predicate governing both the connector poll path
// (DoneReplied) and the durable send-fact path (async projection and confirmation watermark check).
//
// For send-fact evaluation (fromPoll == false), ClearDraft is true ONLY when ALL hold:
//   - fact.delivered && fact.targetVerified && item.open
//   - fact.identity == user (and target kind is not bot_p2p)
//   - fact.settledSeq > item.draftSeq (and for draftSeq==0, fact.at is not before draftAt)
//   - !item.userEditedDraft && item.hasSuggestion && item.replaceableReplyDraft
//   - exact attribution:
//   - explicit item/suggestion linkage (inboxItemID matches and suggestionVersion matches or is 0); OR
//   - user_p2p: uniqueActiveDMItem && attributableToLast; OR
//   - group: replyTo != "" && replyTo in item.itemMessageIDs.
//
// Group root messages without linkage, thread-only matches without reply_to/linkage, bot/bot_p2p
// sends, non-replaceable suggestions (handoff/agent/todo/handback), and user-edited drafts NEVER
// clear the draft and NEVER advance state — they set Annotate=true only.
func SendSettlesItem(fact SendFactView, item InboxSettlementView) SendSettlementDecision {
	if !fact.delivered || !fact.targetVerified || !item.open {
		return SendSettlementDecision{}
	}
	if fact.targetKind.Valid() && item.targetKind.Valid() && fact.targetKind != item.targetKind {
		return SendSettlementDecision{}
	}
	if fact.fromPoll {
		if fact.identity != connectorwire.OutboundIdentityUser {
			return SendSettlementDecision{keepAgent: item.handlingAgent, annotate: true}
		}
		if !item.hasSuggestion || item.replaceableReplyDraft || item.isFYIConclusion || item.isLegacyDraft {
			advance := !item.handlingAgent && !item.newerInboundAfterSend && item.waitingOnOwner
			return SendSettlementDecision{
				clearDraft:       true,
				advanceState:     advance,
				synthesizeFollow: true,
				keepAgent:        item.handlingAgent,
				annotate:         true,
			}
		}
		return SendSettlementDecision{
			keepAgent:       item.handlingAgent,
			disarmAutoStart: true,
			annotate:        true,
		}
	}

	// Authoritative monotonic sequence check for send facts.
	if fact.settledSeq <= 0 {
		return SendSettlementDecision{}
	}
	if item.draftSeqKnown {
		if fact.settledSeq <= item.draftSeq {
			return SendSettlementDecision{}
		}
	} else {
		// Legacy draft without a captured DraftSeq: fail closed unless both timestamps are present
		// and the send strictly post-dates the draft.
		if item.draftAt.IsZero() || fact.at.IsZero() || !fact.at.After(item.draftAt) {
			return SendSettlementDecision{}
		}
	}

	// From here on, fact is a newer delivered verified send to this item's scoped target:
	// at minimum it warrants non-blocking in-place annotation.
	annotateOnly := SendSettlementDecision{
		keepAgent: item.handlingAgent,
		annotate:  true,
	}

	// Bot identity and bot_p2p targets never clear drafts or advance state.
	if fact.identity != connectorwire.OutboundIdentityUser ||
		fact.targetKind == connectorwire.TargetKindBotP2P ||
		item.targetKind == connectorwire.TargetKindBotP2P {
		return annotateOnly
	}

	// Never clear user-edited drafts or non-replaceable suggestions (handoff/agent/todo/handback).
	if item.userEditedDraft || !item.hasSuggestion || !item.replaceableReplyDraft {
		return annotateOnly
	}

	explicitLink := fact.inboxItemID != "" && item.itemID != "" && fact.inboxItemID == item.itemID &&
		(fact.suggestionVersion == 0 || item.suggestionVersion == 0 || fact.suggestionVersion == item.suggestionVersion)

	kind := fact.targetKind
	if !kind.Valid() {
		kind = item.targetKind
	}

	attributed := false
	switch kind {
	case connectorwire.TargetKindUserP2P:
		attributed = explicitLink || (item.uniqueActiveDMItem && item.attributableToLast)
	case connectorwire.TargetKindGroup:
		attributed = explicitLink || (fact.replyTo != "" && slices.Contains(item.itemMessageIDs, fact.replyTo))
	default:
		// Unknown or bot_p2p target kinds fail closed.
		return annotateOnly
	}

	if !attributed {
		return annotateOnly
	}

	advance := !item.newerInboundAfterSend && !item.handlingAgent && item.waitingOnOwner
	return SendSettlementDecision{
		clearDraft:       true,
		advanceState:     advance,
		synthesizeFollow: advance,
		keepAgent:        item.handlingAgent,
		annotate:         true,
	}
}
