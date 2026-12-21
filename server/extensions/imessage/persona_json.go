package imessage

import (
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
)

// The read tools' answers as JSON, for source subscriptions (CallJSON, docs/extensions/subscriptions.md
// "Existing connectors"): an object with one top-level list, whose items carry the names a recipe maps (id, thread,
// title, sender, time, body). Codes are masked as in the text the models read (persona.go); people's names and
// handles are the same as there, and nothing the user did not hand to Persona is read.

type chatJSON struct {
	// ID is the chat's and its latest message's time: each new latest message is a new item, one row a chat
	// (thread) in the Inbox.
	ID      string          `json:"id"`
	Thread  string          `json:"thread"` // the chat's id, for imessage_read
	Title   string          `json:"title"`  // the chat's name
	Group   bool            `json:"group,omitempty"`
	Members []reader.Person `json:"members"` // the others
	Time    string          `json:"time"`    // of its latest message
	FromMe  bool            `json:"from_me,omitempty"`
	Unread  int             `json:"unread,omitempty"`
	Body    string          `json:"body,omitempty"` // its latest message's start
}

type chatsJSON struct {
	More   bool       `json:"more"`
	Before string     `json:"before,omitempty"` // for the older ones
	Chats  []chatJSON `json:"chats"`
}

func chatsData(page reader.ChatsPage) chatsJSON {
	out := chatsJSON{More: page.More, Before: page.Before, Chats: make([]chatJSON, 0, len(page.Chats))}
	for _, ch := range page.Chats {
		id := string(ch.ID)
		if !ch.Last.IsZero() {
			id += "@" + ch.Last.UTC().Format(time.RFC3339Nano)
		}
		out.Chats = append(out.Chats, chatJSON{ID: id, Thread: string(ch.ID), Title: ch.Name, Group: ch.Group, Members: members(ch),
			Time: rfc3339(ch.Last), FromMe: ch.FromMe, Unread: ch.Unread, Body: reader.MaskCodes(ch.Preview)})
	}
	return out
}

func members(ch reader.Chat) []reader.Person {
	if ch.Members == nil {
		return []reader.Person{}
	}
	return ch.Members
}

type messageJSON struct {
	ID          string              `json:"id"`
	Thread      string              `json:"thread"` // the chat's id
	Title       string              `json:"title"`  // the chat's name
	Kind        string              `json:"kind"`   // message | event (a line about the group)
	Sender      string              `json:"sender,omitempty"`
	Handle      string              `json:"handle,omitempty"`
	FromMe      bool                `json:"from_me,omitempty"`
	Time        string              `json:"time"`
	Body        string              `json:"body,omitempty"`
	Attachments []reader.Attachment `json:"attachments,omitempty"`
	ReplyTo     string              `json:"reply_to,omitempty"`
	Edited      bool                `json:"edited,omitempty"`
	Unsent      bool                `json:"unsent,omitempty"`
	Undecoded   bool                `json:"undecoded,omitempty"`
}

func messageData(m reader.Message, ch reader.Chat) messageJSON {
	out := messageJSON{ID: string(m.ID), Thread: string(ch.ID), Title: ch.Name, Kind: string(m.Kind), FromMe: m.FromMe, Time: rfc3339(m.At),
		Body: reader.MaskCodes(m.Text), Attachments: m.Attachments, ReplyTo: reader.MaskCodes(m.ReplyTo), Edited: m.Edited, Unsent: m.Unsent,
		Undecoded: m.Undecoded}
	if !m.FromMe && m.Sender != nil {
		out.Sender, out.Handle = reader.DisplayName(*m.Sender), m.Sender.Handle
	}
	return out
}

type chatInfoJSON struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Group   bool            `json:"group,omitempty"`
	Members []reader.Person `json:"members"`
}

type messagesJSON struct {
	Chat     chatInfoJSON  `json:"chat"`
	More     bool          `json:"more"`
	Before   string        `json:"before,omitempty"` // for the older ones
	Messages []messageJSON `json:"messages"`         // oldest first
}

func messagesData(page reader.MessagesPage) messagesJSON {
	ch := page.Chat
	out := messagesJSON{Chat: chatInfoJSON{ID: string(ch.ID), Name: ch.Name, Group: ch.Group, Members: members(ch)}, More: page.More,
		Before: page.Before, Messages: make([]messageJSON, 0, len(page.Messages))}
	for _, m := range page.Messages {
		out.Messages = append(out.Messages, messageData(m, ch))
	}
	return out
}

type hitsJSON struct {
	Hits []messageJSON `json:"hits"` // newest first
}

func hitsData(list []reader.Hit) hitsJSON {
	out := hitsJSON{Hits: make([]messageJSON, 0, len(list))}
	for _, h := range list {
		out.Hits = append(out.Hits, messageData(h.Message, h.Chat))
	}
	return out
}

// rfc3339 is t in RFC 3339, UTC; "" for none.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// The existing inbox_things feed includes started_at even for a zero time.
// The SDK omits it on the connector RPC. Keep the subscription shape stable
// and expose only the two fields used by Messages.
type subscriptionExtra struct {
	StartedAt time.Time `json:"started_at"`
	RuleTier  string    `json:"rule_tier,omitempty"`
}

type subscriptionRow struct {
	wire.ConnectorInboxThing
	Extra *subscriptionExtra `json:"extra,omitempty"`
}

func subscriptionRows(things []wire.ConnectorInboxThing) []subscriptionRow {
	rows := make([]subscriptionRow, len(things))
	for i, t := range things {
		rows[i].ConnectorInboxThing = t
		if t.Extra != nil {
			rows[i].Extra = &subscriptionExtra{StartedAt: t.Extra.StartedAt, RuleTier: t.Extra.RuleTier}
		}
	}
	return rows
}
