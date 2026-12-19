package ownercard

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestApprovalKeepsAWatchAutoReplyWithTheOwner(t *testing.T) {
	for _, tc := range []struct {
		name       string
		input      string
		class      proto.DecisionClass
		outward    bool
		owners     bool
		unreadable bool
	}{
		{name: "plain create", input: `{"action":"create","watch":{"title":"Release","on_match":"notify"}}`, class: proto.DecisionDirection},
		{name: "blank ack", input: `{"action":"create","watch":{"title":"Release","ack_text":"  "}}`, class: proto.DecisionDirection},
		{name: "create with ack", input: `{"action":"create","watch":{"title":"Release","ack_text":"Noted."}}`, class: proto.DecisionOutward, outward: true, owners: true},
		{name: "resume with ack", input: `{"action":"resume","watch":{"id":"watch_1","ack_text":"Noted."}}`, class: proto.DecisionOutward, outward: true, owners: true},
		{name: "ack on a direction card", input: `{"action":"create","watch":{"ack_text":"Noted."}}`, class: proto.DecisionDirection, owners: true},
		{name: "outward class without ack", input: `{"action":"create","watch":{"title":"Release"}}`, class: proto.DecisionOutward, owners: true},
		{name: "outward write without ack", input: `{"action":"create","watch":{"title":"Release"}}`, class: proto.DecisionDirection, outward: true, owners: true},
		{name: "repeated top-level key", input: `{"action":"create","watch":{"ack_text":"Noted."},"watch":{}}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "repeated key in watch", input: `{"action":"create","watch":{"ack_text":"Noted.","ACK_TEXT":""}}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "invalid json", input: `{"action":"create","watch":`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "null", input: `null`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "string", input: `"x"`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "array", input: `[]`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "no watch", input: `{"action":"create"}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "null watch", input: `{"action":"create","watch":null}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "string watch", input: `{"action":"create","watch":"x"}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "ack text outside watch", input: `{"action":"create","ack_text":"Got it."}`, class: proto.DecisionDirection, owners: true, unreadable: true},
		{name: "no tool input", input: ` `, class: proto.DecisionDirection},
		{name: "resume without ack", input: `{"action":"resume","watch":{"id":"watch_1","status":"paused","on_match":"wake"}}`, class: proto.DecisionDirection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxPermission, ToolName: "watch_source", ToolInput: json.RawMessage(tc.input), DecisionClass: tc.class, OutwardWrite: tc.outward, Summary: "Create watch \"Release\" on Lark."}
			if got := Approval(ix); (got != "") != tc.owners {
				t.Fatalf("Approval = %q, want the owner's own: %v", got, tc.owners)
			}
			if reason, unreadable := WatchAutoReplyOwnerOnly(ix); unreadable != tc.unreadable || (reason != "") != tc.owners {
				t.Fatalf("WatchAutoReplyOwnerOnly = %q, %v; want owner-only %v, unreadable %v", reason, unreadable, tc.owners, tc.unreadable)
			}
		})
	}
	other := proto.Interaction{Kind: proto.IxPermission, ToolName: "schedule_followup", ToolInput: json.RawMessage(`{"watch":{"ack_text":"Noted."}}`)}
	if got := Approval(other); got != "" {
		t.Fatalf("another tool's card became the owner's own: %q", got)
	}
}
