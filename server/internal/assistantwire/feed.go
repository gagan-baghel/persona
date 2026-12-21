package assistantwire

import (
	"encoding/json"
	"time"
)

// FeedItem is one item the hub inserted into an assistant conversation. Clients merge it with the transcript by At.
type FeedItem struct {
	ID           string    `json:"id"`
	Conversation string    `json:"conversation"`
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"`
	Ref          string    `json:"ref,omitempty"`
	// TodoWriteSeq is the to-do write high-water mark when this task or plan item was published; older hubs omit it.
	TodoWriteSeq uint64          `json:"todo_write_seq,omitempty"`
	Body         json.RawMessage `json:"body,omitempty"`
}

// FeedView identifies a live view card. Ref is the view ID.
const FeedView = "view"

// FeedNotice is the kind of a line the hub writes into a conversation. Its ref is the to-do id for a task notice, and
// its body is a FeedNoticeBody. The web reads it in web/src/lib/feed.ts (feedNotice).
const FeedNotice = "notice"

// FeedNoticeBody is a notice's body.
type FeedNoticeBody struct {
	Text string `json:"text"`
}

// FeedReportBody is the payload of a supervisor's task report.
type FeedReportBody struct {
	Kind     string   `json:"kind"`
	Text     string   `json:"text"`
	Evidence []string `json:"evidence,omitempty"`
	Step     int      `json:"step,omitempty"`
	Steps    int      `json:"steps,omitempty"`
	// Later marks a question deferred without waking the supervisor.
	Later bool `json:"later,omitempty"`
}

// FeedAnsweredBody is the body of a line of kind "answered", the conversation's record of a task's card the user dealt
// with (internal/assistant/cardanswer.FeedBody writes it): a line for the collapsed row, and every question with its
// answer in full for when the row is opened (#1231). Question and Answer stay one clipped line each: older apps draw
// only them, and older records have nothing else.
type FeedAnsweredBody struct {
	Question string             `json:"question"`
	Answer   string             `json:"answer"`
	Items    []FeedAnsweredItem `json:"items,omitempty"`
	// By is "assistant" when the assistant answered for the user (internal/assistant/delegate.go), with Reason; Answer
	// says so too, for the apps that draw only it.
	By     string `json:"by,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// FeedAnsweredItem is one question of a card and what the user answered, newlines kept. Answer is empty when there is
// nothing to say beyond the summary (a dismissed card's questions say "ignored" themselves).
type FeedAnsweredItem struct {
	Question string `json:"question"`
	Answer   string `json:"answer,omitempty"`
}

// FeedEventType identifies a conversation feed broadcast.
type FeedEventType string

const FeedItemChanged FeedEventType = "assistant_feed"

// FeedEvent carries an inserted or updated item to the clients watching a conversation.
type FeedEvent struct {
	Conversation string        `json:"conversation"`
	Item         FeedItem      `json:"item"`
	Type         FeedEventType `json:"type"`
}

// TaskCard is a stable rendering slot for a task's plan, progress and completion.
// The feed remains an immutable audit log. These are upserts for the events in
// this response, not a replacement list; an empty page never deletes a card.
type TaskCard struct {
	ID        string    `json:"id"`
	TodoID    string    `json:"todo_id,omitempty"`
	PlanID    string    `json:"plan_id,omitempty"`
	Index     *int      `json:"index,omitempty"`
	At        time.Time `json:"at"`
	UpdatedAt time.Time `json:"updated_at"`
	State     string    `json:"state"`
	// Reason is why the card is in its current state when the hub knows: an admission-gate queue's waiting reason.
	// Clients that do not render it yet simply ignore the field.
	Reason    string `json:"reason,omitempty"`
	ReceiptID string `json:"receipt_id,omitempty"`
	ReportID  string `json:"report_id,omitempty"`
}
