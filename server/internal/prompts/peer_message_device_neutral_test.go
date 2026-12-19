package prompts

import (
	"strings"
	"testing"
)

// #25847: the owner peer head must not assert that the owner is on a phone.
// The hub marks every full-role device's typed message as owner_input, web
// included, so a desktop browser message can reach an outside Claude under a
// head that says it was sent "from the phone" and that dialogs cannot be
// answered there. The head is now device-neutral ("through Persona"); the
// phone-specific wording of the previous head stays readable as a legacy head
// for old transcripts and older nodes during a rolling upgrade.
func TestPeerMessageHeadIsDeviceNeutral(t *testing.T) {
	const source = "owner words"
	phoneMarkers := map[string][]string{
		"":        {"手机"},
		"English": {"phone"},
		"日本語":     {"スマートフォン", "スマホ"},
	}
	for language, markers := range phoneMarkers {
		rendered := RenderPeerMessage(PeerMessage{Language: language, Text: source})
		body, ok := PeerMessageBody(rendered)
		if !ok || body != source {
			t.Fatalf("language %q: PeerMessageBody round-trip failed ok=%v body=%q", language, ok, body)
		}
		head := strings.TrimSuffix(rendered, source)
		for _, marker := range markers {
			if strings.Contains(head, marker) {
				t.Errorf("language %q: new owner head still asserts a phone device (contains %q):\n%s", language, marker, head)
			}
		}
		// The operational guidance about dialogs living on the session's
		// computer must survive in some form (AskUserQuestion guidance).
		if !strings.Contains(head, "AskUserQuestion") {
			t.Errorf("language %q: head lost the AskUserQuestion guidance:\n%s", language, head)
		}
	}
}

// The phone-specific head that shipped before the device-neutral wording is
// registered as a legacy head: a transcript recorded with it (or a message
// from an older node) still strips to the owner's words.
func TestPeerMessagePreviousPhoneHeadIsLegacy(t *testing.T) {
	const source = "reply with OK"
	var found bool
	for _, head := range olderPeerMessageHeads {
		if strings.Contains(head, "手机上用 Persona 发来") && strings.Contains(head, "手机上的卡片") {
			found = true
			if body, ok := PeerMessageBody(head + source); !ok || body != source {
				t.Fatalf("previous phone head not stripped: ok=%v body=%q", ok, body)
			}
		}
	}
	if !found {
		t.Fatal("the previous phone-specific peer head was not added to olderPeerMessageHeads (#25847)")
	}
}
