package transcript

import (
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
)

// personaPeerAttribution classifies the words of a Persona-signed peer line
// (origin name Persona) for a shared transcript (#25848). Since #25840 the node
// sends two prompt heads through the same Persona peer sender:
//
//   - the owner's own words under the owner head (prompts.RenderPeerMessage),
//     which are the owner's input and stay projected as a user message;
//   - someone else's words under the relay head (prompts.RenderPeerRelay): an
//     Agent's agent_send, a manager's own message, an answer or a Stop the
//     owner did not give. Those are automated/sender-attributed input, never
//     the owner's, and the share projection drops them with the relayed_turn
//     category (the same one internal/assistantshare uses for relayed items).
//
// Bodies without a recognized head (older or unknown shapes) keep the
// historical pass-through as the line's own text.
type personaPeerAttribution struct {
	words  string // the message words without their prompt head
	relay  bool   // true when the words are someone else's relayed words
	sender string // relay sender name when the head names one
	stop   bool   // the relay body is the non-owner Stop request
}

// classifyPersonaPeerBody separates the owner head from the relay head in a
// Persona-signed peer body, accepting the current templates and the registered
// older owner heads (rolling upgrade / old transcripts).
func classifyPersonaPeerBody(body string) personaPeerAttribution {
	if words, ok := prompts.PeerMessageBody(body); ok {
		return personaPeerAttribution{words: strings.TrimSpace(words)}
	}
	if sender, words, ok := prompts.PeerRelayBody(body); ok {
		trimmed := strings.TrimSpace(words)
		return personaPeerAttribution{
			words:  trimmed,
			relay:  true,
			sender: sender,
			stop:   trimmed == strings.TrimSpace(prompts.PeerRelayStop()),
		}
	}
	return personaPeerAttribution{words: body}
}
