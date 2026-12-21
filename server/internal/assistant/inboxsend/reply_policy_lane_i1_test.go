package inboxsend

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// These tests pin the legacy Task-2 reply-policy schema rules moved from the
// assistant root (Lane I1) and then converged out of inboxcontext into inboxsend
// (Lane I2, #34788). They run without a Service or book.

func TestReplyPolicyConfigOfShapes(t *testing.T) {
	cfg := &assistantwire.InboxReplyPolicyConfig{Enabled: true}
	if ReplyPolicyConfigOf(cfg) != cfg {
		t.Fatal("pointer input must be returned as-is")
	}
	value := assistantwire.InboxReplyPolicyConfig{Enabled: false}
	if got := ReplyPolicyConfigOf(value); got == nil || got.Enabled {
		t.Fatal("value input must be copied to a pointer")
	}
	if ReplyPolicyConfigOf("nope") != nil {
		t.Fatal("unrecognized input must be nil")
	}
}

func TestLegacyReplyPolicyConfigDetection(t *testing.T) {
	if IsLegacyReplyPolicyConfig(nil) {
		t.Fatal("nil is not legacy")
	}
	if !IsLegacyReplyPolicyConfig(&assistantwire.InboxReplyPolicyConfig{Routes: map[string]string{}}) {
		t.Fatal("non-nil Routes selects the legacy schema")
	}
	if !IsLegacyReplyPolicyConfig(&assistantwire.InboxReplyPolicyConfig{UnknownMode: "bot"}) {
		t.Fatal("UnknownMode selects the legacy schema")
	}
	if IsLegacyReplyPolicyConfig(&assistantwire.InboxReplyPolicyConfig{Enabled: true}) {
		t.Fatal("a compiled-only config is not legacy")
	}
}

func TestValidLegacyReplyRoute(t *testing.T) {
	for _, route := range []string{
		LegacyReplyRouteOwnerDraft, LegacyReplyRouteBot, LegacyReplyRouteOwnerOnly, LegacyReplyRouteNoReply,
	} {
		if !ValidLegacyReplyRoute(route) {
			t.Errorf("route %q must be valid", route)
		}
	}
	if ValidLegacyReplyRoute("send") {
		t.Fatal("unknown route must be invalid")
	}
}

func TestValidLegacyReplyPolicyConfig(t *testing.T) {
	if !ValidLegacyReplyPolicyConfig(nil) {
		t.Fatal("nil policy is valid (legacy path)")
	}
	if !ValidLegacyReplyPolicyConfig(&assistantwire.InboxReplyPolicyConfig{Enabled: false}) {
		t.Fatal("disabled policy needs no validation")
	}
	enabled := &assistantwire.InboxReplyPolicyConfig{Enabled: true, Revision: "r1"}
	if !ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("empty routes with revision is valid")
	}
	enabled.UnknownMode = "send"
	if ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("invalid UnknownMode must fail validation")
	}
	enabled.UnknownMode = LegacyReplyRouteBot
	enabled.Routes = map[string]string{"personal_transaction": "bogus"}
	if ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("one malformed route rejects the whole spec")
	}
	enabled.Routes = map[string]string{"not-a-category": LegacyReplyRouteBot}
	if ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("unknown category rejects the spec")
	}
	enabled.Routes = map[string]string{"technical_qa": LegacyReplyRouteBot}
	if !ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("known category with valid route must pass")
	}
	enabled.Revision = "  "
	if ValidLegacyReplyPolicyConfig(enabled) {
		t.Fatal("enabled policy without a revision must fail")
	}
}

func TestLegacyReplyRouteFor(t *testing.T) {
	if got := LegacyReplyRouteFor("technical_qa", nil); got != "" {
		t.Fatalf("nil config route = %q, want empty", got)
	}
	disabled := &assistantwire.InboxReplyPolicyConfig{Enabled: false}
	if got := LegacyReplyRouteFor("technical_qa", disabled); got != "" {
		t.Fatalf("disabled config route = %q, want empty", got)
	}
	cfg := &assistantwire.InboxReplyPolicyConfig{
		Enabled: true, Revision: "r1",
		Routes: map[string]string{
			"ordinary_coordination": LegacyReplyRouteOwnerDraft,
			"technical_qa":          LegacyReplyRouteOwnerDraft,
		},
	}
	tests := []struct {
		category string
		want     string
	}{
		{"personal_transaction", LegacyReplyRouteOwnerOnly},
		{"technical_qa", LegacyReplyRouteBot}, // forced table wins over configured route
		{"no_reply", LegacyReplyRouteNoReply},
		{"unknown", LegacyReplyRouteOwnerOnly},
		{"", LegacyReplyRouteOwnerOnly},
		{"not-a-category", LegacyReplyRouteOwnerOnly},
		{"ordinary_coordination", LegacyReplyRouteOwnerDraft},
	}
	for _, tc := range tests {
		if got := LegacyReplyRouteFor(tc.category, cfg); got != tc.want {
			t.Errorf("LegacyReplyRouteFor(%q) = %q, want %q", tc.category, got, tc.want)
		}
	}
}
