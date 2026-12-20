package materialalgo

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/echo"
	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// Upload limits, copied verbatim from recordingwire so the pure rule has one
// home in the extension (the host keeps its own identical wire constants).
const (
	// MaxUploadSegments is the most segments one upload may carry.
	MaxUploadSegments = 20000
	// MaxUploadTextBytes caps the summed trimmed segment text in bytes.
	MaxUploadTextBytes = 4 << 20

	// MaxCalendarTitle bounds a calendar title or location in runes.
	MaxCalendarTitle = 200
	// MaxCalendarAttendees bounds the attendee list.
	MaxCalendarAttendees = 100
	// MaxCalendarName bounds one attendee or participant name in runes.
	MaxCalendarName = 100

	// MaxPart is the largest all-day part number.
	MaxPart = 99

	// MaxOneLineRunes is the rune cap of an upload title and bookmark label.
	MaxOneLineRunes = 200
)

// Recording kinds (mirror recordingwire's closed set).
const (
	KindNote    = "note"
	KindMeeting = "meeting"
	KindDay     = "day"
)

// DeviceLark is the device value for a meeting captured server-side by the
// Lark bot.
const DeviceLark = "lark"

// CaptureKindLark is the only accepted capture kind.
const CaptureKindLark = "lark"

// ErrBadUpload wraps what is wrong with an upload. Its message is identical to
// the writers' recordingwire.ErrBadRecording ("invalid recording") so the host
// can bridge the error back with the same text and errors.Is target.
var ErrBadUpload = errors.New("invalid recording")

func badUpload(f string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadUpload, fmt.Sprintf(f, a...))
}

// The upload shapes are the wire contract types, aliased so callers name them
// as materialalgo.Upload and friends. The named identifier/kind types are
// aliased too for the conversions the normalization performs.
type (
	Segment          = matwire.Segment
	SpokenSpan       = matwire.SpokenSpan
	Calendar         = matwire.Calendar
	UploadKind       = matwire.UploadKind
	CaptureKind      = matwire.CaptureKind
	CaptureMeetingID = matwire.CaptureMeetingID
	CaptureBotID     = matwire.CaptureBotID
	CaptureCardID    = matwire.CaptureCardID
	CaptureChatID    = matwire.CaptureChatID
	CaptureOwnerID   = matwire.CaptureOwnerID
	Capture          = matwire.Capture
	Upload           = matwire.Upload
)

// CleanUpload checks an upload and puts its segments in order (empty ones
// dropped). It is byte-for-byte the writers' cleanUpload rule: the same
// validation order, messages and mutations. Ported verbatim (Wave B2-5c,
// Tracking #34719).
func CleanUpload(u *Upload) error {
	if u.Revision <= 0 {
		return badUpload("revision must be > 0")
	}
	if u.StartedAt.IsZero() {
		return badUpload("started_at is required")
	}
	// computer: a meeting recorded on the web or the desktop app (#20818's web side), which transcribes on the hub;
	// lark: a meeting captured server-side by the Feishu / Lark bot, handled like computer in hub mode.
	if u.Device != "phone" && u.Device != "watch" && u.Device != "computer" && u.Device != DeviceLark {
		return badUpload("device must be phone, watch, computer or lark")
	}
	// A day upload over the limits is day_full, not refused here: the hub's count goes with it (recording_day.go).
	day := strings.EqualFold(strings.TrimSpace(string(u.Kind)), KindDay)
	if len(u.Segments) > MaxUploadSegments {
		if !day {
			return badUpload("at most %d segments", MaxUploadSegments)
		}
		u.DayFull = true
	}
	u.Next = len(u.Segments)
	// A fresh slice: the caller's upload (its Segments' backing array) is never changed.
	segs := make([]Segment, 0, len(u.Segments))
	total := 0
	for i, sg := range u.Segments {
		sg.Text = strings.TrimSpace(sg.Text)
		sg.N = 0
		if day {
			sg.N = i + 1    // its position, empty ones counted
			sg.Echo = false // Persona never speaks in an all-day recording
		}
		if sg.Text == "" {
			continue
		}
		total += len(sg.Text)
		segs = append(segs, sg)
	}
	if total > MaxUploadTextBytes {
		if !day {
			return badUpload("the transcript is over %d bytes", MaxUploadTextBytes)
		}
		u.DayFull = true
	}
	sortSegments(segs)
	u.Segments = segs
	u.Bookmarks = slices.Clone(u.Bookmarks)
	if day {
		u.Spoken = nil
	}
	// Persona's echo: the phone's mark, or the same rule against the stretches it says Persona spoke in.
	markEcho(u.Segments, u.Spoken)
	sortBookmarks(u.Bookmarks)
	u.Title = clipOneLine(strings.Join(strings.Fields(u.Title), " "), MaxOneLineRunes)
	u.Language = strings.TrimSpace(u.Language)
	u.Kind = UploadKind(strings.ToLower(strings.TrimSpace(string(u.Kind))))
	switch u.Kind {
	case "", KindNote:
		u.Kind = KindNote
	case KindMeeting:
	case KindDay:
		return CleanUploadDay(u)
	default:
		return badUpload("kind must be meeting, note or day")
	}
	if u.Capture != nil {
		c := *u.Capture
		c.Kind = CaptureKind(strings.ToLower(strings.TrimSpace(string(c.Kind))))
		if c.Kind != CaptureKindLark {
			return badUpload("capture kind must be lark")
		}
		c.MeetingID = CaptureMeetingID(strings.TrimSpace(string(c.MeetingID)))
		c.MeetingNo = strings.TrimSpace(c.MeetingNo)
		c.BotOpenID = CaptureBotID(strings.TrimSpace(string(c.BotOpenID)))
		c.PageToken = strings.TrimSpace(c.PageToken)
		c.CardMessageID = CaptureCardID(strings.TrimSpace(string(c.CardMessageID)))
		c.CardChatID = CaptureChatID(strings.TrimSpace(string(c.CardChatID)))
		c.Owner = CaptureOwnerID(strings.TrimSpace(string(c.Owner)))
		c.Participants = CleanNames(c.Participants)
		if !c.JoinedAt.IsZero() {
			c.JoinedAt = c.JoinedAt.UTC()
		}
		if !c.OwnerAskedAt.IsZero() {
			c.OwnerAskedAt = c.OwnerAskedAt.UTC()
		}
		u.Capture = &c
	}
	u.Day, u.TZ, u.Part, u.Coverage = "", "", 0, nil // a day recording's only
	return CleanUploadCalendar(u)
}

