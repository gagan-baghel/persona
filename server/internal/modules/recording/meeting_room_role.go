package recording

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// roomTold is what recording id's room is to be told of its role now (#28665), as room.told keeps it: the role, or for a
// participant the meeting bot cannot let speak now "participant/<reason>" (its feed's speak_unavailable, the same reason
// the meeting page and the live card show), so the room's words match what they say. While no feed is open to ask (a
// restart, a feed between two connections) a reason the room was told for the same role stands, so it is not told the
// role back and forth.
func (s *Recordings) roomTold(id, role, told string) string {
	if role != recordingwire.AttendanceParticipant {
		return role
	}
	why, open := recordingwire.SpeakUnavailable(""), false
	if run := s.hubRunOf(id); run != nil {
		why, open = run.speakReason()
	}
	if !open {
		if base, reason, ok := strings.Cut(told, "/"); ok && base == role {
			return role + "/" + reason
		}
		return role
	}
	if why == "" {
		// Also a source that cannot speak and gives no reason: a phone, whose own meeting call speaks, or a meeting bot
		// whose audio extension negotiated no uplink (its page says listen only, the room keeps "participant").
		return role
	}
	return role + "/" + string(why)
}

// roomRole tells recording id's ready room its role when it differs from what it was last told (roomTold): the role its
// first message named holds in its conversation until then, so a room switched to participant during the meeting went
// on saying its answers show on screen only, and one whose meeting bot cannot speak would say they may be said aloud.
// The message (meeting/room_role) names the role as the header does, with message source meeting, sent once under the
// count of role messages (room.told_n) and what it tells, so a role switched back and forth is told each time and a
// send whose answer was lost is not told twice. A room started before room.told was kept is told its role once, without saying it changed.
// An ask goes first (the caller's gate, and the room's one-ask slot held while it sends); it waits while the room's
// turn runs (the busy check, on the room's row as rd has it, or read now when nil).
// When to look again; false when there is nothing to tell, or its sends keep failing (photoSendTries), so the batch may
// go: it is tried again at every look.
func (s *Recordings) roomRole(ctx context.Context, w *writers.Writers, id string, r recordingwire.Recording, now time.Time, rd *roomRead) (time.Time, bool) {
	room := r.Conv.Room
	role := r.AttendanceRole()
	if role == recordingwire.AttendanceOff {
		return time.Time{}, false
	}
	told := s.roomTold(id, role, room.Told)
	if room.Told == told {
		return time.Time{}, false
	}
	target, verdict := s.attendeeCheckRead(ctx, recordingwire.SessionRef{MachineID: room.MachineID, SessionID: room.SessionID}, now, id, rd)
	switch verdict {
	case "":
	case attendeeBusy:
		return now.Add(feedBusyPoll), true
	default:
		return now.Add(feedRetry), true // its computer away: told once back
	}
	release, _, ok := s.room.take(id)
	if !ok {
		return now.Add(feedBusyPoll), true // an ask is on its way into the room
	}
	defer release()
	title := feedMeetingName(r, s.location(ctx))
	src := &proto.MessageSource{Kind: proto.SourceMeeting, Title: title}
	_, why, _ := strings.Cut(told, "/")
	text := prompts.RenderMeetingRoomRole(prompts.MeetingRoomRole{Title: title, Role: role, Why: why, Changed: room.Told != ""})
	// The count and what it tells: a send whose answer was lost is not sent twice, and one retried after the role
	// moved on is a new message, not a duplicate the node would drop while room.told takes its text.
	msgID := fmt.Sprintf("role-%s-%d-%s", id, room.ToldN+1, strings.ReplaceAll(told, "/", "-"))
	sent, n := s.roomSendPhoto(ctx, target.ref, msgID, text, src, nil)
	switch {
	case sent:
		s.roomSet(w, id, func(rm *recordingwire.MeetingRoom) { rm.Told, rm.ToldN = told, room.ToldN+1 })
		return now.Add(feedBusyPoll), true // the batch after its turn
	case n < photoSendTries:
		return now.Add(feedRetry), true
	}
	return now.Add(feedRetry), false // given up on for now: the batch may go, the role is tried again first next time
}
