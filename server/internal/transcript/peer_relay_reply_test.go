package transcript

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestPersonaPeerRelayWithReplyAddressDoesNotPolluteTranscriptOrShare(t *testing.T) {
	const words = "Check the release diff and report back."
	const execPath = `"/opt/persona/bin/personad"`

	for _, lang := range []string{"", "English", "日本語"} {
		rendered := prompts.RenderPeerRelay(prompts.PeerRelay{
			Language:     lang,
			Sender:       "Release Lead",
			ReplyMachine: "hub-1",
			ReplySession: "conv-lead",
			Executable:   execPath,
			Text:         words,
		})
		attr := classifyPersonaPeerBody(rendered)
		if !attr.relay || attr.stop || attr.sender != "Release Lead" || attr.words != words {
			t.Fatalf("lang=%q classifyPersonaPeerBody = %+v", lang, attr)
		}

		// Verify transcript ParseLine strips the entire reply-address head and never leaks paths or CLI hints.
		line, err := json.Marshal(map[string]any{
			"type":      "user",
			"isMeta":    true,
			"uuid":      "00000000-0000-4000-8000-000000000099",
			"timestamp": "2026-12-15T01:00:00Z",
			"message":   map[string]any{"role": "user", "content": "x"},
			"origin":    map[string]any{"kind": "peer", "from": "unknown", "name": PersonaPeer, "body": rendered},
			"sessionId": "s-outside",
		})
		if err != nil {
			t.Fatal(err)
		}
		items := ParseLine(1, line, &Meta{})
		if len(items) != 1 || items[0].Role != "user" || items[0].From != "Release Lead" || items[0].Text != words {
			t.Fatalf("lang=%q ParseLine = %+v", lang, items)
		}
		for _, forbidden := range []string{"a2a_send", "report_to_supervisor", "hub-1", "conv-lead", "personad"} {
			if strings.Contains(items[0].Text, forbidden) {
				t.Fatalf("lang=%q transcript leaked %q: %q", lang, forbidden, items[0].Text)
			}
		}

		// Verify queued cross-session-message also strips the reply-address head.
		queued := "<cross-session-message from-name=\"Persona\">\n" + rendered + "\n</cross-session-message>"
		op, _ := json.Marshal(map[string]any{
			"type":      "queue-operation",
			"operation": "enqueue",
			"timestamp": "2026-12-15T01:00:01Z",
			"content":   queued,
			"sessionId": "s-outside",
		})
		meta := &Meta{}
		ParseLine(2, op, meta)
		if !slices.Equal(meta.Queue, []string{"【来自 Release Lead】" + words}) { // i18n-ignore: applyQueue's sender mark
			t.Fatalf("lang=%q queue = %q", lang, meta.Queue)
		}
	}
}
