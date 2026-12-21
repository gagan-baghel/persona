package inboxsend

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestReplyPolicyJSONAndCompileHelpers(t *testing.T) {
	if !ValidReplyPolicyRoute(assistantwire.ReplyRouteOwnerDraft) || ValidReplyPolicyRoute("invalid") {
		t.Fatal("ValidReplyPolicyRoute mismatch")
	}
	if got := ReplyPolicySourceUnion([]string{"b", "a"}, []string{"a", "c"}); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("ReplyPolicySourceUnion = %v", got)
	}
	if cat, err := StrictReplyPolicyCategory(`{"category":"  general  "}`); err != nil || cat != "general" {
		t.Fatalf("StrictReplyPolicyCategory = (%q, %v)", cat, err)
	}
	if _, err := StrictReplyPolicyCategory(`{"category":"a","category":"b"}`); err == nil {
		t.Fatal("expected duplicate key error")
	}
	if cat, reason, err := StrictReplyPolicyClassifierOutput(`{"category":"ops","reason":"ok"}`); err != nil || cat != "ops" || reason != "ok" {
		t.Fatalf("StrictReplyPolicyClassifierOutput = (%q, %q, %v)", cat, reason, err)
	}
	if cat, _, err := StrictReplyPolicyClassifierOutput(`{"category":"ops","route":"owner_draft"}`); err == nil || cat != "ops" {
		t.Fatalf("expected route rejection preserving category, got (%q, %v)", cat, err)
	}
	rev, cats, names, sources, rules, timeout := CompileReplyPolicyFields(
		assistantwire.InboxReplyPolicyConfig{
			Enabled:        true,
			Revision:       "v1",
			Categories:     map[string]string{" Ops ": "owner_draft"},
			Sources:        []string{" lark "},
			Rules:          " be careful ",
			TimeoutSeconds: 15,
		},
		map[string]string{"default": "owner_only"},
		30*time.Second,
	)
	if rev == "" || cats["ops"] != "owner_draft" || !slices.Equal(names, []string{"ops"}) || !sources["lark"] || rules != "be careful" || timeout != 15*time.Second {
		t.Fatalf("CompileReplyPolicyFields unexpected: %q %v %v %v %q %v", rev, cats, names, sources, rules, timeout)
	}
}
