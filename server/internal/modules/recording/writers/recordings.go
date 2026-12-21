package writers

import (
	"slices"
	"sort"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/materialalgo"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Limits of one upload.
const (
	maxRecordingSegments = recordingwire.MaxRecordingSegments
	maxRecordingText     = recordingwire.MaxRecordingText
)

// RecordingBookmark is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type RecordingBookmark = recordingwire.RecordingBookmark

// RecordingCalendar is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type RecordingCalendar = recordingwire.RecordingCalendar

// Limits of an upload's calendar hint. The values' single source is
// materialalgo; these aliases keep the writer call sites and tests on their names.
const (
	maxCalendarTitle     = materialalgo.MaxCalendarTitle
	maxCalendarAttendees = materialalgo.MaxCalendarAttendees
	maxCalendarName      = materialalgo.MaxCalendarName
)

// RecordingUpload is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type RecordingUpload = recordingwire.RecordingUpload

// MeetingRef is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type MeetingRef = recordingwire.MeetingRef

// RecordingState is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type RecordingState = recordingwire.RecordingState

// Re-exported from recordingwire.
const (
	RecordingStored  = recordingwire.RecordingStored
	RecordingStale   = recordingwire.RecordingStale
	RecordingExpired = recordingwire.RecordingExpired
)

// RecordingPut is declared in recordingwire (docs/plans/plan-kb-recording-port.md).
type RecordingPut = recordingwire.RecordingPut

// cleanUpload checks an upload and puts its segments in order (empty ones dropped). The rule lives in
// materialalgo.CleanUpload; this is the host conversion layer to the recordingwire models and the badRecording
// error, so the HTTP contract keeps its sentinel and exact messages.
func cleanUpload(u *RecordingUpload) error {
	in := toMaterialUpload(u)
	if err := materialalgo.CleanUpload(in); err != nil {
		return bridgeAlgoError(err, ErrBadRecording, materialalgo.ErrBadUpload)
	}
	applyMaterialUpload(u, in)
	return nil
}

// toMaterialUpload maps a wire upload to materialalgo's neutral shape. Slices and the calendar/capture/coverage
// pointers are copied, so the algorithm never writes through the caller's backing arrays.
func toMaterialUpload(u *RecordingUpload) *materialalgo.Upload {
	in := &materialalgo.Upload{
		Revision:  u.Revision,
		StartedAt: u.StartedAt,
		Device:    u.Device,
		Kind:      materialalgo.UploadKind(u.Kind),
		Title:     u.Title,
		Language:  u.Language,
		Day:       u.Day,
		TZ:        u.TZ,
		Part:      u.Part,
		Next:      u.Next,
		DayFull:   u.DayFull,
	}
	// Keep a nil slice nil (the rule clones bookmarks with slices.Clone, which preserves nil); only allocate for a
	// non-nil caller slice.
	if u.Segments != nil {
		in.Segments = make([]materialalgo.Segment, len(u.Segments))
		for i, sg := range u.Segments {
			in.Segments[i] = materialalgo.Segment{Start: sg.Start, End: sg.End, Text: sg.Text, N: sg.N, Echo: sg.Echo}
		}
	}
	if u.Bookmarks != nil {
		in.Bookmarks = make([]materialalgo.TranscriptBookmark, len(u.Bookmarks))
		for i, b := range u.Bookmarks {
			in.Bookmarks[i] = materialalgo.TranscriptBookmark{At: b.At, Label: b.Label}
		}
	}
	if u.Spoken != nil {
		in.Spoken = make([]materialalgo.SpokenSpan, len(u.Spoken))
		for i, sp := range u.Spoken {
			in.Spoken[i] = materialalgo.SpokenSpan{Start: sp.Start, End: sp.End, Text: sp.Text}
		}
	}
	if u.Calendar != nil {
		in.Calendar = toMaterialCalendar(u.Calendar)
	}
	if u.Capture != nil {
		c := u.Capture
		in.Capture = &materialalgo.Capture{
			Participants:  append([]string(nil), c.Participants...),
			Kind:          materialalgo.CaptureKind(c.Kind),
			MeetingID:     materialalgo.CaptureMeetingID(c.MeetingID),
			MeetingNo:     c.MeetingNo,
			BotOpenID:     materialalgo.CaptureBotID(c.BotOpenID),
			PageToken:     c.PageToken,
			CardMessageID: materialalgo.CaptureCardID(c.CardMessageID),
			CardChatID:    materialalgo.CaptureChatID(c.CardChatID),
			Owner:         materialalgo.CaptureOwnerID(c.Owner),
			JoinedAt:      c.JoinedAt,
			OwnerAskedAt:  c.OwnerAskedAt,
		}
	}
	if u.Coverage != nil {
		in.Coverage = toMaterialCoverage(u.Coverage)
	}
	return in
}

// applyMaterialUpload writes the normalized algorithm result back onto u, replacing the fields the cleaning
// touches. Fields the rule does not own (ended_at, duration, attendance, room, …) are left untouched.
func applyMaterialUpload(u *RecordingUpload, in *materialalgo.Upload) {
	u.Revision = in.Revision
	u.StartedAt = in.StartedAt
	u.Device = in.Device
	u.Kind = recordingwire.RecordingKind(in.Kind)
	u.Title = in.Title
	u.Language = in.Language
	u.Day = in.Day
	u.TZ = in.TZ
	u.Part = in.Part
	u.Next = in.Next
	u.DayFull = in.DayFull
	u.Segments = make([]RecordingSegment, len(in.Segments))
	for i, sg := range in.Segments {
		// Source/Speaker/SpeakerUnsure are reset by the cleaning rule (only the hub sets them later).
		u.Segments[i] = RecordingSegment{Start: sg.Start, End: sg.End, Text: sg.Text, N: sg.N, Echo: sg.Echo}
	}
	// slices.Clone in the rule keeps a nil bookmarks slice nil; mirror that on the way back.
	if in.Bookmarks == nil {
		u.Bookmarks = nil
	} else {
		u.Bookmarks = make([]RecordingBookmark, len(in.Bookmarks))
		for i, b := range in.Bookmarks {
			u.Bookmarks[i] = RecordingBookmark{At: b.At, Label: b.Label}
		}
	}
	if in.Spoken == nil {
		u.Spoken = nil
	} else {
		u.Spoken = make([]SpokenSpan, len(in.Spoken))
		for i, sp := range in.Spoken {
			u.Spoken[i] = SpokenSpan{Start: sp.Start, End: sp.End, Text: sp.Text}
		}
	}
	u.Calendar = fromMaterialCalendar(in.Calendar)
	if in.Capture == nil {
		u.Capture = nil
	} else {
		c := in.Capture
		u.Capture = &recordingwire.MeetingCapture{
			Participants:  append([]string(nil), c.Participants...),
			Kind:          recordingwire.CaptureKind(c.Kind),
			MeetingID:     recordingwire.CaptureMeetingID(c.MeetingID),
			MeetingNo:     c.MeetingNo,
			BotOpenID:     recordingwire.CaptureBotID(c.BotOpenID),
			PageToken:     c.PageToken,
			CardMessageID: recordingwire.CaptureCardID(c.CardMessageID),
			CardChatID:    recordingwire.CaptureChatID(c.CardChatID),
			Owner:         recordingwire.CaptureOwnerID(c.Owner),
			JoinedAt:      c.JoinedAt,
			OwnerAskedAt:  c.OwnerAskedAt,
		}
	}
	u.Coverage = fromMaterialCoverage(in.Coverage)
}

func toMaterialCalendar(c *RecordingCalendar) *materialalgo.Calendar {
	return &materialalgo.Calendar{
		Title:     c.Title,
		Location:  c.Location,
		Attendees: append([]string(nil), c.Attendees...),
	}
}

func fromMaterialCalendar(c *materialalgo.Calendar) *RecordingCalendar {
	if c == nil {
		return nil
	}
	return &RecordingCalendar{Title: c.Title, Location: c.Location, Attendees: append([]string(nil), c.Attendees...)}
}

// cleanUploadCalendar trims the calendar hint, dropping it when it says nothing. The rule is
// materialalgo.CleanUploadCalendar; this is its wire conversion layer.
func cleanUploadCalendar(u *RecordingUpload) error {
	if u.Calendar == nil {
		return nil
	}
	in := &materialalgo.Upload{Calendar: toMaterialCalendar(u.Calendar)}
	if err := materialalgo.CleanUploadCalendar(in); err != nil {
		return bridgeAlgoError(err, ErrBadRecording, materialalgo.ErrBadUpload)
	}
	u.Calendar = fromMaterialCalendar(in.Calendar)
	return nil
}

// cleanNames is names on one line each, without empty, repeated or overlong ones (over maxCalendarName characters),
// at most maxCalendarAttendees: a meeting platform's participants, never a reason to refuse the upload. The rule is
// materialalgo.CleanNames.
func cleanNames(names []string) []string { return materialalgo.CleanNames(names) }

// PutRecording stores an upload (the whole state of recording id): RecordingStale when a newer revision is there,
// RecordingExpired when it started before the retention or was trimmed, ErrRecordingDeleted after a delete.
// Attendance fields that are wrong never fail it: attending is then off, and the result says why
// (normalizeAttendance). Engine.LiveChanged hears of a stored upload of a recording that attends or attended until now.
func (e *engine) PutRecording(rawID string, u RecordingUpload, now time.Time) (RecordingPut, error) {
	put, live, err := e.putRecording(rawID, u, now)
	if err == nil && live && e.LiveChanged != nil {
		e.LiveChanged(put.id)
	}
	return put.RecordingPut, err
}

type recordingPut struct {
	RecordingPut
	id string
}

// putRecording is PutRecording; live reports a stored upload the attending feeder should look at.
func (e *engine) putRecording(rawID string, u RecordingUpload, now time.Time) (put recordingPut, live bool, err error) {
	put.Attendance = AttendanceOff
	put.Room = u.Room != nil
	// Whatever the upload became (stored, stale, expired), the mode in effect after it.
	defer func() {
		put.Transcription, put.TranscriptionProblem = transcriptionOf(put.Meeting, u.Transcription, u.Kind, u.TranscriptionProblem)
	}()
	if e.Store.ReadOnly() {
		return put, false, ErrReadOnly
	}
	id, ok := RecordingID(rawID)
	if !ok {
		return put, false, badRecording("id must be a UUID")
	}
	put.id = id
	if err := cleanUpload(&u); err != nil {
		return put, false, err
	}
	put.Segments = u.Segments
	put.AttendanceProblem = normalizeAttendance(&u)
	day := u.Kind == RecordingDay
	if day {
		put.AttendanceProblem, put.Room = dropUploadRoom(&u, put.AttendanceProblem), false
	}
	put.Revision = u.Revision
	st := e.Store
	var changedParts []string
	defer func() {
		if len(changedParts) > 0 {
			e.meetingChanged(id, changedParts)
		}
	}()
	st.recMu.Lock()
	defer st.recMu.Unlock()
	if gone := st.tombstoned(id); gone {
		return put, false, ErrRecordingDeleted
	}
	r, exists := st.Recording(id)
	if exists {
		put.Revision, put.Base, put.Next = r.Revision, r.Base, r.Next
		put.Stopped = r.Stopped()
	}
	if pastRetention(u.StartedAt, now, e.RecordingDays()) {
		put.Status = RecordingExpired
		return put, false, nil
	}
	if exists {
		put.Room, put.Meeting = put.Room || r.RoomMeeting(), r.Conv
	}
	if exists && r.Trimmed() {
		// Its transcript went with the retention (recording_days made longer since lets it back in the window): the
		// minutes stay what they are, and the hub takes no transcript back.
		put.Status = RecordingExpired
		return put, false, nil
	}
	if exists && (r.Kind == RecordingDay) != day {
		return put, false, ErrKindChanged
	}
	if exists && r.Revision > u.Revision {
		put.Status, put.Attendance = RecordingStale, r.AttendanceRole()
		putNamed(&put.RecordingPut, r)
		return put, false, nil
	}
	if u.DayFull {
		return put, false, DayFullError{Next: put.Next}
	}
	if put.Stopped { // the hub ended it (recording_stop.go): whatever the recorder sends now is its last state
		stoppedUpload(r, &u)
	}
	rebase, recapped := false, false
	if day && exists && r.Base != u.Revision {
		// A new base: a recap made from the old one loses at once what the new transcript no longer says.
		rebase = true
		if recapped, err = e.repairDayRecap(r, &u); err != nil {
			return put, false, err
		}
	}
	wasAttending := exists && r.Attending()
	meeting, parts, err := e.putMeetingFields(id, &u, now)
	if err != nil {
		return put, false, err
	}
	changedParts = append(changedParts, parts...)
	if meeting != nil && meeting.Room != nil {
		put.Room, put.AttendanceProblem = true, u.RoomProblem
	}
	put.Meeting = meeting
	// A newer transcript (not a retry of the accepted upload): its minutes are pushed as before.
	advanced := !exists || u.Revision > r.Revision
	prevDuration := 0.0
	if !exists {
		r = &Recording{ID: recordingwire.ID(id)}
	} else {
		prevDuration = r.Duration
	}
	r.Conv = meeting
	r.Revision, r.StartedAt, r.EndedAt, r.Duration = u.Revision, u.StartedAt.UTC(), u.EndedAt, u.Duration
	if r.EndedAt != nil {
		t := r.EndedAt.UTC()
		r.EndedAt = &t
	}
	// An ended hub-mode meeting is as long as the audio the hub holds when the upload says less (#9587): a phone killed
	// mid-segment loses the segment it was writing and ends the recording before it, while the hub got that audio.
	if r.EndedAt != nil && r.HubTranscribed() {
		if held := e.audioHeldEnd(id); held > r.Duration {
			r.Duration = held
			if end := r.StartedAt.Add(time.Duration(held * float64(time.Second))); end.After(*r.EndedAt) {
				r.EndedAt = &end
			}
		}
	}
	if r.Renamed != "" && u.Title != r.Title { // the phone renamed it since the web did: the newer name wins (#8877)
		r.Renamed, r.RenamedAt = "", nil
	}
	r.Language, r.Device, r.Title, r.Bookmarks, r.Complete = u.Language, u.Device, u.Title, u.Bookmarks, u.Complete
	r.Kind, r.Calendar = u.Kind, u.Calendar
	r.Attendance, r.AttendingSession = u.Attendance, u.AttendingSession // never a room meeting's (putMeetingFields)
	// chars counts the transcript of record without Persona's echo, which is not the meeting's text (a meeting of
	// only that has none, planMinutes): in hub mode the hub's sentences too (a phone that wrote nothing).
	r.Segments, r.Chars = len(u.Segments), recordChars(u.Segments)
	if r.HubTranscribed() {
		r.Chars = recordChars(st.TranscriptOfRecord(true, u.Segments, st.hubSegmentsOf(id)))
	}
	if day {
		putDay(r, &u)
		if rebase {
			rebaseRecap(r, recapped, now)
		}
	}
	if advanced {
		r.MinutesQuiet = 0 // a retry keeps a generation made again only for a photo quiet
	}
	planMinutes(r) // after Chars: a meeting that completed with no text gets none
	planRecap(r)
	r.Name = e.recordingName(r)
	r.Updated = now.UTC()
	if day && exists {
		// The notes of a chunk whose lines the upload changed (an erase above all) quote what it no longer says: they go
		// now, not with the next note written. Those of the others stay theirs.
		if err := st.pruneRecapNotes(r, u.Segments); err != nil {
			return put, false, err
		}
	}
	if err := st.commitRecording(r, u.Segments); err != nil {
		return put, false, err
	}
	if (r.HubTranscribed() || r.Kind == RecordingDay) && r.Conv != nil && r.Conv.Speakers != nil && r.Conv.Speakers.State == SpeakerStateReady {
		trimTo := 0.0
		if exists && prevDuration > 0 && r.Duration > 0 && r.Duration < prevDuration {
			trimTo = r.Duration
		}
		if spParts, minChanged, err := e.recomputeSpeakersLocked(r, trimTo); err != nil {
			e.logf("recording %s: speakers recompute: %v", id, err)
		} else {
			for _, p := range spParts {
				if !slices.Contains(changedParts, p) {
					changedParts = append(changedParts, p)
				}
			}
			if minChanged {
				st.notify(KindRecording, id, "summary")
			}
		}
	}
	put.Status, put.Attendance = RecordingStored, r.AttendanceRole()
	put.Revision, put.Base, put.Next = r.Revision, r.Base, r.Next
	putNamed(&put.RecordingPut, r)
	put.TitleDue = liveTitleDue(r, now)
	st.notify(KindRecording, id, "metadata")
	st.notify(KindRecording, id, "messages")
	e.index(KindRecording, id, r.Name, r.Tagging, r.OneLine, r.StartedAt)
	if r.EndedAt != nil {
		// The end batch is timed from when the hub first saw the end (live.go); the upload stands either way, and the
		// next one carrying ended_at tries again.
		if err := st.liveEnded(id, r.Attending() || r.RoomMeeting(), now); err != nil {
			e.logf("recording %s: live end: %v", id, err)
		}
	}
	return put, wasAttending || r.Attending() || r.RoomMeeting(), nil
}

// RecordingStates is every recording kept (trimmed ones too) and every tombstone, for the phone to reconcile.
func (e *engine) RecordingStates() (kept []RecordingState, deleted []string) {
	kept, deleted = []RecordingState{}, []string{}
	for _, r := range e.Store.Recordings() {
		s := RecordingState{ID: r.ID, Revision: r.Revision, Complete: r.Complete, StartedAt: r.StartedAt,
			MinutesState: r.MinutesState, TrimmedAt: r.TrimmedAt}
		if s.NameSource = r.NameSource(); s.NameSource != "" {
			s.Name = r.Name
		}
		if r.Kind == RecordingDay {
			next, base := r.Next, r.Base
			s.Kind, s.Day, s.Part, s.Next, s.Base = r.Kind, r.Day, r.Part, &next, &base
			s.RecapState, s.RecapFinal, s.RecapFinalAt = r.RecapState, r.RecapFinal, r.RecapFinalAt
		}
		kept = append(kept, s)
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].StartedAt.After(kept[j].StartedAt) })
	for _, id := range e.Store.deleted() {
		deleted = append(deleted, id)
	}
	sort.Strings(deleted)
	return kept, deleted
}
