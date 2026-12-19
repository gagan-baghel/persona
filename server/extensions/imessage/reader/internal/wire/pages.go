// Package wire defines the JSON results returned by the Messages reader.
// The host can decode them with its own connector contract.
//
//persona:layer contract
package wire

import "time"

type (
	ChatID         string
	MessageID      string
	MessageKind    string
	AttachmentKind string
	State          string
	Failure        string
)

// Status describes access to this Mac's Messages data.
type Status struct {
	State State    `json:"status"`
	Error Failure  `json:"error,omitempty"`
	Guide []string `json:"guide,omitempty"`
	Via   string   `json:"via,omitempty"`
}

// Person is someone in a conversation: their number or address, and their name in this Mac's contacts.
type Person struct {
	Handle string `json:"handle"`
	Name   string `json:"name,omitempty"`
}

// Chat is a conversation as the list shows it.
type Chat struct {
	ID       ChatID    `json:"id"`
	Name     string    `json:"name"`
	Group    bool      `json:"group,omitempty"`
	Members  []Person  `json:"members"` // the others; for a one-to-one chat, the one
	Services []string  `json:"services"`
	Last     time.Time `json:"last"`
	Preview  string    `json:"preview,omitempty"`
	FromMe   bool      `json:"from_me,omitempty"` // the last message is the user's
	Unread   int       `json:"unread,omitempty"`
}

// Message is one message, or a line about the group (Kind event).
type Message struct {
	ID          MessageID    `json:"id"`
	At          time.Time    `json:"at"`
	Kind        MessageKind  `json:"kind"` // message | event
	FromMe      bool         `json:"from_me,omitempty"`
	Sender      *Person      `json:"sender,omitempty"` // who wrote it, when not the user
	Text        string       `json:"text,omitempty"`
	Service     string       `json:"service,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	ReplyTo     string       `json:"reply_to,omitempty"` // the start of the message it answers
	Edited      bool         `json:"edited,omitempty"`
	Unsent      bool         `json:"unsent,omitempty"`
	Unread      bool         `json:"unread,omitempty"`
	// Undecoded: the text is archived in a form this reader does not understand; the app says so.
	Undecoded bool `json:"undecoded,omitempty"`
}

// Attachment is described, not copied: its file stays on the Mac.
type Attachment struct {
	Kind AttachmentKind `json:"kind"` // image | video | audio | file
	Name string         `json:"name,omitempty"`
	Mime string         `json:"mime,omitempty"`
	Size int64          `json:"size,omitempty"`
}

// ChatsPage is a page of conversations, newest first; Before asks for the next one.
type ChatsPage struct {
	Chats  []Chat `json:"chats"`
	More   bool   `json:"more,omitempty"`
	Before string `json:"before,omitempty"`
}

// MessagesPage is a page of one conversation's messages, oldest first; Before asks for the older ones.
type MessagesPage struct {
	Chat     Chat      `json:"chat"`
	Messages []Message `json:"messages"`
	More     bool      `json:"more,omitempty"`
	Before   string    `json:"before,omitempty"`
}

// Batch is one conversation's new messages in a Changes page, oldest first.
type Batch struct {
	Chat     Chat      `json:"chat"`
	Messages []Message `json:"messages"`
}

// ChangesPage is what came in after a cursor (a message ROWID), and the cursor to go on from.
type ChangesPage struct {
	Batches []Batch `json:"batches"`
	Next    string  `json:"next"`
	More    bool    `json:"more,omitempty"`
}

// Hit is a message a search found, with its conversation.
type Hit struct {
	Chat    Chat    `json:"chat"`
	Message Message `json:"message"`
}
