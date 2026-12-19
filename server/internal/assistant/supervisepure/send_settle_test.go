package supervisepure

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

func TestSendSettlesItemD1Matrix(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	tBefore := t0.Add(-2 * time.Minute)

	baseItem := func() InboxSettlementView {
		return NewInboxSettlementView(
			"item_1", true, connectorwire.TargetKindGroup,
			true, "reply", 2, true, false, false, false,
			10, true, false, true, false, false, true,
			[]string{"om_100", "om_101"},
		).WithDraftAt(t0)
	}
	baseFact := func() SendFactView {
		return NewSendFactView(
			true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup,
			11, t1, "om_101", "", 0, false,
		)
	}

	cases := []struct {
		name             string
		fact             func() SendFactView
		item             func() InboxSettlementView
		wantClearDraft   bool
		wantAdvanceState bool
		wantAnnotate     bool
		wantKeepAgent    bool
		wantDisarm       bool
		wantSynthFollow  bool
	}{
		{
			name:             "group reply_to in item message set clears and advances",
			fact:             baseFact,
			item:             baseItem,
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "group root message without reply_to or linkage annotates only",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "", "", 0, false)
			},
			item:           baseItem,
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "group reply_to unrelated message annotates only",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "om_other", "", 0, false)
			},
			item:           baseItem,
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "group explicit inboxItemID and matching version clears even without reply_to",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "", "item_1", 2, false)
			},
			item:             baseItem,
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "group explicit inboxItemID with zero suggestionVersion clears",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "", "item_1", 0, false)
			},
			item:             baseItem,
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "group explicit inboxItemID with mismatched version annotates only",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "", "item_1", 1, false)
			},
			item:           baseItem,
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "user_p2p unique active DM attributable to Last clears and advances",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindUserP2P, 11, t1, "", "", 0, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"dm_1", true, connectorwire.TargetKindUserP2P,
					true, "reply", 1, true, false, false, false,
					10, true, false, true, false, true, true, []string{"om_dm"},
				)
			},
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "user_p2p multiple active DM items annotates only",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindUserP2P, 11, t1, "", "", 0, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"dm_1", true, connectorwire.TargetKindUserP2P,
					true, "reply", 1, true, false, false, false,
					10, true, false, true, false, false, true, []string{"om_dm"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "user_p2p not attributable to Last annotates only",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindUserP2P, 11, t1, "", "", 0, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"dm_1", true, connectorwire.TargetKindUserP2P,
					true, "reply", 1, true, false, false, false,
					10, true, false, true, false, true, false, []string{"om_dm"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "bot identity never clears or advances",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityBot, true, connectorwire.TargetKindGroup, 11, t1, "om_101", "item_1", 2, false)
			},
			item:           baseItem,
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "bot_p2p target kind never clears or advances",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindBotP2P, 11, t1, "om_101", "item_1", 2, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"bot_1", true, connectorwire.TargetKindBotP2P,
					true, "reply", 2, true, false, false, false,
					10, true, false, true, false, true, true, []string{"om_101"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "user edited draft never clears or advances",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, true, false, false,
					10, true, false, true, false, false, true, []string{"om_100", "om_101"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "non-replaceable suggestion (handoff/agent/todo/handback) never clears or advances",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "handoff", 2, false, false, false, false,
					10, true, false, true, false, false, true, []string{"om_100", "om_101"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
		},
		{
			name: "clear draft decoupled from advance state when newer inbound arrived after send",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					10, true, false, true, true, false, true, []string{"om_100", "om_101"},
				)
			},
			wantClearDraft:   true,
			wantAdvanceState: false,
			wantAnnotate:     true,
		},
		{
			name: "clear draft decoupled from advance state when handlingAgent is active",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					10, true, true, false, false, false, true, []string{"om_100", "om_101"},
				)
			},
			wantClearDraft:   true,
			wantAdvanceState: false,
			wantAnnotate:     true,
			wantKeepAgent:    true,
		},
		{
			name: "clear draft decoupled from advance state when not waitingOnOwner",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					10, true, false, false, false, false, true, []string{"om_100", "om_101"},
				)
			},
			wantClearDraft:   true,
			wantAdvanceState: false,
			wantAnnotate:     true,
		},
		{
			name: "settledSeq <= draftSeq returns zero decision",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 10, t1, "om_101", "item_1", 2, false)
			},
			item: baseItem,
		},
		{
			name: "legacy draftSeqKnown==false uses draftAt recency fallback rejecting older send",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 5, tBefore, "om_101", "item_1", 2, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					0, false, false, true, false, false, true, []string{"om_101"},
				).WithDraftAt(t0)
			},
		},
		{
			name: "legacy draftSeqKnown==false fails closed when timestamps are zero",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 5, time.Time{}, "om_101", "item_1", 2, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					0, false, false, true, false, false, true, []string{"om_101"},
				)
			},
		},
		{
			name: "legacy draftSeqKnown==false allows newer send after draftAt",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 5, t1, "om_101", "item_1", 2, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					0, false, false, true, false, false, true, []string{"om_101"},
				).WithDraftAt(t0)
			},
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "empty-DB draftSeq==0 with draftSeqKnown==true trusts settledSeq>0 even if fact.At predates draftAt",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 1, tBefore, "om_101", "item_1", 2, false)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					0, true, false, true, false, false, true, []string{"om_101"},
				).WithDraftAt(t0)
			},
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "cross-targetKind mismatch returns zero decision",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindUserP2P, 11, t1, "om_101", "item_1", 2, false)
			},
			item: baseItem,
		},
		{
			name: "undelivered or unverified or closed returns zero decision",
			fact: func() SendFactView {
				return NewSendFactView(false, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 11, t1, "om_101", "item_1", 2, false)
			},
			item: baseItem,
		},
		{
			name: "unverified target returns zero decision",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, false, connectorwire.TargetKindGroup, 11, t1, "om_101", "item_1", 2, false)
			},
			item: baseItem,
		},
		{
			name: "closed item returns zero decision",
			fact: baseFact,
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", false, connectorwire.TargetKindGroup,
					true, "reply", 2, true, false, false, false,
					10, true, false, true, false, false, true, []string{"om_101"},
				)
			},
		},
		{
			name: "poll path clears replaceable reply draft and advances",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 0, t1, "", "", 0, true)
			},
			item:             baseItem,
			wantClearDraft:   true,
			wantAdvanceState: true,
			wantAnnotate:     true,
			wantSynthFollow:  true,
		},
		{
			name: "poll path non-replaceable suggestion disarms auto-start instead of clearing",
			fact: func() SendFactView {
				return NewSendFactView(true, connectorwire.OutboundIdentityUser, true, connectorwire.TargetKindGroup, 0, t1, "", "", 0, true)
			},
			item: func() InboxSettlementView {
				return NewInboxSettlementView(
					"item_1", true, connectorwire.TargetKindGroup,
					true, "agent", 2, false, false, false, false,
					10, true, true, false, false, false, true, []string{"om_101"},
				)
			},
			wantClearDraft: false,
			wantAnnotate:   true,
			wantKeepAgent:  true,
			wantDisarm:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SendSettlesItem(tc.fact(), tc.item())
			if got.ClearDraft() != tc.wantClearDraft ||
				got.AdvanceState() != tc.wantAdvanceState ||
				got.Annotate() != tc.wantAnnotate ||
				got.KeepAgent() != tc.wantKeepAgent ||
				got.DisarmAutoStart() != tc.wantDisarm ||
				got.SynthesizeFollow() != tc.wantSynthFollow {
				t.Fatalf("got {clear=%v advance=%v annotate=%v keepAgent=%v disarm=%v follow=%v}, want {clear=%v advance=%v annotate=%v keepAgent=%v disarm=%v follow=%v}",
					got.ClearDraft(), got.AdvanceState(), got.Annotate(), got.KeepAgent(), got.DisarmAutoStart(), got.SynthesizeFollow(),
					tc.wantClearDraft, tc.wantAdvanceState, tc.wantAnnotate, tc.wantKeepAgent, tc.wantDisarm, tc.wantSynthFollow)
			}
		})
	}
}
