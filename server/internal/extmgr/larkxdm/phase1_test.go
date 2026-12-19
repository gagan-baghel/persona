package larkxdm

import (
	"testing"
)

func TestParseConfigPhaseOneVisitorRulesAndToggles(t *testing.T) {
	raw := []byte(`{
		"guest_dm_readonly_tools": true,
		"guest_dm_review": "rules",
		"guest_dm_visitor_rules": [
			{"sender_id":" u1 ","chat_id":" oc1 ","rules":" only project A"},
			{"sender_id":"u2","rules":"sender-wide rules"},
			{"sender_id":"","chat_id":"oc9","rules":"missing sender dropped"},
			{"sender_id":"u3","chat_id":"oc3","rules":"   "},
			{"sender_id":"u4","chat_id":"oc4"}
		]
	}`)
	cfg := parseConfig(raw)
	if !cfg.readonlyTools || cfg.review != "rules" {
		t.Fatalf("toggles not parsed: %+v", cfg)
	}
	if got := cfg.rulesFor("u1", "oc1"); got != "only project A" {
		t.Fatalf("exact rule = %q", got)
	}
	if got := cfg.rulesFor("u2", "ocX"); got != "sender-wide rules" {
		t.Fatalf("sender-wide fallback = %q", got)
	}
	if got := cfg.rulesFor("u1", "ocOTHER"); got != "" {
		t.Fatalf("a chat-specific rule must not leak to another chat: %q", got)
	}
	if got := cfg.rulesFor("u9", "oc1"); got != "" {
		t.Fatalf("unknown sender rule = %q", got)
	}
	if len(cfg.visitorRules) != 2 {
		t.Fatalf("invalid entries must be dropped, got %+v", cfg.visitorRules)
	}
}

func TestParseConfigKeepsLegacySummaryKeysParsedButNotInTurn(t *testing.T) {
	cfg := parseConfig([]byte(`{"guest_dm_project_summaries":["p1"],"guest_dm_topic_summaries":["t1"]}`))
	if len(cfg.projects) != 1 || len(cfg.topics) != 1 {
		t.Fatalf("legacy keys should still parse for compatibility: %+v", cfg)
	}
}
