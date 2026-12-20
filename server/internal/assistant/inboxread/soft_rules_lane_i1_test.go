package inboxread

import (
	"testing"
	"time"
)

// These tests pin the soft Inbox-to-task matching rules moved from the assistant
// root (Lane I1) and then converged out of inboxcontext into inboxread (Lane I2,
// #34788). They are the same boundary cases the root integration suite exercises
// through Service; here the pure rules run without a book.

func softRuleMessage(sender, text string, at time.Time) SoftMessage {
	return NewSoftMessage(sender, text, &at)
}

func softRuleItem() SoftItem {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	return NewSoftItem("example", "primary", "message-7", "Alice Example", "Example Review",
		"Upload failure", "", "Example preview text", true, "feed-1",
		[]SoftMessage{softRuleMessage("Alice Example", "Please investigate the upload retry regression in release candidate seven", at)})
}

func TestSoftPlaceRules(t *testing.T) {
	tests := []struct {
		name           string
		where, titleBy string
		title          string
		want           string
	}{
		{name: "explicit where wins", where: "Chat", title: "Ignored", want: "Chat"},
		{name: "legacy title is group identity", title: "Example Review", want: "Example Review"},
		{name: "rewritten title cannot attest group", titleBy: "model", title: "Upload failure", want: ""},
		{name: "where survives rewritten title", where: "Chat", titleBy: "model", title: "Upload failure", want: "Chat"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SoftPlace(NewSoftItem("", "", "", "", tc.where, tc.title, tc.titleBy, "", false, "", nil)); got != tc.want {
				t.Fatalf("SoftPlace = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSoftStrongRules(t *testing.T) {
	item := softRuleItem()
	tests := []struct {
		name string
		text string
		want bool
	}{
		{name: "sender phrase", text: "Ask Alice Example to investigate", want: true},
		{name: "normalized group does not strong-match", text: "  EXAMPLE   Review ", want: false},
		{name: "distinct contained body", text: "please investigate the upload retry regression in release candidate seven", want: true},
		{name: "short text is not distinct", text: "Thanks everyone", want: false},
		{name: "discriminating URL shared", text: "Inspect https://example.com/issues/7", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SoftStrong(tc.text, item); got != tc.want {
				t.Errorf("SoftStrong(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestSoftStrongURLAndPreview(t *testing.T) {
	item := NewSoftItem("example", "primary", "m1", "", "", "Title", "", "https://example.com/issues/7", false, "", nil)
	if !SoftStrong("Inspect https://example.com/issues/7", item) {
		t.Fatal("shared preview URL must be strong")
	}
	if SoftStrong("Inspect https://example.com/issues/8", item) {
		t.Fatal("different preview URL must not be strong")
	}
	// URL trailing punctuation is identity.
	if SoftStrong("Inspect https://example.com/issues/7)", item) {
		t.Fatal("URL with trailing punctuation must not share identity")
	}
}

func TestSoftEquivalentRules(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	base := softRuleItem()
	if !SoftEquivalent(base, base) {
		t.Fatal("an item is equivalent to itself")
	}

	crossSource := NewSoftItem("other", "primary", "message-8", "Alice Example", "Example Review",
		"Upload failure", "", "", true, "feed-2",
		[]SoftMessage{softRuleMessage("Alice Example", "Please investigate the upload retry regression in release candidate seven", at.Add(30*time.Second))})
	if !SoftEquivalent(base, crossSource) {
		t.Fatal("same sender/text within two minutes across sources must be equivalent")
	}

	differentTime := NewSoftItem("other", "primary", "message-9", "Alice Example", "Example Review",
		"Upload failure", "", "", true, "feed-3",
		[]SoftMessage{softRuleMessage("Alice Example", "Please investigate the upload retry regression in release candidate seven", at.Add(-time.Hour))})
	if SoftEquivalent(base, differentTime) {
		t.Fatal("messages an hour apart must not be equivalent")
	}

	differentSender := NewSoftItem("other", "primary", "message-10", "Bob Builder", "Example Review",
		"Upload failure", "", "", true, "feed-4",
		[]SoftMessage{softRuleMessage("Bob Builder", "Please investigate the upload retry regression in release candidate seven", at)})
	if SoftEquivalent(base, differentSender) {
		t.Fatal("different senders must not be equivalent")
	}

	differentPlace := NewSoftItem("example", "primary", "message-11", "Alice Example", "Other Review",
		"Upload failure", "", "", true, "feed-5",
		[]SoftMessage{softRuleMessage("Alice Example", "Please investigate the upload retry regression in release candidate seven", at)})
	if SoftEquivalent(base, differentPlace) {
		t.Fatal("different group places must not be equivalent")
	}

	// Same source with different Lark feeds is not equivalent even when account matches.
	sameSourceOtherFeed := NewSoftItem("example", "primary", "message-12", "Alice Example", "Example Review",
		"Upload failure", "", "", true, "feed-other",
		[]SoftMessage{softRuleMessage("Alice Example", "Please investigate the upload retry regression in release candidate seven", at)})
	if SoftEquivalent(base, sameSourceOtherFeed) {
		t.Fatal("same source with a different Lark feed must not be equivalent")
	}

	// Same source+account+last+feed identifies the row without comparing messages.
	sameIdentity := NewSoftItem("example", "primary", "message-7", "Alice Example", "Example Review",
		"Upload failure", "", "changed preview", true, "feed-1", nil)
	if !SoftEquivalent(base, sameIdentity) {
		t.Fatal("identical source/account/last/feed must be equivalent")
	}
}
