package source

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// WordsMax is the most of one message the weekly review reads, and owner_messages shows.
const WordsMax = 1500

// OwnerInputEvent is the kind of the work event that records a message the owner sent an Agent from their own app
// (#22076). The hub tells the manager before the message is delivered (session.user_spoke), so there is no transcript
// line to point at yet. The node's link from a send to the line it became lives a day at most and only while that
// computer is connected, and a review reads a whole week, so the event keeps the words, clipped, in
// session_work_events beside the Agents' own turn lines and under the same 30-day pruning (db.PruneSessionWork).
const OwnerInputEvent = "owner_input"

// OwnerInput is the detail of the OwnerInputEvent that records text the owner sent an Agent through inputSource; false
// when nothing is recorded. Only the owner's own app's send counts: the Agent-message route is open to every full
// device and cannot prove who wrote what it delivers (#22055), and Persona's own sends to an Agent carry their source.
// A command and a message carrying someone else's provenance are not the owner's words either, as the chat search
// index leaves them out of what the owner wrote to Persona (searchtext.IndexText, #22046).
func OwnerInput(text, inputSource string) (map[string]any, bool) {
	if inputSource != assistantwire.OwnerInputApp {
		return nil, false
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "/") || prompts.DeliveredSource(text) != nil || prompts.ParseInjected(text) != nil {
		return nil, false
	}
	return map[string]any{"text": textfmt.Clip(text, WordsMax)}, true
}

// OwnerInputText is the owner's words an OwnerInputEvent's detail holds; "" for anything else.
func OwnerInputText(detail map[string]any) string {
	text, _ := detail["text"].(string)
	return strings.TrimSpace(text)
}

// OwnerWords are the owner's own messages to Persona among the chat search index's rows (which hold of a
// conversation's user turns only the owner's words, searchtext.IndexText), for the weekly review: rows of a
// conversation title names (false: left out), not NotOwnerWords, clipped to WordsMax, at most limit.
func OwnerWords(rows []db.SearchHitRow, title func(machine, session string) (string, bool), limit int) []wire.ActivityOwnerWord {
	out := make([]wire.ActivityOwnerWord, 0, min(len(rows), limit))
	for _, r := range rows {
		name, ok := title(r.MachineID, r.SessionID)
		text := strings.TrimSpace(r.Body)
		if !ok || r.Role != "user" || NotOwnerWords(text) || prompts.DeliveredSource(text) != nil {
			continue
		}
		out = append(out, wire.ActivityOwnerWord{At: r.TS, Conversation: name, Text: textfmt.Clip(text, WordsMax)})
		if len(out) == limit {
			break
		}
	}
	return out
}

// OwnerAgentWords are the owner's own messages to their Agents among events, for the weekly review: the
// OwnerInputEvents in [from, to) of a session agent names (its title and directory as it is now; false: left out),
// oldest first, the latest limit.
func OwnerAgentWords(events []db.WorkEvent, from, to time.Time, agent func(machine, session string) (title, dir string, ok bool), limit int) []wire.ActivityAgentWord {
	var out []wire.ActivityAgentWord
	for _, e := range events {
		if e.Kind != OwnerInputEvent || e.At.Before(from) || !e.At.Before(to) {
			continue
		}
		text := OwnerInputText(e.Detail)
		if NotOwnerWords(text) || prompts.DeliveredSource(text) != nil {
			continue
		}
		title, _, ok := agent(e.MachineID, e.SessionID)
		if !ok {
			continue
		}
		out = append(out, wire.ActivityAgentWord{At: e.At, Agent: title, Text: textfmt.Clip(text, WordsMax)})
	}
	slices.SortStableFunc(out, func(a, b wire.ActivityAgentWord) int { return a.At.Compare(b.At) })
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// WorkEventStore is the manager's database as OwnerAppInputs reads it: its work events (session_work_events).
type WorkEventStore interface {
	WorkEvents(context.Context, time.Time) ([]db.WorkEvent, error)
}

// workEvents is st's work events, or none when st is no database.
func workEvents(st platform.Store) WorkEventStore {
	w, _ := st.(WorkEventStore)
	return w
}

// OwnerAppInputs calls each for every message the owner's own app sent an Agent since since (the OwnerInputEvents st
// holds), with its words; nothing without st.
func OwnerAppInputs(ctx context.Context, st WorkEventStore, since time.Time, each func(at time.Time, machine, session, text string)) error {
	if st == nil {
		return nil
	}
	events, err := st.WorkEvents(ctx, since)
	for _, e := range events {
		if text := OwnerInputText(e.Detail); e.Kind == OwnerInputEvent && text != "" {
			each(e.At, e.MachineID, e.SessionID, text)
		}
	}
	return err
}
