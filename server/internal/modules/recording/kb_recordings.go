package recording

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The phone's recording sync (docs/protocol/protocol.md "Recording sync", writers/recordings.go): transcripts into the knowledge base,
// keyed by the recording's UUID. The hub relays these like the other knowledge-base routes.

// codeRecordingDeleted: the recording was deleted here; the phone drops it instead of uploading it again.
const codeRecordingDeleted = "recording_deleted"

// maxTitleBody is the most a rename's body may be (#8877): a title of 200 characters with room for JSON escaping.
const maxTitleBody = 4 << 10

// maxPhoneDays is the longest days GET /api/v1/recordings says: phones take 1–365 there (#16412).
const maxPhoneDays = 365

// dayAudioUploadSettingKey is the assistant settings row shared with persona_settings. The recording module does not
// import the assistant settings package; a test keeps this literal identical to settings.RecordingDayAudioUploadKey.
const dayAudioUploadSettingKey = "assistant.recording_day_audio_upload"

// backgroundFromRequest runs fn after a request returns. Request cancellation does not interrupt it, but module shutdown
// does, and Recordings.Wait does not return until it ends. A second tracked goroutine propagates module cancellation and
// also ends when fn completes, so neither the worker nor its cancellation watcher can escape the shutdown barrier.
func (s *Recordings) backgroundFromRequest(request context.Context, fn func(context.Context)) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	runCtx := s.runCtx()
	s.hubTr.wg.Add(2)
	go func() {
		defer s.hubTr.wg.Done()
		defer cancel()
		fn(ctx)
	}()
	go func() {
		defer s.hubTr.wg.Done()
		select {
		case <-runCtx.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
}

// recordingAccess binds each request to one knowledge base after the host checks access.
// A nil result means the host already answered the request.
type recordingAccess func(http.ResponseWriter, *http.Request) *recordingRequest

type recordingRequest struct {
	sync    recordingwire.SyncStore
	read    minutesReader
	writers *writers.Writers
}

func (s *Recordings) recordingRoutes(access recordingAccess) {
	s.handle("PUT /api/v1/recordings/{id}", func(w http.ResponseWriter, r *http.Request) {
		var u recordingwire.RecordingUpload
		// The transcript is at most 4 MB of text; JSON escaping and the segments' numbers on top.
		if err := reqbody.DecodeLarge(w, r, &u, 16<<20); err != nil {
			if access(w, r) != nil { // a knowledge base that is off or read-only answers first, as before
				apierr.Write(w, http.StatusBadRequest, err)
			}
			return
		}
		// One saved into a track (space_recordings.go) goes there, and stays there whatever a later upload names.
		if strings.TrimSpace(u.Space) != "" || s.inSpaceRecording(r.Context(), r.PathValue("id")) {
			s.putSpaceRecordingRoute(w, r, u)
			return
		}
		e := access(w, r)
		if e == nil {
			return
		}
		put, err := s.putKBRecording(transcriptionOf(e.sync), r.PathValue("id"), u)
		status := put.Status
		var full recordingwire.DayFullError
		switch {
		case errors.Is(err, recordingwire.ErrRecordingDeleted):
			apierr.WriteCode(w, http.StatusGone, codeRecordingDeleted, err)
			return
		case errors.Is(err, recordingwire.ErrKindChanged): // to or from an all-day recording (kb_day.go)
			apierr.WriteCode(w, http.StatusConflict, codeKindChanged, i18n.Err("assistant-day-recap.kind_changed"))
			return
		case errors.As(err, &full): // a day over its limits: the phone splits it into parts
			writeDayFull(w, full.Next)
			return
		case errors.Is(err, recordingwire.ErrBadRecording):
			apierr.Write(w, http.StatusBadRequest, err)
			return
		case err != nil:
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		id, _ := recordingwire.RecordingID(r.PathValue("id"))
		meeting := strings.EqualFold(strings.TrimSpace(string(u.Kind)), string(recordingwire.RecordingMeeting))
		day := dayUpload(u)
		// The role in effect, always (an older manager leaves it out, so the phone stops attending), and what was
		// wrong with the upload's attendance fields, which never fail it.
		out := map[string]any{"id": id, "revision": u.Revision, "status": status, "attendance": put.Attendance}
		if put.NameSource != "" { // what the hub calls it and why (#8873): none while it is named only by its start
			out["name"], out["name_source"] = put.Name, put.NameSource
		}
		if day {
			putDayFields(out, put)
		}
		if put.AttendanceProblem != "" {
			out["attendance_problem"] = put.AttendanceProblem
		}
		if put.Stopped { // the hub ended this meeting (meeting_stop.go): the recorder stops now
			out["stop"] = true
		}
		// The transcription mode in effect (meeting_transcribe.go): on every meeting upload, and on another kind that
		// asked for the hub (not_meeting); only an older manager leaves it out, and the phone then stays on the device.
		if meeting || put.TranscriptionProblem != "" {
			out["transcription"] = put.Transcription
			if put.TranscriptionProblem != "" {
				out["transcription_problem"] = put.TranscriptionProblem
			}
		}
		if put.Room { // a room meeting (meeting_room.go): its room's state, at least none; only an older manager leaves it out
			room := &recordingwire.RoomView{State: recordingwire.RoomNone}
			if put.Meeting != nil && put.Meeting.Room != nil {
				room = put.Meeting.RoomView()
			}
			out["room"] = room
		}
		apierr.WriteJSON(w, out)
	})
	s.handle("DELETE /api/v1/recordings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id, ok := recordingwire.RecordingID(r.PathValue("id")); ok {
			if s.h.DeleteSpaceRecording(w, r, id) { // saved into a track (the core's space_recordings.go): answered
				return
			}
		}
		e := access(w, r)
		if e == nil {
			return
		}
		deleted, err := e.sync.DeleteRecording(r.PathValue("id"), time.Now())
		switch {
		case errors.Is(err, recordingwire.ErrBadRecording):
			apierr.Write(w, http.StatusBadRequest, err)
			return
		case err != nil:
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		if deleted { // its room goes with it (meeting_room.go); the retention pass asks again if the node is away
			s.backgroundFromRequest(r.Context(), func(ctx context.Context) { s.RoomsSweep(ctx, e.sync.RecordingProvider()) })
			s.hubStop(r.PathValue("id"), codeRecordingDeleted) // its audio socket and job (meeting_transcribe.go)
		}
		apierr.WriteJSON(w, map[string]any{"deleted": deleted})
	})
	// The owner's name from the web (#8877): it names the recording until the phone renames it again.
	s.handle("PUT /api/v1/recordings/{id}/title", func(w http.ResponseWriter, r *http.Request) {
		if !meetingCaller(w, r) {
			return
		}
		e := access(w, r)
		if e == nil {
			return
		}
		raw, ok := meetingBody(w, r, maxTitleBody, "4 KiB")
		if !ok {
			return
		}
		var in struct {
			Title *string `json:"title"`
		}
		if json.Unmarshal(raw, &in) != nil || in.Title == nil {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-meeting.bad_title"))
			return
		}
		rec, err := e.writers.RenameRecording(r.PathValue("id"), *in.Title, time.Now())
		switch {
		case errors.Is(err, writers.ErrBadTitle):
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-meeting.bad_title"))
			return
		case errors.Is(err, recordingwire.ErrBadRecording):
			apierr.Write(w, http.StatusBadRequest, err)
			return
		case err != nil:
			writeMeetingError(w, err)
			return
		}
		out := map[string]any{}
		if src := rec.NameSource(); src != "" { // as the upload's answer: none while it is named only by its start
			out["name"], out["name_source"] = rec.Name, src
		}
		apierr.WriteJSON(w, out)
	})
	s.handle("GET /api/v1/recordings", func(w http.ResponseWriter, r *http.Request) {
		e := access(w, r)
		if e == nil {
			return
		}
		// ?now=1: only the meetings some device records now (recordings_now.go), for a computer's Meetings page
		if r.URL.Query().Get("now") == "1" {
			apierr.WriteJSON(w, map[string]any{"now": s.recordingsNow(e.writers, time.Now())})
			return
		}
		kept, deleted := e.writers.RecordingStates()
		// Those saved into a track are listed too (with space), so the phone sends them no more than the others.
		if more, gone := s.h.SpaceRecordingStates(r.Context()); len(more)+len(gone) > 0 {
			kept, deleted = append(kept, more...), append(deleted, gone...)
			slices.SortStableFunc(kept, func(a, b recordingwire.RecordingState) int { return b.StartedAt.Compare(a.StartedAt) })
			slices.Sort(deleted)
		}
		// days is the audio window: the phone deletes its own copies (audio and text) older than it. Phones take only
		// 1–365 there, so forever and longer windows are said as 365; audio_days is the window itself (0: forever)
		// and text_days how long the knowledge base keeps the text (0: forever, #16412).
		audio := e.sync.AudioDays()
		days := audio
		if days <= 0 || days > maxPhoneDays {
			days = maxPhoneDays
		}
		out := map[string]any{"days": days, "audio_days": audio, "text_days": e.sync.RecordingDays(),
			"recordings": kept, "deleted": deleted}
		if os.Getenv("PERSONA_DAY_AUDIO_STAGING") == "1" {
			uploadEnabled := false
			if _, err := s.h.Setting(r.Context(), dayAudioUploadSettingKey, &uploadEnabled); err != nil {
				s.h.Logf("read %s: %v", dayAudioUploadSettingKey, err)
				uploadEnabled = false
			}
			out["day_audio_staging"] = true
			out["day_audio_upload"] = uploadEnabled
		}
		apierr.WriteJSON(w, out)
	})
	s.minutesRoutes(access)
	s.meetingRoutes()
	s.handoffRoutes() // a meeting handed to an Agent after it (#8852)
	s.dayRoutes()
	// Hub transcription's gap uploads (meeting_audio.go); its audio socket is ServeSocket's.
	s.handle("PUT /api/v1/recordings/{id}/audio", s.audioPut)
	s.handle("POST /api/v1/recordings/{id}/audio/complete", s.audioComplete)
	s.handle("PUT /api/v1/recordings/day-audio-upload", s.dayAudioUploadPut)
}

// dayAudioUploadPut is PUT /api/v1/recordings/day-audio-upload: the phone mirrors the same Hub switch persona_settings
// changes. Full credentials and a writable knowledge base are required; the body is exactly {"enabled": bool}.
func (s *Recordings) dayAudioUploadPut(w http.ResponseWriter, r *http.Request) {
	if !meetingCaller(w, r) {
		return
	}
	e := s.meetingEngine(w, r)
	if e == nil {
		return
	}
	if !s.meetingWritable(r.Context(), e) {
		apierr.WriteCode(w, http.StatusForbidden, assistantwire.CodeKBReadOnly, i18n.Err("assistant-kb_routes.read_only"))
		return
	}
	raw, ok := meetingBody(w, r, 4<<10, "4 KiB")
	if !ok {
		return
	}
	enabled, err := recordingwire.ParseDayAudioUploadEnabled(raw)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if err := s.h.PutSetting(r.Context(), dayAudioUploadSettingKey, enabled); err != nil {
		apierr.Write(w, http.StatusInternalServerError, errors.New("the day-audio upload setting could not be saved"))
		return
	}
	s.h.Event(r.Context(), map[string]any{"type": "assistant_settings_changed"})
	apierr.WriteJSON(w, map[string]any{"day_audio_upload": enabled})
}
