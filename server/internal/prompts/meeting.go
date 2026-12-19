package prompts

import (
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// The answers Persona gives during a meeting it attends (meeting/, docs/assistant/meeting-minutes.md "What the hub
// gives the answering model"): one model call with no tools. The system prompt follows the material policy; the input holds only the
// meeting material the caller built (kb.MeetingMaterial), every text of it other people's words.

// MeetingAnswer is the system prompt of an answer (meeting/answer): it takes the owner's name, today's date in
// the user's zone, the answer's language (a BCP 47 tag) and whether earlier meetings may be used, never the
// assistant's notes, memory or snapshot.
type MeetingAnswer struct {
	Owner, Today, Language string
	Assistant              string // what the owner calls the assistant; "" is Persona
	EarlierAvailable       bool
	// Captions: the question is a caption that named the assistant (a meeting bot without the meeting's audio), answered
	// only when it speaks to the assistant; otherwise question and answer stay empty.
	Captions bool
}

func RenderMeetingAnswer(d MeetingAnswer) string { return render("meeting/answer", d) }

// MeetingAnswerInput is the material of one answer (meeting/answer_input). Lines are this meeting's live sentences so
// far, Asks the questions already answered in it, Photos the words of the photos taken in it, Earlier the earlier
// meetings' minutes. Question is the typed one; without it the question is in Heard, the lines of the 45 seconds
// before the tap at HeardAt. Times are clock strings from the recording's start; the caller puts every text on one
// line.
type MeetingAnswerInput struct {
	Title, Language   string
	Calendar          *MeetingCalendar
	Lines             []MeetingLine
	Asks              []MeetingQA
	Photos            []MeetingPhoto
	EarlierAvailable  bool
	Earlier           []MeetingEarlier
	Question, HeardAt string
	Heard             []MeetingLine
}

// MeetingCalendar is the phone's calendar hint of this meeting.
type MeetingCalendar struct {
	Title, Location string
	Attendees       []string
}

// MeetingLine is a live sentence and when it was said.
type MeetingLine struct{ At, Text string }

// MeetingQA is a question already answered in this meeting.
type MeetingQA struct{ Question, Answer string }

// MeetingPhoto is the words of a photo taken in the meeting, never the image: its number, its time in the meeting, the
// owner's caption, the text the phone recognized in it and the room's note on it (each "" when there is none).
type MeetingPhoto struct {
	N                       int
	At, Caption, Text, Note string
}

// MeetingEarlier is an earlier meeting's minutes (its id is what the answer's sources name).
type MeetingEarlier struct {
	ID, Title, When string
	Attendees       []string
	Points          []MeetingPoint
	Decisions, Open []string
	Actions         []MeetingAction
	Projects        []MeetingProject
}

// MeetingPoint is a point of earlier minutes and who made it.
type MeetingPoint struct{ Text, Who string }

// MeetingAction is an action item of earlier minutes as said; Todo is its to-do's state: open, done, suggestion (never
// made a to-do) or "" (not known).
type MeetingAction struct{ Who, What, By, DueDate, Todo string }

// MeetingProject is a project an earlier meeting belongs to: its slug (what the answer's sources name), name and status.
type MeetingProject struct{ Slug, Name, Status string }

func RenderMeetingAnswerInput(in MeetingAnswerInput) string {
	return render("meeting/answer_input", in)
}

// MeetingRoomClaudeMD is a meeting room's CLAUDE.md (meeting/room_claude): the owner's name and the meeting's language,
// nothing else of the owner's. Lean: a room started with lean batches (#8253), told that batches come every two minutes
// and show the lists only now and then, and to read the newest lines before answering about what was just said.
type MeetingRoomClaudeMD struct {
	Owner, Language string
	Assistant       string // what the owner calls the assistant; "" is Persona
	Lean            bool
	WebSearch       bool
	WebRead         bool
}

func RenderMeetingRoomClaudeMD(d MeetingRoomClaudeMD) string { return render("meeting/room_claude", d) }

// MeetingRoomHeader is a room's first message (meeting/room_header): the upload's title and calendar hint, when it
// started (the user's zone), its language and the room's role.
type MeetingRoomHeader struct {
	Title, Started, Language, Role string
	Calendar                       *MeetingCalendar
}

func RenderMeetingRoomHeader(d MeetingRoomHeader) string { return render("meeting/room_header", d) }

// MeetingRoomRole tells a meeting's room its role (meeting/room_role): the meeting's title and the role now, worded as
// the header words it; Why, for a participant the meeting bot cannot let speak now, the reason (a
// recordingwire.SpeakUnavailable value); Changed when it was told another role before.
type MeetingRoomRole struct {
	Title, Role, Why string
	Changed          bool
}

func RenderMeetingRoomRole(d MeetingRoomRole) string { return render("meeting/room_role", d) }

// MeetingRoomHeard is a heard question for the room (meeting/room_heard): the lines before the tap at At.
type MeetingRoomHeard struct {
	Owner, At string
	Lines     []MeetingLine
	// Captions: the last line is a caption that named Persona, answered only when it speaks to Persona; the room
	// replies MeetingNoAnswer alone otherwise.
	Captions bool
}

// MeetingRoomSpeech is a question a continuous (online) meeting call hands the room (meeting/room_speech): said aloud
// by anyone in the meeting, so never the owner's own. Question goes in word for word.
type MeetingRoomSpeech struct {
	Question string
}

func RenderMeetingRoomSpeech(d MeetingRoomSpeech) string { return render("meeting/room_speech", d) }

// meetingSpeechKindRe is the attribute of meeting/room_speech's block.
var meetingSpeechKindRe = lazyre.New(`\bkind="meeting-speech"`)

// IsMeetingRoomSpeech: text is a question RenderMeetingRoomSpeech wrapped, one of its leading context blocks is
// meeting/room_speech's. The block only takes trust away (the message reads as a heard question, not the owner's), so
// the owner typing one themselves costs them nothing but their own message's standing.
func IsMeetingRoomSpeech(text string) bool {
	blocks, _ := compat.FindLeadingContextBlocks(text)
	for _, b := range blocks {
		if meetingSpeechKindRe.MatchString(b.Attrs()) {
			return true
		}
	}
	return false
}

// MeetingNoAnswer is a room's whole reply to a caption question that was not for Persona.
const MeetingNoAnswer = "NO_ANSWER"

func RenderMeetingRoomHeard(d MeetingRoomHeard) string {
	return render("meeting/room_heard", struct {
		MeetingRoomHeard
		NoAnswer string
	}{d, MeetingNoAnswer})
}

// MeetingRoomPhoto is the text that goes into the room with a photo, the image beside it (meeting/room_photo): its
// number, its time in the meeting, the owner's caption and the text the phone recognized in it.
type MeetingRoomPhoto struct {
	N                 int
	At, Caption, Text string
}

func RenderMeetingRoomPhoto(d MeetingRoomPhoto) string { return render("meeting/room_photo", d) }

// MeetingRoomPhotoWithdrawn tells the room that photo N was deleted after it went in (meeting/room_photo_withdrawn).
type MeetingRoomPhotoWithdrawn struct{ N int }

func RenderMeetingRoomPhotoWithdrawn(d MeetingRoomPhotoWithdrawn) string {
	return render("meeting/room_photo_withdrawn", d)
}

// MeetingRoomArtifact is the text that goes into the room when a shared meeting material arrives or is
// updated (meeting/room_artifact): its number, kind, source, time, sharer, title, URL, extracted text
// (bounded inline), caption, note, and unreadable reason. Lang is "en", "zh-Hans", or "ja".
type MeetingRoomArtifact struct {
	Lang             string
	N                int
	Kind, Source, At string
	Sharer, Title    string
	URL, Content     string
	Caption, Note    string
	UnreadableReason string
	Updated          bool
	Truncated        bool
}

func RenderMeetingRoomArtifact(d MeetingRoomArtifact) string {
	return render("meeting/room_artifact", d)
}

// MeetingRoomArtifactListItem is one entry in the meeting_artifacts list view (meeting/room_artifact_list).
type MeetingRoomArtifactListItem struct {
	N                int
	Kind, Source, At string
	Status           string
	Sharer           string
	Title, URL       string
	Caption, Note    string
	UnreadableReason string
	Preview          string
	FullRunes        int // > 0 when Preview is clipped from a longer stored body
}

// MeetingRoomArtifactList is the list view returned by meeting_artifacts without n (meeting/room_artifact_list):
// each entry renders inside its own <persona-context> block with attr on attributes and ctx on bodies.
type MeetingRoomArtifactList struct {
	Lang  string
	Items []MeetingRoomArtifactListItem
}

func RenderMeetingRoomArtifactList(d MeetingRoomArtifactList) string {
	return render("meeting/room_artifact_list", d)
}

// MeetingRoomArtifactFull is the full stored view of one shared artifact returned by meeting_artifacts(n=...)
// (meeting/room_artifact_full): every attribute passes through attr and every body field through ctx.
type MeetingRoomArtifactFull struct {
	Lang             string
	N                int
	Kind, Source, At string
	Status           string
	Sharer           string
	Title, URL       string
	Caption, Note    string
	UnreadableReason string
	Content          string
}

func RenderMeetingRoomArtifactFull(d MeetingRoomArtifactFull) string {
	return render("meeting/room_artifact_full", d)
}

// MeetingRoomReadDoc is the read-only document returned by meeting_read_doc (meeting/room_read_doc):
// every attribute passes through attr and every body field through ctx.
type MeetingRoomReadDoc struct {
	Lang             string
	Title, URL       string
	UnreadableReason string
	Content          string
}

func RenderMeetingRoomReadDoc(d MeetingRoomReadDoc) string {
	return render("meeting/room_read_doc", d)
}

// MeetingJustMe is a Just me message to the main chat (meeting/just_me): the meeting's title and calendar title (its
// data), the recording, the time in the meeting, then the owner's text.
type MeetingJustMe struct {
	Title, Calendar, RecordingID, At, Text string
}

func RenderMeetingJustMe(d MeetingJustMe) string { return render("meeting/just_me", d) }

// MeetingFollowupSeed is a follow-up's first message (meeting/followup_seed): the meeting's material, then the owner's
// text. Topics and Highlights are the room's topics and highlights of the meeting (a highlight's At its time from the
// start, as the transcript's). Photos are the listed photos with a caption or recognized text (PhotosCut: some of the
// texts were cut), Notes those with the room's note on them, which belong to the room thread. Transcript is the
// transcript of record (Cut: its start and end only); a trimmed recording has none, nor photos, a thread or
// highlights.
type MeetingFollowupSeed struct {
	Title, Calendar, Started, RecordingID string
	PrivateSet, Private                   bool
	Minutes                               string
	Topics                                []MeetingTopic
	Highlights                            []MeetingHighlight
	Photos                                []MeetingPhoto
	PhotosCut                             bool
	Thread                                []MeetingQA
	Notes                                 []MeetingPhoto
	Transcript                            string
	Cut, Trimmed                          bool
	Text                                  string
}

func RenderMeetingFollowupSeed(d MeetingFollowupSeed) string {
	return render("meeting/followup_seed", d)
}

// MeetingHandoff is a meeting handed to an Agent after it (meeting/handoff, #8852): its name, calendar title, start,
// minutes (Markdown) and, when the owner asked, its transcript (Cut: its middle left out); Text is the owner's line.
type MeetingHandoff struct {
	Title, Calendar, Started string
	Minutes                  string
	Transcript               string
	Cut                      bool
	Text                     string
}

func RenderMeetingHandoff(d MeetingHandoff) string {
	return render("meeting/handoff", d)
}
