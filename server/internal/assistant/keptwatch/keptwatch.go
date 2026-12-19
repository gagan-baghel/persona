// Package keptwatch watches the wake-intended messages conversation_send keeps for a receiver without waking it
// immediately (#22428; the follow-up stalls audit, section 6). A wake-intended message held back by the per-sender
// fanout cap (DeferredWake, including one whose deferred wake was later refused permanently) goes in with the next
// message its receiver gets for anything else, so a receiver nothing else wakes never reads it: a kept wake-intended
// message is part of custody, not a side buffer. Explicit wake: false messages (NoWake) are silent FYIs and are
// intentionally unwatched so they never trigger 24-hour unread or drop notices.
//
//   - Each one carries a look-by time (LookBy after it was kept). Still unread then, the conversation that answers for
//     its receiver (the lead of the receiver's space, or main: the first level above it on its custody chain) is told
//     once, in one notice per sweep for all that came due (Unread; a notice, and the receiver itself is not woken). A
//     receiver nobody answers for above it (main itself) has its sender told instead.
//   - A deferred wake the relay refuses for good (a hop cap, a round trip cut) is told to its sender, who was promised
//     the wake (WakeRefused); the message stays kept and its look-by still applies.
//   - A kept message that leaves unread, because it expired (Expired) or too many waited (Overflow), is told to its
//     sender instead of dropped silently.
//
// The assistant keeps the notes for senders (Note) with the relay state, in the same write that marks or drops the
// message, and its supervision sweep tells them (Tell), so a restart in between loses none. Each note is told once.
// This package holds the notes and the notices, the rate limits and cleaning of external quiet notes (quiet.go), and
// the per-sender wake cap that keeps a broadcast's wakes for later (fanout.go); the relay queue and its lock stay the
// assistant's.
//
//persona:layer application
package keptwatch

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// Tool marks a notice about kept messages (the relay message's tool); its sender is then the receiver of the
	// first message it names. It is Persona's own notice: refused in turn, it leaves.
	Tool = "relay_kept"
	// LookBy is how long after it was kept a message is to have been read.
	LookBy = 24 * time.Hour
	// notesMax bounds the notes waiting for a sweep; past it the oldest go.
	notesMax = 200
	// excerptMax is how much of a kept message, or of the relay's reason, a notice quotes.
	excerptMax = 120
)

// Why a kept message is told (prompts.RelayKeptItem.Why).
const (
	Unread      = "unread"
	WakeRefused = "wake_refused"
	Expired     = "expired"
	Overflow    = "overflow"
)

// WatchedSend reports whether a kept relay message is watched by keptwatch (24-hour look-by unread notice,
// expiry/overflow sender notices, and kept hand-off tracking). Explicit wake: false sends (noWake == true)
// are silent FYIs and are skipped; wake-intended conversation_send messages remain watched.
func WatchedSend(tool, from string, noWake bool) bool {
	return tool == "conversation_send" && from != "" && !noWake
}

// ShouldNotifyUnread reports whether a kept message is due for a look-by unread notice at now.
func ShouldNotifyUnread(tool, from string, noWake bool, lookBy time.Time, lookByTold bool, now time.Time) bool {
	return WatchedSend(tool, from, noWake) && !lookBy.IsZero() && !lookByTold && !now.Before(lookBy)
}

// Note is one kept message someone is to be told about: why, its receiver, its sender and the sender's title, when it
// was sent, its look-by time, the relay's reason for a refused wake, and how its words began.
type Note struct {
	why, to, from, fromTitle string
	at, lookBy               time.Time
	reason, excerpt          string
}

// NewNote is the note that the message from sent at, kept for to with its look-by time and its text, is told (why);
// reason is the relay's, for a refused wake.
func NewNote(why, to, from, fromTitle string, at, lookBy time.Time, reason, text string) Note {
	return Note{why: why, to: to, from: from, fromTitle: fromTitle, at: at, lookBy: lookBy,
		reason: textfmt.Clip(textfmt.OneLine(reason), excerptMax), excerpt: textfmt.Clip(textfmt.OneLine(text), excerptMax)}
}

// noteJSON is a Note as the relay state saves it.
type noteJSON struct {
	Why       string    `json:"why"`
	To        string    `json:"to"`
	From      string    `json:"from"`
	FromTitle string    `json:"from_title,omitempty"`
	At        time.Time `json:"at"`
	LookBy    time.Time `json:"look_by,omitzero"`
	Reason    string    `json:"reason,omitempty"`
	Excerpt   string    `json:"excerpt,omitempty"`
}

// MarshalJSON saves n with the relay state.
func (n Note) MarshalJSON() ([]byte, error) {
	return json.Marshal(noteJSON{n.why, n.to, n.from, n.fromTitle, n.at, n.lookBy, n.reason, n.excerpt})
}

// UnmarshalJSON reads a saved note.
func (n *Note) UnmarshalJSON(b []byte) error {
	var j noteJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*n = Note{j.Why, j.To, j.From, j.FromTitle, j.At, j.LookBy, j.Reason, j.Excerpt}
	return nil
}

// Left: the note's message left unread (Expired or Overflow).
func (n Note) Left() bool { return n.why == Expired || n.why == Overflow }

// UnreadEvent is the receiver of a message unread past its look-by and the work event detail that says so.
func (n Note) UnreadEvent() (string, map[string]any) {
	return n.to, map[string]any{"look_by": n.lookBy.UTC().Format(time.RFC3339)}
}

// Add is notes with n after them, the oldest dropped past notesMax.
func Add(notes []Note, n Note) []Note {
	notes = append(notes, n)
	if over := len(notes) - notesMax; over > 0 {
		notes = slices.Clone(notes[over:])
	}
	return notes
}

// Tell sends the notices a sweep owes: notes (told to their senders) and due (messages unread past their look-by,
// told to custodian(receiver), else to their senders), one notice per conversation in the order they first came, in
// the owner's language (lang, prompts' Language) and local time (loc). title is a conversation's title ("": its short
// id); send gets the conversation told, the receiver of the first message it names, and the text.
func Tell(notes, due []Note, loc *time.Location, lang string, custodian, title func(to string) string,
	send func(to, about, text string)) {
	tell := map[string][]Note{}
	var order []string
	add := func(to string, n Note) {
		if to == "" || to == n.to {
			return
		}
		if _, ok := tell[to]; !ok {
			order = append(order, to)
		}
		tell[to] = append(tell[to], n)
	}
	for _, n := range notes {
		add(n.from, n)
	}
	for _, n := range due {
		holder := custodian(n.to)
		if holder == "" || holder == n.to {
			holder = n.from // nobody answers for the receiver above it: its sender looks again
		}
		add(holder, n)
	}
	for _, to := range order {
		items := make([]prompts.RelayKeptItem, 0, len(tell[to]))
		for _, n := range tell[to] {
			item := prompts.RelayKeptItem{Why: n.why, To: n.to, ToTitle: textfmt.FirstNonEmpty(title(n.to), textfmt.Short(n.to)),
				FromTitle: n.fromTitle, At: n.at.In(loc).Format("01-02 15:04"), Reason: n.reason, Excerpt: n.excerpt}
			if !n.lookBy.IsZero() {
				item.LookBy = n.lookBy.In(loc).Format("01-02 15:04")
			}
			items = append(items, item)
		}
		send(to, tell[to][0].to, prompts.RenderRelayKept(prompts.RelayKept{Language: lang, Items: items}))
	}
}