func sortSegments(segs []Segment) {
	slices.SortStableFunc(segs, func(a, b Segment) int {
		if a.Start < b.Start {
			return -1
		}
		if a.Start > b.Start {
			return 1
		}
		return 0
	})
}

func sortBookmarks(b []TranscriptBookmark) {
	slices.SortStableFunc(b, func(a, b TranscriptBookmark) int {
		if a.At < b.At {
			return -1
		}
		if a.At > b.At {
			return 1
		}
		return 0
	})
}

// markEcho marks the segments that are Persona's echo by spans; a segment the
// phone marked stays marked.
func markEcho(segs []Segment, spans []SpokenSpan) {
	if len(spans) == 0 {
		return
	}
	es := make([]echo.Span, len(spans))
	for i, sp := range spans {
		es[i] = echo.Span{Start: sp.Start, End: sp.End, Text: sp.Text}
	}
	for i := range segs {
		if !segs[i].Echo {
			segs[i].Echo = echo.IsEcho(segs[i].Start, segs[i].End, segs[i].Text, es)
		}
	}
}

// CleanUploadCalendar trims the calendar hint, dropping it when it says nothing.
func CleanUploadCalendar(u *Upload) error {
	if u.Calendar == nil {
		return nil
	}
	c := *u.Calendar
	c.Title, c.Location = strings.Join(strings.Fields(c.Title), " "), strings.Join(strings.Fields(c.Location), " ")
	if len([]rune(c.Title)) > MaxCalendarTitle || len([]rune(c.Location)) > MaxCalendarTitle {
		return badUpload("calendar title and location are at most %d characters", MaxCalendarTitle)
	}
	if len(c.Attendees) > MaxCalendarAttendees {
		return badUpload("at most %d calendar attendees", MaxCalendarAttendees)
	}
	var names []string
	for _, n := range c.Attendees {
		n = strings.Join(strings.Fields(n), " ")
		if len([]rune(n)) > MaxCalendarName {
			return badUpload("a calendar attendee is at most %d characters", MaxCalendarName)
		}
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	c.Attendees = names
	if c.Title == "" && c.Location == "" && len(c.Attendees) == 0 {
		u.Calendar = nil
	} else {
		u.Calendar = &c
	}
	return nil
}

// CleanNames is names on one line each, without empty, repeated or overlong
// ones (over MaxCalendarName characters), at most MaxCalendarAttendees: a
// meeting platform's participants, never a reason to refuse the upload.
func CleanNames(names []string) []string {
	var out []string
	for _, n := range names {
		n = strings.Join(strings.Fields(n), " ")
		if n != "" && len([]rune(n)) <= MaxCalendarName && !slices.Contains(out, n) && len(out) < MaxCalendarAttendees {
			out = append(out, n)
		}
	}
	return out
}

// CleanUploadDay checks a day upload's own fields: day a real YYYY-MM-DD, tz an
// IANA zone (the owner's when empty), part 1–99 (1 when absent), the coverage
// mended. The calendar hint is dropped: a day recording is never a meeting.
func CleanUploadDay(u *Upload) error {
	u.Day, u.TZ = strings.TrimSpace(u.Day), strings.TrimSpace(u.TZ)
	if !ValidDay(u.Day) {
		return badUpload("day must be a date, YYYY-MM-DD")
	}
	if u.TZ != "" && !validZone(u.TZ) {
		return badUpload("tz must be an IANA time zone")
	}
	switch {
	case u.Part == 0:
		u.Part = 1
	case u.Part < 1 || u.Part > MaxPart:
		return badUpload("part must be 1 to 99")
	}
	c, err := MendCoverage(u.Coverage)
	if err != nil {
		return err
	}
	u.Coverage, u.Calendar = c, nil
	return nil
}

// ValidDay reports whether s is a calendar date written YYYY-MM-DD.
func ValidDay(s string) bool {
	d, err := time.Parse(time.DateOnly, s)
	return err == nil && d.Format(time.DateOnly) == s
}

// validZone reports whether name is an IANA time zone the hub accepts. It
// mirrors recordingwire.DayLocation's rejection of "" and "Local".
func validZone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}
