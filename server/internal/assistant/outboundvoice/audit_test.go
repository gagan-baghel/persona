package outboundvoice

import (
	"maps"
	"testing"
)

// The audited row's let_through and target, as the assistant's audited sends wrote them before they moved here.
func TestAuditThroughAndTarget(t *testing.T) {
	for _, c := range []struct {
		name string
		got  map[string]string
		want map[string]string
	}{
		{"a direct send", AuditThrough("user_direct", "ignored", "composer", "inbox_reply", "", "", "", ""),
			map[string]string{"kind": "user_direct", "surface": "composer", "selected_sender": "", "outcome": "pending"}},
		{"a card, edited", AuditThrough("card", "ix_1", "", "assistant_message", "larkcli:user", "Draft.", "", ""),
			map[string]string{"kind": "card", "authorization_id": "ix_1", "interaction_id": "ix_1", "scenario": "assistant_message",
				"selected_sender": "larkcli:user", "edited_from": "Draft.", "outcome": "pending"}},
		{"a card as it was", AuditThrough("card", "ix_2", "", "s", "", "", "", ""),
			map[string]string{"kind": "card", "authorization_id": "ix_2", "interaction_id": "ix_2", "scenario": "s", "outcome": "pending"}},
		{"a composite one-shot", AuditThrough(KindCompositeOneShot, "g1", "", "s", "extim:acct:1", "ignored", "d1", "t1"),
			map[string]string{"kind": KindCompositeOneShot, "authorization_id": "g1", "scenario": "s", "decision_id": "d1", "todo_id": "t1",
				"selected_sender": "extim:acct:1", "outcome": "pending"}},
		{"a standing authorization", AuditThrough("standing_authorization", "g2", "", "inbox_reply", "ignored", "ignored", "ignored", "ignored"),
			map[string]string{"kind": "standing_authorization", "authorization_id": "g2", "scenario": "inbox_reply", "outcome": "pending"}},
		{"a target with everything", AuditTarget("larkcli", "oc_1", "user", "ou_2", "larkcli:chat:oc_1", "larkcli:user", "om_9", true),
			map[string]string{"chat": "oc_1", "identity": "user", "recipient": "ou_2", "thread": "larkcli:chat:oc_1", "connector": "larkcli",
				"reply_to": "om_9", "reply_in_thread": "true"}},
		{"a bare target", AuditTarget("larkcli", "oc_1", "bot", "oc_1", "", "", "", false), map[string]string{"chat": "oc_1", "identity": "bot"}},
	} {
		if !maps.Equal(c.got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, c.got, c.want)
		}
	}
}
