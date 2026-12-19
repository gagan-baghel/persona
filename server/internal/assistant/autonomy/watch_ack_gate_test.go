package autonomy

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestWatchSourceCardWithAckTextIsTheOwnersOwn(t *testing.T) {
	trustedMain := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").WithRoles(true, false, false, false))
	noPrivacy := func() bool { return false }
	noRisk := func(string) string { return "" }
	for _, tc := range []struct {
		name     string
		input    string
		class    proto.DecisionClass
		outward  bool
		reason   string
		allowing bool
	}{
		{name: "create without ack", input: `{"action":"create","watch":{"title":"Release alert","on_match":"notify"}}`, class: proto.DecisionDirection, allowing: true},
		{name: "create with empty ack", input: `{"action":"create","watch":{"title":"Release alert","ack_text":"  "}}`, class: proto.DecisionDirection, allowing: true},
		{name: "no tool input", input: ``, class: proto.DecisionDirection, allowing: true},
		{name: "create with ack", input: `{"action":"create","watch":{"title":"Release alert","ack_text":"Got it."}}`, class: proto.DecisionOutward, outward: true, reason: "watch_auto_reply_owner_only"},
		{name: "resume with ack", input: `{"action":"resume","watch":{"id":"watch_1","status":"paused","ack_text":"On it."}}`, class: proto.DecisionOutward, outward: true, reason: "watch_auto_reply_owner_only"},
		{name: "ack on a direction card", input: `{"action":"create","watch":{"ack_text":"On it."}}`, class: proto.DecisionDirection, reason: "watch_auto_reply_owner_only"},
		{name: "outward class without ack", input: `{"action":"create","watch":{"title":"Release alert"}}`, class: proto.DecisionOutward, reason: "watch_auto_reply_owner_only"},
		{name: "outward write without ack", input: `{"action":"create","watch":{"title":"Release alert"}}`, class: proto.DecisionDirection, outward: true, reason: "watch_auto_reply_owner_only"},
		{name: "repeated top-level key", input: `{"action":"create","watch":{"ack_text":"On it."},"watch":{}}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "repeated key in watch", input: `{"action":"create","watch":{"ack_text":"On it.","Ack_Text":""}}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "invalid json", input: `{"action":"create","watch":`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "watch is not an object", input: `{"action":"create","watch":"ack_text"}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "null", input: `null`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "string", input: `"x"`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "array", input: `[]`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "no watch", input: `{"action":"create"}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "null watch", input: `{"action":"create","watch":null}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "string watch", input: `{"action":"create","watch":"x"}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "ack text outside watch", input: `{"action":"create","ack_text":"Got it."}`, class: proto.DecisionDirection, reason: "unparseable_watch_payload"},
		{name: "resume without ack", input: `{"action":"resume","watch":{"id":"watch_1","status":"paused","on_match":"wake"}}`, class: proto.DecisionDirection, allowing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxPermission, ToolName: "watch_source", ToolInput: json.RawMessage(tc.input), DecisionClass: tc.class, OutwardWrite: tc.outward}
			dec := EvaluatePreparedCard(trustedMain, ix, noPrivacy, noRisk)
			if dec.Allowed() != tc.allowing {
				t.Fatalf("allowed %v (%s), want %v", dec.Allowed(), dec.Reason(), tc.allowing)
			}
			if tc.allowing && dec.ActionKind() != assistantwire.AutonomousActionWatchSource {
				t.Fatalf("kind %q", dec.ActionKind())
			}
			if !tc.allowing && dec.Reason() != tc.reason {
				t.Fatalf("reason %q, want %q", dec.Reason(), tc.reason)
			}
		})
	}
}
