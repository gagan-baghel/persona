package clientop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestClientOpState(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		status int
		body   string
		state  string
	}{
		{"message", 400, `{"error":"invalid"}`, "failed"},
		{"message", 409, `{"code":"input_draft","delivered":"none"}`, "failed"},
		{"message", 502, `{"delivered":"unknown"}`, "unknown"},
		{"message", 409, `{"delivered":"unknown"}`, "unknown"},
		{"message", 503, `{}`, "unknown"},
		{"message", 404, `{}`, "unknown"},
		{"message", 410, `{"delivered":"none"}`, "unknown"},
		{Group, 404, `{"delivered":"unknown"}`, "unknown"},
		{Group, 410, `{"delivered":"yes"}`, "unknown"},
	} {
		if got := State(tc.kind, tc.status, []byte(tc.body)); got != tc.state {
			t.Errorf("%s state(%d, %s) = %s, want %s", tc.kind, tc.status, tc.body, got, tc.state)
		}
	}
}

// What a resolve's digest covers: the answer as proto.Resolution reads it (field names in any case), values by their
// key; one fixed thing for a body that is not one; any other kind of operation as it was sent.
func TestOpDigestParams(t *testing.T) {
	const receiptPassword = "sample-user-value"
	digest := func(kind, body string) string {
		b, _ := json.Marshal(digestParams(kind, []byte(body), normalizedParams([]byte(body))))
		return string(b)
	}
	lower := digest("resolve", `{"allow":true,"values":{"password":"`+receiptPassword+`"}}`)
	if upper := digest("resolve", `{"Allow":true,"Values":{"password":"another-SECRET-pw"}}`); upper != lower {
		t.Fatalf("Values: %s, values: %s", upper, lower)
	}
	if strings.Contains(lower, receiptPassword) || !strings.Contains(lower, `"values":{"password":"password"}`) {
		t.Fatalf("resolve digest covers %s", lower)
	}
	bad1, bad2 := digest("resolve", `{"values":{"password":"`+receiptPassword+`"`), digest("resolve", `not json `+receiptPassword)
	if bad1 != bad2 || strings.Contains(bad1, receiptPassword) {
		t.Fatalf("invalid bodies: %s / %s, want one fixed digest", bad1, bad2)
	}
	if got := digest("message", `{"text":"hi"}`); got != `{"text":"hi"}` {
		t.Fatalf("message params changed: %s", got)
	}
}

func TestClientOpMayStillFinish(t *testing.T) {
	now := time.Now()
	recent, old := now.Add(-time.Second), now.Add(-LateFinish-time.Second)
	for _, tc := range []struct {
		name    string
		receipt db.ClientOp
		want    bool
	}{
		{"recovered recently", db.ClientOp{State: "unknown", RecoveredAt: &recent}, true},
		{"recovered long ago", db.ClientOp{State: "unknown", RecoveredAt: &old}, false},
		{"unknown by its executor", db.ClientOp{State: "unknown"}, false},
		{"unknown with a result", db.ClientOp{State: "unknown", Result: json.RawMessage(`{}`), RecoveredAt: &recent}, false},
		{"done", db.ClientOp{State: "done", RecoveredAt: &recent}, false},
	} {
		if got := MayStillFinish(&tc.receipt, now); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPrepareClientMessageID(t *testing.T) {
	for _, tc := range []struct{ kind, raw, want string }{
		{"message", "", "op"},
		{"message", "{\"client_msg_id\":\"old\"}", "op"},
		{"clarify", "{}", "approval-question-op"},
		{"clarify", "{\"client_msg_id\":\"kept\"}", "kept"},
	} {
		raw, params := Prepare(tc.kind, "op", []byte(tc.raw))
		var sent map[string]any
		digest, ok := params.(map[string]any)
		if err := json.Unmarshal(raw, &sent); err != nil || !ok || sent["client_msg_id"] != tc.want || digest["client_msg_id"] != tc.want {
			t.Errorf("%s: %s, %v", tc.kind, raw, params)
		}
	}
}

func TestConversationGroupOpIdentity(t *testing.T) {
	for _, tc := range []struct{ route, kind string }{
		{assistantwire.RouteConversationGroups, "conversation_groups"},
		{assistantwire.RouteConversationGroup, "conversation_group"},
		{assistantwire.RouteConversationGroupRename, "conversation_group_rename"},
		{"GET /api/v1/assistant/conversation-groups", ""},
	} {
		kind := GroupKind(tc.route)
		if kind != tc.kind || IsGroup(kind) != (tc.kind != "") {
			t.Errorf("%s matched %q, want %q", tc.route, kind, tc.kind)
		}
		if kind == "" {
			continue
		}
		for _, code := range []int{404, 410} {
			if got := State(kind, code, []byte("{}")); got != "failed" {
				t.Errorf("%s %d classified as %s", kind, code, got)
			}
		}
	}
}
