package transcript

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// A message another Claude session sent this one ("Another Claude session sent a message:" + the tagged body + an
// English note on how to treat it).
var crossRe = lazyre.New(`(?s)<cross-session-message([^>]*)>\s*(.*?)\s*</cross-session-message>`)
var crossNameRe = lazyre.New(`from-name="([^"]*)"`)

// peerMessage is another Claude session's message that came while this one was idle: Claude Code (2.1.299 on) writes
// it as a hidden (isMeta) user line with the sender in its origin, and it starts a turn, so it reads as the message it
// is, the sender's name on it, and opens the turn like a typed one (ParseLine). One absorbed mid-turn is a
// queued_command attachment instead (parseLine). A subagent handing back its report has a peer origin too: its report
// comes with its task notification (handbackOf). ok false for anything else.
func peerMessage(mk func(int, string, string) proto.Item, origin, content json.RawMessage) (proto.Item, bool) {
	var o struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Body     string `json:"body"`
		Handback bool   `json:"handback"`
	}
	if len(origin) == 0 || json.Unmarshal(origin, &o) != nil || o.Kind != "peer" || o.Handback {
		return proto.Item{}, false
	}
	var text string
	if json.Unmarshal(content, &text) != nil {
		var blocks []block
		_ = json.Unmarshal(content, &blocks)
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" {
				parts = append(parts, b.Text)
			}
		}
		text = strings.Join(parts, "\n")
	}
	return peerItem(mk, text, o.Name, o.Body)
}

// attachmentOrigin is an attachment line's origin as Claude Code wrote it (only queued commands with a peer origin
// read it, so not every line is decoded twice).
func attachmentOrigin(line []byte) json.RawMessage {
	var l struct {
		Attachment struct {
			Origin json.RawMessage `json:"origin"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	return l.Attachment.Origin
}

// FromSession is who a message another Claude session sent is from when it does not say (the apps and the hub put it
// in the reader's language: hub/transcripttext/text.go, assistant/fleet_text.go).
const FromSession = "另一个会话"

// peerItem is a message another Claude session sent, as the chat shows it: the body the origin carries (the tagged one
// in text when it does not), the sender's name on it. ok false when there is no body.
func peerItem(mk func(int, string, string) proto.Item, text, name, body string) (proto.Item, bool) {
	from, tagged, ok := CrossSession(text)
	if b := strings.TrimSpace(body); b != "" || !ok {
		tagged = b
	}
	if name != "" {
		from = name
	} else if !ok {
		from = FromSession
	}
	if from == PersonaPeer {
		if sender, words, relayed := prompts.PeerRelayBody(tagged); relayed {
			// Someone else's words Persona relayed (node/claudepeer.go peerVoice, #25790): theirs, never the user's.
			tagged = strings.TrimSpace(words)
			if sender != "" {
				from = sender
			} else if tagged == strings.TrimSpace(prompts.PeerRelayStop()) {
				tagged = StoppedByPersona
			}
		} else if tagged = personaWords(tagged); tagged == strings.TrimSpace(prompts.PeerStop()) {
			tagged = StoppedFromPhone
		}
	}
	if tagged == "" {
		return proto.Item{}, false
	}
	it := mk(0, "user", proto.KindText)
	it.Text, it.From = clip(tagged), from
	return it, true
}

// personaWords is the words of a message Persona sent through the session's peer inbox (node/claudepeer.go), without
// what Persona told the model about where they came from: the user's own under the owner's head, anyone else's under
// the relay head (#25790).
func personaWords(body string) string {
	if words, ok := prompts.PeerMessageBody(body); ok {
		return strings.TrimSpace(words)
	}
	if _, words, ok := prompts.PeerRelayBody(body); ok {
		return strings.TrimSpace(words)
	}
	return body
}

// StoppedFromPhone is how the chat shows the phone's Stop of a session outside Persona's terminals: a message through
// its peer inbox asking the model to stop (prompts.PeerStop, node/claudebg.go interruptOutside) reads as the stop it
// is, not as those words (the hub puts it in the reader's language, hub/transcripttext/text.go).
const StoppedFromPhone = "在手机上点了停止"

// StoppedByPersona is how the chat shows a Stop the owner did not press (a manager's session.interrupt): the relay
// head's request to stop (prompts.PeerRelayStop) reads as the stop it is, not as the user's (hub/transcripttext/text.go).
const StoppedByPersona = "Persona 让它停下了"

// PersonaPeer is the sender name node signs the messages it sends through a claude's peer inbox with (the user's
// own words from the phone, or anyone else's under the relay head naming them: node/claudepeer.go peerSender).
const PersonaPeer = "Persona"

// CrossSession returns the sender and body of a cross-session message, ok false for anything else.
func CrossSession(s string) (from, body string, ok bool) {
	m := crossRe.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	from = FromSession
	if n := crossNameRe.FindStringSubmatch(m[1]); n != nil && n[1] != "" {
		from = n[1]
	}
	return from, strings.TrimSpace(m[2]), true
}
