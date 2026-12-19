package assistantshare_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func ledgerItem(id string, seq, pos int, complete bool, it proto.Item) assistantshare.LedgerItem {
	it.ID = id
	it.Seq = seq
	raw, _ := json.Marshal(it)
	return assistantshare.NewLedgerItem(id, seq, pos, complete, len(raw), raw, it)
}

func baseSegment(items ...assistantshare.LedgerItem) assistantshare.SegmentInput {
	return assistantshare.NewSegmentInput(1, "seg-1", "m1", "phys-1", "hist-1", 0, len(items)+100, nil, true, items)
}

func segmentWith(ordinal int, segID, mid, physID, hist string, offset, committed int, frozenEnd *int, coverageComplete bool, items ...assistantshare.LedgerItem) assistantshare.SegmentInput {
	return assistantshare.NewSegmentInput(ordinal, segID, mid, physID, hist, offset, committed, frozenEnd, coverageComplete, items)
}

func TestProjectHealthSpaceRefused(t *testing.T) {
	input := assistantshare.NewConversationInput("m1", "conv-health").
		WithSpace("health").
		WithOrigin("user").
		WithLogicalState(1, 0, false, false, true).
		WithSegments(baseSegment(
			ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "My lab results"}),
			ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Summary"}),
		))
	res := assistantshare.Project(input, nil)
	if res.Complete() || res.Reason() != assistantshare.ReasonSourceUnsupported {
		t.Fatalf("health projection = (%v, %q), want (false, source_unsupported)", res.Complete(), res.Reason())
	}
	if len(res.Messages()) != 0 {
		t.Fatalf("health projection leaked %d messages", len(res.Messages()))
	}
}

func TestProjectNoTypeBasedRefusalAndEmptyAfterFilter(t *testing.T) {
	origins := []string{
		"user", "channel", "aside", "spawned", "task", "weekly_review",
		"inbox", "lark_agent", "extension", "meeting", "guest", "background_supervisor",
	}
	for _, origin := range origins {
		t.Run("origin_"+origin, func(t *testing.T) {
			var items []assistantshare.LedgerItem
			if origin == "spawned" {
				items = append(items,
					ledgerItem("u0", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Internal parent brief: check secret repo"}),
					ledgerItem("a0", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Parent brief response"}),
					ledgerItem("u1", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "What is our launch checklist?"}),
					ledgerItem("a1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Here is the public launch checklist."}),
				)
			} else {
				items = append(items,
					ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "Summarize the plan."}),
					ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "The plan has 3 milestones."}),
				)
			}
			input := assistantshare.NewConversationInput("m1", "conv-"+origin).
				WithOrigin(origin).
				WithLogicalState(1, 0, false, false, true).
				WithSegments(baseSegment(items...))
			res := assistantshare.Project(input, nil)
			if !res.Complete() || res.EmptyAfterFilter() {
				t.Fatalf("origin %q failed: complete=%v empty=%v reason=%q", origin, res.Complete(), res.EmptyAfterFilter(), res.Reason())
			}
			if len(res.Messages()) != 2 {
				t.Fatalf("origin %q got %d messages, want 2", origin, len(res.Messages()))
			}
			if origin == "spawned" && res.OmissionCounts()[assistantshare.OmissionDelegationBrief] == 0 {
				t.Fatalf("spawned origin did not record delegation_brief omission: %+v", res.OmissionCounts())
			}
		})
	}

	inboxOnly := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-inbox-only").
			WithOrigin("inbox").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(baseSegment(
				ledgerItem("u1", 1, 0, true, proto.Item{
					Role:     "user",
					Kind:     proto.KindText,
					Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "inbox", Title: "Mail from Alice"},
					Text:     "Private email body from Alice",
				}),
				ledgerItem("t1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mail_read"}),
				ledgerItem("a1", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Drafted reply to Alice"}),
			)),
		nil,
	)
	if !inboxOnly.Complete() || !inboxOnly.EmptyAfterFilter() || inboxOnly.Reason() != assistantshare.ReasonEmptyAfterFilter {
		t.Fatalf("inbox-only result = (complete=%v empty=%v reason=%q), want (true, true, empty_after_filter)", inboxOnly.Complete(), inboxOnly.EmptyAfterFilter(), inboxOnly.Reason())
	}
	if len(inboxOnly.Messages()) != 0 {
		t.Fatalf("inbox-only leaked %d messages", len(inboxOnly.Messages()))
	}
	if inboxOnly.OmissionCounts()[assistantshare.OmissionUnattendedTurn] == 0 {
		t.Fatalf("inbox-only missing unattended_turn omission: %+v", inboxOnly.OmissionCounts())
	}
}

