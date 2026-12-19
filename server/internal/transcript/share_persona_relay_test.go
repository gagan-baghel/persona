package transcript

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// personaRelayPeerLine builds the hidden user line a session records for a
// Persona-signed peer message whose origin body is the full rendered prompt
// (node/claudepeer.go shape after #25840): the content carries the
// cross-session envelope and origin.body carries the head + words.
func personaRelayPeerLine(t *testing.T, uuid, sender, words string, relay bool) []byte {
	t.Helper()
	var body string
	if relay {
		body = prompts.RenderPeerRelay(prompts.PeerRelay{Language: "zh-Hans", Sender: sender, Text: words})
	} else {
		body = prompts.RenderPeerMessage(prompts.PeerMessage{Language: "zh-Hans", Text: words})
	}
	content := "Another Claude session sent a message:\n<cross-session-message from-name=\"Persona\">\n" + body + "\n</cross-session-message>\n\nThis came from another Claude session."
	line, err := json.Marshal(map[string]any{
		"type": "user", "isMeta": true, "uuid": uuid,
		"timestamp": "2026-12-08T05:40:00Z",
		"message":   map[string]any{"role": "user", "content": content},
		"origin":    map[string]any{"kind": "peer", "from": "unknown", "name": PersonaPeer, "body": body},
		"sessionId": "s",
	})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func personaAssistantLine(uuid, parent, text string) []byte {
	line, _ := json.Marshal(map[string]any{
		"type": "assistant", "uuid": uuid, "parentUuid": parent,
		"timestamp": "2026-12-08T05:40:01Z",
		"message":   map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": text}}},
		"sessionId": "s",
	})
	return line
}

func personaTurnEndLine(uuid, parent string) []byte {
	return []byte(`{"type":"system","subtype":"turn_duration","uuid":"` + uuid + `","parentUuid":"` + parent + `"}`)
}

// #25848: a Persona-signed peer line carrying the relay head (someone else's
// words: an Agent's send, a manager message, a non-owner Stop) must not be
// projected into a shared transcript as the owner's user input. It is dropped
// with the established relayed_turn omission category (the same one
// assistantshare uses for relayed items). Owner-head lines (the owner's own
// phone/web words) keep being projected as user input.
func TestShareProjectionPersonaRelayLinesAreNotOwnerInput(t *testing.T) {
	lines := [][]byte{
		// Owner's own words under the owner head: included.
		personaRelayPeerLine(t, "u-owner", "", "owner's own instruction", false),
		personaAssistantLine("a-owner", "u-owner", "Owner reply."),
		personaTurnEndLine("end-owner", "a-owner"),
		// Relay from a named sender: omitted as relayed_turn.
		personaRelayPeerLine(t, "u-relay-named", "Lead", "check CI pipeline", true),
		personaAssistantLine("a-relay-named", "u-relay-named", "CI is green."),
		personaTurnEndLine("end-relay-named", "a-relay-named"),
		// Relay with no sender (Persona/Agent wrote it): omitted too.
		personaRelayPeerLine(t, "u-relay-bare", "", "agent status report", true),
		personaAssistantLine("a-relay-bare", "u-relay-bare", "Report noted."),
		personaTurnEndLine("end-relay-bare", "a-relay-bare"),
	}
	var data []byte
	for _, line := range lines {
		data = append(data, line...)
		data = append(data, '\n')
	}

	out, err := ProjectShareBytes(context.Background(), data, "p25848", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("projection failed: complete=%v err=%v out=%+v", out.Complete, err, out)
	}

	var userTexts []string
	for _, m := range out.Messages {
		if m.Message.Role == devicewire.PublicShareRoleUser {
			userTexts = append(userTexts, m.Message.Text)
		}
	}
	if len(userTexts) != 1 || userTexts[0] != "owner's own instruction" {
		t.Fatalf("user messages = %v, want exactly the owner-head line", userTexts)
	}
	if out.OmissionCounts["relayed_turn"] != 2 {
		t.Fatalf("relayed_turn count = %d (all=%v), want 2", out.OmissionCounts["relayed_turn"], out.OmissionCounts)
	}
	raw, _ := json.Marshal(out.Messages)
	for _, forbidden := range []string{"check CI pipeline", "agent status report", "不是用户本人写的", "The user did not write this message", "peer_relay", "cross-session-message"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("relay content/head %q leaked into projected messages: %s", forbidden, raw)
		}
	}
	// The relay turns' assistant replies still project as assistant messages.
	var assistantTexts []string
	for _, m := range out.Messages {
		if m.Message.Role == devicewire.PublicShareRoleAssistant {
			assistantTexts = append(assistantTexts, m.Message.Text)
		}
	}
	if len(assistantTexts) != 3 {
		t.Fatalf("assistant messages = %v, want the three turn replies", assistantTexts)
	}
}

