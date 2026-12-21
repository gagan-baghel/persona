package meetingroom

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/docwriter"
)

// StopOutcome is the idempotent result of Stop.
type stopOutcome struct {
	State   StopState
	Changed bool
	Stopped bool
	Minutes bool
	Titles  bool
}

// StopOutcome is the exported alias.
type StopOutcome = stopOutcome

// StopMeeting ends a meeting room. It ports stopMeeting/hubEnd's extension-
// side sequence with the expensive host actions behind ports:
//
//  1. while a delivered stop frame is inside the grace window, answer
//     "stopping" without closing the document;
//  2. ask a live recorder socket to stop itself when one is reachable and
//     ready -> "stopping"; the host's grace timer calls EndMeeting after the
//     grace window;
//  3. otherwise perform the hub end now: close the document at hubEnd, then
//     return "ended";
//  4. drop the real room/guest conversation and coalesce the stop event;
//  5. trigger the post-meeting minutes (silent) and title sweep.
//
// The docwriter stays open until the recorder flushes or hubEnd runs, so an
// incomplete upload cannot make minutesDue fire on a partial record. Stop is
// idempotent: a second call after hubEnd returns ended without repeating
// cleanup or triggers.
func (s *Service) StopMeeting(ctx context.Context, id string, opts StopOptions) (stopOutcome, error) {
	if s.docs == nil {
		return stopOutcome{}, ErrPortMissing
	}
	at := s.now()
	if opts.At != nil {
		at = *opts.At
	}

	if r := s.rooms.bindings.Get(id); r != nil && !r.EndingAt.IsZero() {
		// The first stop frame is still inside its grace window. The recording
		// has not been hub-ended yet, so this is still "stopping", not "ended".
		return stopOutcome{State: StopStopping}, nil
	}

	// A live recorder socket that is up and ready is told to end itself. The
	// host owns the stopGrace timer and the later hubEnd; the extension only
	// reports stopping when the frame was delivered.
	if s.agents != nil && opts.Machine != "" && opts.Session != "" {
		if s.rooms.bindings.BeginEnding(id, at) {
			return stopOutcome{State: StopStopping}, nil
		}
		if s.agents.SendStopFrame(opts.Machine, opts.Session) {
			// Preserve the real room coordinates for hubEnd cleanup.
			s.markRoomEnding(id, opts.Machine, opts.Session, at)
			s.emit(ctx, meetingEvent{Type: EventMeetingLive, RecordingID: id, Changed: []string{PartRoom}})
			return stopOutcome{State: StopStopping, Changed: true}, nil
		}
		// The frame was not delivered: hubEnd now, so the marker must not make
		// this or a later stop look like a grace-period stop.
		s.rooms.bindings.ClearEnding(id)
	}

	if opts.At == nil {
		opts.At = &at
	}
	return s.EndMeeting(ctx, id, opts)
}

// stopOptions carries the optional live run coordinates and trigger controls.
type stopOptions struct {
	Machine string
	Session string
	At      *time.Time
	// TriggerMinutes asks the summary service for silent minutes after end.
	TriggerMinutes bool
	// TriggerTitles asks the title sweep after end.
	TriggerTitles bool
}

// StopOptions is the exported alias.
type StopOptions = stopOptions

// EndMeeting performs the authoritative hub-end sequence: it closes the
// document only now (after the recorder stopped or the grace expired), forgets
// the real room conversation, reconciles the turn mark, emits the event and
// arms minutes/title work. It is safe to call directly from the stop-grace
// timer and is idempotent when the document was already closed.
func (s *Service) EndMeeting(ctx context.Context, id string, opts StopOptions) (stopOutcome, error) {
	if s.docs == nil {
		return stopOutcome{}, ErrPortMissing
	}
	at := s.now()
	if opts.At != nil {
		at = *opts.At
	}
	out, err := s.docs.Stop(ctx, docwriter.StopRequest{ID: docwriter.RecordID(id), At: at})
	if err != nil {
		// Allow a later stop/grace retry to attempt hubEnd instead of being
		// stuck in "stopping" behind a marker whose close failed.
		s.rooms.bindings.ClearEnding(id)
		return stopOutcome{}, err
	}
	changed := out == nil || out.Changed

	if err := s.dropRoomLocal(ctx, id); err != nil {
		return stopOutcome{}, err
	}
	if !changed {
		// The recorder's own complete upload won the race (or this is an
		// idempotent re-stop): do not re-arm minutes or title work.
		return stopOutcome{State: StopEnded, Changed: false, Stopped: true}, nil
	}

	s.guard.MarkStopped()
	s.emit(ctx, meetingEvent{Type: EventMeetingLive, RecordingID: id, Changed: []string{PartRoom}})

	minutes := false
	if opts.TriggerMinutes && s.summaries != nil {
		if _, err := s.summaries.AskMinutesSilent(ctx, id, true); err == nil {
			minutes = true
		}
	}
	titles := false
	if opts.TriggerTitles && s.titles != nil {
		if _, err := s.titles.TitleRecordings(ctx, 1); err == nil {
			titles = true
		}
	}
	return stopOutcome{State: StopEnded, Changed: true, Stopped: true, Minutes: minutes, Titles: titles}, nil
}

func (s *Service) dropRoomLocal(ctx context.Context, id string) error {
	session := s.roomSessionFor(id)
	if s.sessions != nil {
		if err := s.sessions.GuestDrop(ctx, session); err != nil {
			// GuestDrop is idempotent server-side; a missing mapping is fine.
			// The real client classifies not-found; keep going so cleanup is
			// not blocked.
			_ = err
		}
	}
	s.forgetRoom(id, session)
	s.rooms.Wake(id)
	return nil
}

func (s *Service) markRoomEnding(id, machine, session string, at time.Time) {
	s.rooms.bindings.Update(id, func(r *roomBinding) {
		r.EndingAt = at
		if machine != "" {
			r.Machine = machine
		}
		if session != "" {
			r.Session = session
		}
	})
}