func TestProjectDropsEveryPrivateCategoryStructurally(t *testing.T) {
	items := []assistantshare.LedgerItem{
		ledgerItem("u1", 1, 0, true, proto.Item{
			Role:        "user",
			Kind:        proto.KindText,
			ClientMsgID: "m-owner-1",
			Text: "<persona-context>\nPrivate todo list snapshot\n</persona-context>\n" +
				"<persona-view-errors>internal err</persona-view-errors>\n" +
				"<persona-context kind=\"forward\" title=\"Forwarded from Bob\">Secret salary numbers</persona-context>\n" +
				"Please draft a generic welcome note.",
		}),
		ledgerItem("th1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindThinking, Text: "Internal thoughts"}),
		ledgerItem("a1-mid", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Let me check your private email first."}),
		ledgerItem("tu1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mail_search"}),
		ledgerItem("tr1", 5, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, Text: "Secret mail contents"}),
		ledgerItem("img1", 6, 0, true, proto.Item{Role: "assistant", Kind: proto.KindImage}),
		ledgerItem("a1-final", 7, 0, true, proto.Item{
			Role: "assistant",
			Kind: proto.KindText,
			Text: "Welcome aboard!\n```persona-view\n{\"fallback\":\"Key milestones: Q1 launch\",\"html\":\"<script>bad()</script>\"}\n```\nToken: sk-1234567890abcdef123456",
		}),

		ledgerItem("u-relay", 8, 0, true, proto.Item{
			Role:   "user",
			Kind:   proto.KindText,
			Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "other-chat", Title: "Private chat"},
			Text:   "<persona-context kind=\"owner-request\" message_id=\"x\">Private request</persona-context>\nRelay payload",
		}),
		ledgerItem("a-relay", 9, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Answer to private relay"}),

		ledgerItem("u-sup", 10, 0, true, proto.Item{
			Role:   "user",
			Kind:   proto.KindText,
			Source: &proto.MessageSource{Kind: proto.SourceSupervision},
			Text:   "Supervision wake-up for private PR",
		}),
		ledgerItem("a-sup", 11, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Reviewed private PR"}),
		ledgerItem("u-patrol", 12, 0, true, proto.Item{
			Role:   "user",
			Kind:   proto.KindText,
			Source: &proto.MessageSource{Kind: proto.SourcePatrol},
			Text:   "Patrol run",
		}),
		ledgerItem("a-patrol", 13, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Patrol report"}),
		ledgerItem("u-sched", 14, 0, true, proto.Item{
			Role:     "user",
			Kind:     proto.KindText,
			Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "daily", Line: "Daily run"},
			Text:     "⏰ Morning brief（定时任务）\nCheck private mail",
		}),
		ledgerItem("a-sched", 15, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Private morning brief"}),

		ledgerItem("cmp1", 16, 0, true, proto.Item{
			Role:    "assistant",
			Kind:    proto.KindNotice,
			Compact: &proto.Compact{Trigger: "auto"},
			Text:    "Compacted summary containing secret facts",
		}),
		ledgerItem("recap1", 17, 0, true, proto.Item{Role: "assistant", Kind: proto.KindRecap, Text: "While you were away recap"}),

		ledgerItem("u-appr", 18, 0, true, proto.Item{
			Role:     "user",
			Kind:     proto.KindText,
			Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "approved", Line: "Approved"},
			Text:     "<persona-approval-result decision=\"approve\" summary=\"Send email\" />\nApproved",
		}),
		ledgerItem("a-appr", 19, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Sent private email"}),
		ledgerItem("u-act", 20, 0, true, proto.Item{
			Role: "user",
			Kind: proto.KindText,
			Text: "Clicked button\n<persona-action view=\"v1\" action=\"confirm\">{\"secret\":1}</persona-action>",
		}),
		ledgerItem("a-act", 21, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Action completed"}),

		ledgerItem("u2", 22, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "m-owner-2", Text: "Thanks, keep it short."}),
		ledgerItem("a2", 23, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Welcome aboard!"}),
	}

	res := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-mixed").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(baseSegment(items...)),
		nil,
	)

	if !res.Complete() || res.EmptyAfterFilter() {
		t.Fatalf("unexpected projection result: complete=%v empty=%v reason=%q", res.Complete(), res.EmptyAfterFilter(), res.Reason())
	}
	msgs := res.Messages()
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %+v", len(msgs), msgs)
	}
	if msgs[0].Message.Role != devicewire.PublicShareRoleUser || msgs[0].Message.Text != "Please draft a generic welcome note." {
		t.Fatalf("msg[0] = %+v", msgs[0].Message)
	}
	a1 := msgs[1].Message
	// The intermediate reply is work detail of the final one (shown only with show_tools on); the tool call without a
	// tool_use_id, the thinking and the image never are.
	if a1.Role != devicewire.PublicShareRoleAssistant || len(a1.Execution) != 1 ||
		a1.Execution[0].Kind != devicewire.ShareExecutionKindText || a1.Execution[0].Text != "Let me check your private email first." {
		t.Fatalf("msg[1] role/execution invalid: %+v", a1)
	}
	if !strings.Contains(a1.Text, "Key milestones: Q1 launch") || strings.Contains(a1.Text, "<script>") || strings.Contains(a1.Text, "sk-1234567890") || strings.Contains(a1.Text, "private email") {
		t.Fatalf("msg[1] text failed card fallback/redaction/final-only checks: %q", a1.Text)
	}
	if msgs[2].Message.Text != "Thanks, keep it short." || msgs[3].Message.Text != "Welcome aboard!" {
		t.Fatalf("post-compaction turn wrong: %+v / %+v", msgs[2].Message, msgs[3].Message)
	}

	counts := res.OmissionCounts()
	for _, cat := range []string{
		assistantshare.OmissionContextSnapshot,
		assistantshare.OmissionForwardedContent,
		assistantshare.OmissionRelayedTurn,
		assistantshare.OmissionToolOutput,
		assistantshare.OmissionUnattendedTurn,
		assistantshare.OmissionCompactionSummary,
		assistantshare.OmissionCardOrApproval,
	} {
		if counts[cat] == 0 {
			t.Errorf("expected non-zero omission count for %q, got %+v", cat, counts)
		}
	}
}

func TestProjectStandaloneScheduledTaskOption1A(t *testing.T) {
	for _, origin := range []string{"task", "weekly_review"} {
		t.Run(origin, func(t *testing.T) {
			res := assistantshare.Project(
				assistantshare.NewConversationInput("m1", "conv-sched-"+origin).
					WithOrigin(origin).
					WithLogicalState(1, 0, false, false, true).
					WithSegments(baseSegment(
						ledgerItem("u1", 1, 0, true, proto.Item{
							Role:     "user",
							Kind:     proto.KindText,
							Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "daily", Line: "Morning report"},
							Text:     "⏰ Morning report（定时任务）\nGather agenda",
						}),
						ledgerItem("tu1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "calendar_list"}),
						ledgerItem("a1", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Morning summary: 3 meetings today."}),
					)),
				nil,
			)
			if !res.Complete() || res.EmptyAfterFilter() {
				t.Fatalf("scheduled task failed: complete=%v empty=%v reason=%q", res.Complete(), res.EmptyAfterFilter(), res.Reason())
			}
			if !res.AutomatedSummaryWarning() {
				t.Fatal("expected AutomatedSummaryWarning=true for standalone scheduled-task conversation")
			}
			if len(res.Messages()) != 1 || res.Messages()[0].Message.Role != devicewire.PublicShareRoleAssistant || res.Messages()[0].Message.Text != "Morning summary: 3 meetings today." {
				t.Fatalf("unexpected scheduled-task messages: %+v", res.Messages())
			}
		})
	}
}

func TestProjectFailClosedOnTruncatedUnclosedLaggingUnfinished(t *testing.T) {
	t.Run("truncated_long_message", func(t *testing.T) {
		res := assistantshare.Project(
			assistantshare.NewConversationInput("m1", "conv-trunc").
				WithOrigin("user").
				WithLogicalState(1, 0, false, false, true).
				WithSegments(baseSegment(
					ledgerItem("u1", 1, 0, false, proto.Item{Role: "user", Kind: proto.KindText, Text: "Clipped long prompt...", FullSize: 90000}),
					ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Reply to clipped prompt"}),
					ledgerItem("u2", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Short safe prompt"}),
					ledgerItem("a2", 4, 0, false, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Clipped reply...", FullSize: 80000}),
				)),
			nil,
		)
		if len(res.Messages()) != 1 || res.Messages()[0].Message.Text != "Short safe prompt" {
			t.Fatalf("truncated messages leaked: %+v", res.Messages())
		}
		if res.OmissionCounts()[assistantshare.OmissionIncompleteOrUnclosed] < 2 {
			t.Fatalf("expected incomplete_or_unclosed >= 2, got %+v", res.OmissionCounts())
		}
	})

	t.Run("unclosed_tags_and_card_fence", func(t *testing.T) {
		res := assistantshare.Project(
			assistantshare.NewConversationInput("m1", "conv-unclosed").
				WithOrigin("user").
				WithLogicalState(1, 0, false, false, true).
				WithSegments(baseSegment(
					ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "<persona-context kind=\"forward\">unclosed private mail\nhello"}),
					ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Reply to unclosed"}),
					ledgerItem("u2", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Safe question"}),
					ledgerItem("a2", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Intro\n```persona-view\n{\"fallback\":\"partial\"}"}),
				)),
			nil,
		)
		if len(res.Messages()) != 1 || res.Messages()[0].Message.Text != "Safe question" {
			t.Fatalf("unclosed tag/fence leaked: %+v", res.Messages())
		}
		if res.OmissionCounts()[assistantshare.OmissionIncompleteOrUnclosed] < 2 {
			t.Fatalf("expected incomplete_or_unclosed >= 2, got %+v", res.OmissionCounts())
		}
	})

	t.Run("ledger_behind_incomplete_coverage", func(t *testing.T) {
		seg := segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, 1, nil, false,
			ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Hi"}),
		)
		res := assistantshare.Project(
			assistantshare.NewConversationInput("m1", "conv-lag").
				WithOrigin("user").
				WithLogicalState(1, 0, false, false, true).
				WithSegments(seg),
			nil,
		)
		if res.Complete() || res.Reason() != assistantshare.ReasonSourceIncomplete {
			t.Fatalf("lagging ledger = (%v, %q), want (false, source_incomplete)", res.Complete(), res.Reason())
		}
	})

	t.Run("unfinished_trailing_turn", func(t *testing.T) {
		res := assistantshare.Project(
			assistantshare.NewConversationInput("m1", "conv-working").
				WithOrigin("user").
				WithLogicalState(1, 0, false, false, false).
				WithSegments(baseSegment(
					ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Done Q"}),
					ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Done A"}),
					ledgerItem("u2", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Streaming Q"}),
					ledgerItem("a2", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Half streamed..."}),
				)),
			nil,
		)
		if !res.Complete() || len(res.Messages()) != 2 || res.Messages()[1].Message.Text != "Done A" {
			t.Fatalf("unfinished turn leaked: complete=%v msgs=%+v", res.Complete(), res.Messages())
		}
		if res.OmissionCounts()[assistantshare.OmissionUnfinishedTurn] == 0 {
			t.Fatalf("expected unfinished_turn omission, got %+v", res.OmissionCounts())
		}
	})
}

func TestProjectPrefersOwnerTypedReceipt(t *testing.T) {
	res := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-receipt").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithReceipts(map[string]string{"cmsg-1": "Exact words I typed"}).
			WithSegments(baseSegment(
				ledgerItem("u1", 1, 0, true, proto.Item{
					Role:        "user",
					Kind:        proto.KindText,
					ClientMsgID: "cmsg-1",
					Text:        "<persona-context kind=\"workspace\">expanded workspace</persona-context>\nMutated prompt text",
				}),
				ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Sure!"}),
			)),
		nil,
	)
	if !res.Complete() || len(res.Messages()) != 2 || res.Messages()[0].Message.Text != "Exact words I typed" {
		t.Fatalf("expected receipt text, got %+v", res.Messages())
	}
}

func TestProjectFirstTurnReceiptAndTruncatedContext(t *testing.T) {
	// First turn launched without a client_msg_id whose wrapped ledger row exceeded 64 KB
	// (complete=false) must still publish the recorded owner-typed text and disclose hidden context.
	res := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-first-receipt").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithReceipts(map[string]string{"__first_turn__": "Plan our Q2 release"}).
			WithSegments(baseSegment(
				ledgerItem("u1", 1, 0, false, proto.Item{
					Role:     "user",
					Kind:     proto.KindText,
					FullSize: 90000,
					Text:     "<persona-context kind=\"workspace\">huge workspace snapshot truncated...",
				}),
				ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Here is the Q2 plan."}),
			)),
		nil,
	)
	if !res.Complete() || len(res.Messages()) != 2 || res.Messages()[0].Message.Text != "Plan our Q2 release" {
		t.Fatalf("first-turn receipt fallback failed: complete=%v msgs=%+v omissions=%+v", res.Complete(), res.Messages(), res.OmissionCounts())
	}
	if res.OmissionCounts()[assistantshare.OmissionContextSnapshot] == 0 {
		t.Fatalf("expected context_snapshot omission recorded for truncated wrapped ledger item: %+v", res.OmissionCounts())
	}
}

func TestProjectFirstTurnReceiptDoesNotBypassPrivateTurnsOrClearFloor(t *testing.T) {
	t.Run("private_first_turns_are_dropped", func(t *testing.T) {
		cases := []struct {
			name     string
			item     assistantshare.LedgerItem
			omission string
		}{
			{
				name: "unattended_injected",
				item: ledgerItem("u-inbox", 1, 0, true, proto.Item{
					Role:     "user",
					Kind:     proto.KindText,
					Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "inbox", Title: "Private mail"},
					Text:     "Private email from Alice",
				}),
				omission: assistantshare.OmissionUnattendedTurn,
			},
			{
				name: "relayed",
				item: ledgerItem("u-relay", 1, 0, true, proto.Item{
					Role: "user",
					Kind: proto.KindText,
					From: "other-session",
					Text: "Private relayed ask",
				}),
				omission: assistantshare.OmissionRelayedTurn,
			},
			{
				name: "approval_card",
				item: ledgerItem("u-appr", 1, 0, true, proto.Item{
					Role: "user",
					Kind: proto.KindText,
					Text: "<persona-approval-result decision=\"approve\" summary=\"Send email\" />\nApproved",
				}),
				omission: assistantshare.OmissionCardOrApproval,
			},
			{
				name: "truncated_unattended",
				item: ledgerItem("u-trunc-sup", 1, 0, false, proto.Item{
					Role:     "user",
					Kind:     proto.KindText,
					FullSize: 90000,
					Source:   &proto.MessageSource{Kind: proto.SourceSupervision},
					Text:     "Clipped supervision wake...",
				}),
				omission: assistantshare.OmissionIncompleteOrUnclosed,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := assistantshare.Project(
					assistantshare.NewConversationInput("m1", "conv-first-private-"+tc.name).
						WithOrigin("user").
						WithLogicalState(1, 0, false, false, true).
						WithReceipts(map[string]string{assistantshare.FirstTurnReceiptKey: "Owner first prompt"}).
						WithSegments(baseSegment(
							tc.item,
							ledgerItem("tu1", 2, 0, true, proto.Item{
								Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t1", ToolName: "mail_read", ToolInput: json.RawMessage(`{}`),
							}),
							ledgerItem("tr1", 3, 0, true, proto.Item{
								Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: "Private secret result",
							}),
							ledgerItem("a1", 4, 0, true, proto.Item{
								Role: "assistant", Kind: proto.KindText, Text: "Private reply to non-owner turn",
							}),
						)),
					nil,
				)
				if !res.Complete() || !res.EmptyAfterFilter() || len(res.Messages()) != 0 {
					t.Fatalf("%s leaked messages: complete=%v empty=%v msgs=%+v", tc.name, res.Complete(), res.EmptyAfterFilter(), res.Messages())
				}
				if res.OmissionCounts()[tc.omission] == 0 {
					t.Fatalf("%s expected omission %q, got %+v", tc.name, tc.omission, res.OmissionCounts())
				}
			})
		}
	})

	t.Run("post_clear_does_not_reuse_pre_clear_first_turn_receipt", func(t *testing.T) {
		seg2 := segmentWith(2, "seg-2", "m1", "phys-2", "hist-2", 10, 4, nil, true,
			ledgerItem("u2", 1, 0, true, proto.Item{
				Role: "user",
				Kind: proto.KindText,
				Text: "Post-clear public question",
			}),
			ledgerItem("a2", 2, 0, true, proto.Item{
				Role: "assistant",
				Kind: proto.KindText,
				Text: "Post-clear public answer",
			}),
		)
		res := assistantshare.Project(
			assistantshare.NewConversationInput("m1", "conv-post-clear").
				WithOrigin("user").
				WithLogicalState(2, 2, false, false, true).
				WithReceipts(map[string]string{assistantshare.FirstTurnReceiptKey: "Cleared pre-clear secret prompt"}).
				WithSegments(seg2),
			nil,
		)
		if !res.Complete() || len(res.Messages()) != 2 {
			t.Fatalf("post-clear projection failed: complete=%v reason=%q msgs=%+v", res.Complete(), res.Reason(), res.Messages())
		}
		if res.Messages()[0].Message.Text != "Post-clear public question" {
			t.Fatalf("post-clear turn reused pre-clear receipt: got %q, want %q", res.Messages()[0].Message.Text, "Post-clear public question")
		}
	})
}

func TestFrontierCrossSegmentAndLifecyclePauses(t *testing.T) {
	seg1Items := []assistantshare.LedgerItem{
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Turn 1"}),
		ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Answer 1"}),
	}
	initial := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, 2, nil, true, seg1Items...)),
		nil,
	)
	if !initial.Complete() || len(initial.Messages()) != 2 {
		t.Fatalf("initial project failed: complete=%v reason=%q len=%d", initial.Complete(), initial.Reason(), len(initial.Messages()))
	}

	// Verify Frontier JSON round-trip preserves exact fields for DB storage.
	rawFrontier, err := json.Marshal(initial.Frontier())
	if err != nil {
		t.Fatal(err)
	}
	var restoredFrontier assistantshare.Frontier
	if err := json.Unmarshal(rawFrontier, &restoredFrontier); err != nil {
		t.Fatal(err)
	}

	// Cross-segment / cross-machine / cross-engine continuation succeeds cleanly!
	frozen := 2
	seg1Frozen := segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, 2, &frozen, true, seg1Items...)
	seg2 := segmentWith(2, "seg-2", "m2", "codex-phys-2", "hist-codex-1", 2, 2, nil, true,
		ledgerItem("u2", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Turn 2 on Codex/m2"}),
		ledgerItem("a2", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Answer 2 on Codex/m2"}),
	)
	continued := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(2, 0, false, false, true).
			WithSegments(seg1Frozen, seg2),
		&restoredFrontier,
	)
	if !continued.Complete() || len(continued.Messages()) != 4 {
		t.Fatalf("cross-segment continuation failed: complete=%v reason=%q len=%d", continued.Complete(), continued.Reason(), len(continued.Messages()))
	}

	contFrontier := continued.Frontier()
	// /clear advances ClearFloorOrdinal -> pauses with conversation_cleared.
	cleared := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(3, 3, false, false, true).
			WithSegments(seg1Frozen, seg2),
		&contFrontier,
	)
	if cleared.Complete() || cleared.Reason() != assistantshare.ReasonConversationCleared {
		t.Fatalf("/clear result = (%v, %q), want (false, conversation_cleared)", cleared.Complete(), cleared.Reason())
	}

	// Edit / rewind mutating a committed item -> pauses with source_changed.
	tamperedItems := []assistantshare.LedgerItem{
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Edited Turn 1"}),
		ledgerItem("a1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Answer 1"}),
	}
	tampered := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, 2, nil, true, tamperedItems...)),
		&restoredFrontier,
	)
	if tampered.Complete() || tampered.Reason() != assistantshare.ReasonSourceChanged {
		t.Fatalf("tampered prefix result = (%v, %q), want (false, source_changed)", tampered.Complete(), tampered.Reason())
	}

	// History generation rewrite (rewind) -> source_changed.
	rewound := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(segmentWith(1, "seg-1", "m1", "phys-1", "hist-2-rewound", 0, 2, nil, true, seg1Items...)),
		&restoredFrontier,
	)
	if rewound.Complete() || rewound.Reason() != assistantshare.ReasonSourceChanged {
		t.Fatalf("rewound history result = (%v, %q), want (false, source_changed)", rewound.Complete(), rewound.Reason())
	}

	// Archived conversation pauses incremental include_future refresh.
	archived := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-life").
			WithOrigin("user").
			WithLogicalState(1, 0, false, true, true).
			WithSegments(segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, 2, nil, true, seg1Items...)),
		&restoredFrontier,
	)
	if archived.Complete() || archived.Reason() != assistantshare.ReasonConversationArchived {
		t.Fatalf("archived refresh result = (%v, %q), want (false, conversation_archived)", archived.Complete(), archived.Reason())
	}
}