// A relay line arriving while the previous turn is still open closes that
// turn (its assistant reply is projected) before the relay itself is dropped,
// matching the classifier's omit path which calls finish(true).
func TestShareProjectionPersonaRelayMidTurnClosesPriorReply(t *testing.T) {
	lines := [][]byte{
		personaRelayPeerLine(t, "u-owner", "", "first owner prompt", false),
		personaAssistantLine("a-open", "u-owner", "prior assistant reply"),
		// No turn_duration before the relay: the relay interrupts the open turn.
		personaRelayPeerLine(t, "u-relay-mid", "Lead", "mid-turn relayed words", true),
		personaAssistantLine("a-after", "u-relay-mid", "reply after relay"),
		personaTurnEndLine("end-after", "a-after"),
	}
	var data []byte
	for _, line := range lines {
		data = append(data, line...)
		data = append(data, '\n')
	}
	out, err := ProjectShareBytes(context.Background(), data, "p25848-mid", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("projection failed: complete=%v err=%v", out.Complete, err)
	}
	var users, assistants []string
	for _, m := range out.Messages {
		switch m.Message.Role {
		case devicewire.PublicShareRoleUser:
			users = append(users, m.Message.Text)
		case devicewire.PublicShareRoleAssistant:
			assistants = append(assistants, m.Message.Text)
		}
	}
	if len(users) != 1 || users[0] != "first owner prompt" {
		t.Fatalf("user messages = %v, want only the owner prompt", users)
	}
	if len(assistants) != 2 || assistants[0] != "prior assistant reply" || assistants[1] != "reply after relay" {
		t.Fatalf("assistant messages = %v, want the closed prior reply and the post-relay reply", assistants)
	}
	if out.OmissionCounts["relayed_turn"] != 1 {
		t.Fatalf("relayed_turn = %d (all=%v), want 1", out.OmissionCounts["relayed_turn"], out.OmissionCounts)
	}
}

// When the origin carries no body (older/other writer shape), the relay head
// arrives inside the message content's cross-session envelope; the projection
// must reach the same relayed_turn drop through the classifier path.
func TestShareProjectionPersonaRelayEnvelopeWithoutOriginBody(t *testing.T) {
	relayPrompt := prompts.RenderPeerRelay(prompts.PeerRelay{Language: "English", Sender: "Lead", Text: "envelope relay words"})
	content := "Another Claude session sent a message:\n<cross-session-message from-name=\"Persona\">\n" + relayPrompt + "\n</cross-session-message>\n\nThis came from another Claude session."
	line, err := json.Marshal(map[string]any{
		"type": "user", "isMeta": true, "uuid": "u-env-relay",
		"timestamp": "2026-12-08T05:45:00Z",
		"message":   map[string]any{"role": "user", "content": content},
		"origin":    map[string]any{"kind": "peer", "from": "unknown", "name": PersonaPeer},
		"sessionId": "s",
	})
	if err != nil {
		t.Fatal(err)
	}
	data := append(line, '\n')
	out, err := ProjectShareBytes(context.Background(), data, "p25848-env", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("projection failed: complete=%v err=%v", out.Complete, err)
	}
	if len(out.Messages) != 0 {
		t.Fatalf("messages = %+v, want no projected user message for the relay envelope", out.Messages)
	}
	if out.OmissionCounts["relayed_turn"] != 1 {
		t.Fatalf("relayed_turn = %d (all=%v), want 1", out.OmissionCounts["relayed_turn"], out.OmissionCounts)
	}
}

// The classifier's CrossSession/PersonaPeer branch (share_user_input.go) must
// apply the same distinction when the envelope reaches it directly.
func TestClassifyShareUserInputPersonaPeerRelay(t *testing.T) {
	relayEnvelope := "<cross-session-message from-name=\"Persona\">\n" +
		prompts.RenderPeerRelay(prompts.PeerRelay{Language: "English", Sender: "Lead", Text: "check CI"}) +
		"\n</cross-session-message>"
	res := classifyAndCleanShareUserInput(relayEnvelope, false)
	if res.outcome != shareUserInputOmit || res.reason != "relayed_turn" {
		t.Fatalf("relay envelope classification = outcome=%d reason=%q, want omit/relayed_turn", res.outcome, res.reason)
	}

	ownerEnvelope := "<cross-session-message from-name=\"Persona\">\n" +
		prompts.RenderPeerMessage(prompts.PeerMessage{Language: "English", Text: "my own words"}) +
		"\n</cross-session-message>"
	owner := classifyAndCleanShareUserInput(ownerEnvelope, false)
	if owner.outcome != shareUserInputInclude || owner.text != "my own words" {
		t.Fatalf("owner envelope classification = outcome=%d text=%q, want include/my own words", owner.outcome, owner.text)
	}
}

// classifyPersonaPeerBody keeps the head distinction for the projection's
// origin-body fast path, including the non-owner relay Stop shape.
func TestClassifyPersonaPeerBody(t *testing.T) {
	owner := classifyPersonaPeerBody(prompts.RenderPeerMessage(prompts.PeerMessage{Text: "hello"}))
	if owner.relay || owner.words != "hello" {
		t.Fatalf("owner head classified as %+v", owner)
	}
	relay := classifyPersonaPeerBody(prompts.RenderPeerRelay(prompts.PeerRelay{Sender: "Lead", Text: "do thing"}))
	if !relay.relay || relay.sender != "Lead" || relay.words != "do thing" {
		t.Fatalf("named relay classified as %+v", relay)
	}
	bare := classifyPersonaPeerBody(prompts.RenderPeerRelay(prompts.PeerRelay{Text: "report"}))
	if !bare.relay || bare.sender != "" || bare.words != "report" {
		t.Fatalf("bare relay classified as %+v", bare)
	}
	stop := classifyPersonaPeerBody(prompts.RenderPeerRelay(prompts.PeerRelay{Text: prompts.PeerRelayStop()}))
	if !stop.relay || !stop.stop {
		t.Fatalf("relay stop classified as %+v", stop)
	}
	// An unrecognized body keeps the historical pass-through (old/unknown shapes).
	unknown := classifyPersonaPeerBody("plain words without a head")
	if unknown.relay || unknown.words != "plain words without a head" {
		t.Fatalf("unknown body classified as %+v", unknown)
	}
}
