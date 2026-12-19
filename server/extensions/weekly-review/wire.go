package weeklyreview

import "github.com/nwverse/persona/sdk/go/wire"

type wireText struct{ value string }

func (text wireText) String() string               { return text.value }
func (text wireText) MarshalText() ([]byte, error) { return []byte(text.value), nil }
func (text *wireText) UnmarshalText(data []byte) error {
	text.value = string(data)
	return nil
}

type reviewID struct{ wireText }

func weekID(id string) reviewID { return reviewID{wireText{id}} }

type reviewState struct{ wireText }

var (
	reviewStatePreparing = reviewState{wireText{"preparing"}}
	reviewStateReady     = reviewState{wireText{"ready"}}
	reviewStateFailed    = reviewState{wireText{"failed"}}
)

type reviewPageKind struct{ wireText }

var (
	reviewPageKindSummary    = reviewPageKind{wireText{"summary"}}
	reviewPageKindHighlights = reviewPageKind{wireText{"highlights"}}
	reviewPageKindDone       = reviewPageKind{wireText{"done"}}
	reviewPageKindStuck      = reviewPageKind{wireText{"stuck"}}
	reviewPageKindEffort     = reviewPageKind{wireText{"effort"}}
	reviewPageKindRhythm     = reviewPageKind{wireText{"rhythm"}}
	reviewPageKindNext       = reviewPageKind{wireText{"next"}}
	reviewPageKindSources    = reviewPageKind{wireText{"sources"}}
)

type reviewSource struct{ wireText }

var (
	reviewSourceTodos         = reviewSource{wireText{"todos"}}
	reviewSourceAssistant     = reviewSource{wireText{"assistant"}}
	reviewSourceConversations = reviewSource{wireText{"conversations"}}
	reviewSourceAgents        = reviewSource{wireText{"agents"}}
	reviewSourceChats         = reviewSource{wireText{"chats"}}
	reviewSourceKnowledge     = reviewSource{wireText{"knowledge"}}
)

type reviewUnit struct{ wireText }

var (
	reviewUnitTodos    = reviewUnit{wireText{"todos"}}
	reviewUnitMessages = reviewUnit{wireText{"messages"}}
)

type reviewItem struct {
	Text    string `json:"text"`
	Detail  string `json:"detail,omitempty"`
	Project string `json:"project,omitempty"`
	At      string `json:"at,omitempty"`
}

type reviewMeasure struct {
	Label string     `json:"label"`
	Value int        `json:"value"`
	Unit  reviewUnit `json:"unit"`
}

type reviewDay struct {
	Date  string `json:"date"`
	Hours []int  `json:"hours"`
}

type reviewSourceUse struct {
	Source reviewSource `json:"source"`
	Used   bool         `json:"used"`
	Count  int          `json:"count,omitempty"`
	Note   string       `json:"note,omitempty"`
}

type reviewPage struct {
	Kind     reviewPageKind  `json:"kind"`
	Title    string          `json:"title"`
	Lead     string          `json:"lead,omitempty"`
	Items    []reviewItem    `json:"items,omitempty"`
	More     int             `json:"more,omitempty"`
	Measures []reviewMeasure `json:"measures,omitempty"`
	Days     []reviewDay     `json:"days,omitempty"`
	Script   string          `json:"script,omitempty"`
}

type reviewData struct {
	ID        reviewID                    `json:"id"`
	State     reviewState                 `json:"state"`
	From      string                      `json:"from"`
	To        string                      `json:"to"`
	Version   int                         `json:"version"`
	Title     string                      `json:"title"`
	UpdatedAt string                      `json:"updated_at"`
	Pages     []reviewPage                `json:"pages,omitempty"`
	Sources   []reviewSourceUse           `json:"sources,omitempty"`
	Problem   string                      `json:"problem,omitempty"`
	Meeting   *reviewMeeting              `json:"meeting,omitempty"`
	Book      *wire.AppointmentBookParams `json:"book,omitempty"`
	Ring      *wire.AppointmentRingParams `json:"ring,omitempty"`
}

type reviewMeetingState struct{ wireText }

var (
	reviewMeetingStateOffered  = reviewMeetingState{wireText{"offered"}}
	reviewMeetingStateBooked   = reviewMeetingState{wireText{"booked"}}
	reviewMeetingStateDocument = reviewMeetingState{wireText{"document"}}
	reviewMeetingStateSkipped  = reviewMeetingState{wireText{"skipped"}}
)

type reviewMeeting struct {
	Reference wire.AppointmentRef `json:"appointment_ref,omitempty"`
	State     reviewMeetingState  `json:"state"`
	Slots     []string            `json:"slots,omitempty"`
	At        string              `json:"at,omitempty"`
	TodoID    string              `json:"todo_id,omitempty"`
	Minutes   int                 `json:"minutes"`
	Call      reviewMeetingCall   `json:"call,omitzero"`
}

type reviewMeetingChoice struct{ wireText }

var (
	reviewMeetingChoiceSlot     = reviewMeetingChoice{wireText{"slot"}}
	reviewMeetingChoiceDocument = reviewMeetingChoice{wireText{"document"}}
	reviewMeetingChoiceSkip     = reviewMeetingChoice{wireText{"skip"}}
	reviewMeetingChoiceCall     = reviewMeetingChoice{wireText{"call"}}
)

type reviewMeetingCall struct{ wireText }

var (
	reviewMeetingCallRinging  = reviewMeetingCall{wireText{"ringing"}}
	reviewMeetingCallAnswered = reviewMeetingCall{wireText{"answered"}}
	reviewMeetingCallMissed   = reviewMeetingCall{wireText{"missed"}}
	reviewMeetingCallEnded    = reviewMeetingCall{wireText{"ended"}}
	reviewMeetingCallNotified = reviewMeetingCall{wireText{"notified"}}
)

type reviewMeetingPick struct {
	Choice   reviewMeetingChoice        `json:"choice"`
	At       string                     `json:"at,omitempty"`
	Preview  bool                       `json:"preview,omitempty"`
	Approval wire.AppointmentApprovalID `json:"approval_id,omitempty"`
}

type reviewSummary struct {
	ID        reviewID    `json:"id"`
	State     reviewState `json:"state"`
	From      string      `json:"from"`
	To        string      `json:"to"`
	Version   int         `json:"version"`
	Title     string      `json:"title"`
	UpdatedAt string      `json:"updated_at"`
}

type reviewList struct {
	Reviews []reviewSummary `json:"reviews"`
}

type reviewSettings struct {
	Enabled bool                  `json:"enabled"`
	Weekday int                   `json:"weekday"`
	Time    string                `json:"time"`
	Sources reviewSettingsSources `json:"sources"`
	Call    reviewCallMode        `json:"call,omitzero"`
}

type reviewCallMode struct{ wireText }

var (
	reviewCallModeRing   = reviewCallMode{wireText{"ring"}}
	reviewCallModeNotify = reviewCallMode{wireText{"notify"}}
)

func (mode reviewCallMode) Valid() bool {
	switch mode {
	case reviewCallModeRing, reviewCallModeNotify:
		return true
	}
	return false
}

type reviewSettingsSources struct {
	Todos         bool `json:"todos"`
	Assistant     bool `json:"assistant"`
	Conversations bool `json:"conversations"`
	Agents        bool `json:"agents"`
	Chats         bool `json:"chats"`
	Knowledge     bool `json:"knowledge"`
}
